// Package inflate inflates the data of methods 8 and 9 of a zip archive:
// Deflate, and Deflate64, which is Deflate with a window of 65536 bytes,
// matches of up to 65538 bytes, and two more distance codes.
//
// It reads blocks that are more than either format, as Info-ZIP's unzip
// does: one that declares 287 or 288 literal and length codes, the last two
// of which no data is written in; one whose distance codes are less than a
// whole code; and, in Deflate, one that declares the two distance codes
// Deflate has not, which no data is written in either.
package inflate

import (
	"bufio"
	"errors"
	"fmt"
	"io"
)

// ErrCorrupt is the error of data that is no stream of the format it is
// read as. A stream that ends before its last block does is
// io.ErrUnexpectedEOF.
var ErrCorrupt = errors.New("inflate: corrupt input")

// ErrIncomplete is the ErrCorrupt of a block whose literal and length
// codes are none at all, or leave sequences of bits that begin with none
// of them, other than one code of one bit.
var ErrIncomplete = fmt.Errorf("%w: incomplete literal and length codes", ErrCorrupt)

// Format is which of the two a stream is written in.
type Format uint8

// The two formats.
const (
	Deflate Format = iota
	Deflate64
)

const (
	windowSize = 1 << 16

	endOfBlock  = 256
	firstLength = 257
	lengths     = 29  // the length codes, 257 to 285
	literals    = 288 // as many as a block can declare
	distances   = 32
	orders      = 19 // the codes that code lengths are written in

	// What Deflate has otherwise: its last length code is its longest
	// match, with no bits after it, and it has two distance codes fewer.
	deflateLongest   = 258
	deflateDistances = 30
)

// What a block is read by, after its three first bits.
const (
	storedBlock = iota
	fixedBlock
	dynamicBlock
)

// What the reader does next: read a block's header, copy the bytes of a
// stored block, read the codes of a compressed one, or copy a match.
const (
	atHeader = iota
	inStored
	inCodes
	inMatch
)

// byteSource is what a stream is read from one byte at a time.
type byteSource interface {
	io.Reader
	io.ByteReader
}

// Reader inflates one stream at a time.
type Reader struct {
	src    byteSource
	format Format
	bits   uint64 // read and not used yet, the next one lowest
	held   uint   // how many of them

	// The last bytes inflated, written around: all of it is history once it
	// was filled, and window[given:at] is still to be read from the Reader.
	window    []byte
	at, given int
	filled    bool

	state int
	last  bool
	left  int // of a stored block, or of a match
	back  int // how far back a match is

	codes, places *table // those of the block being read
	own           [2]table
	fixed         *[2]table

	err error
}

// NewReader is a Reader of the stream in src, which is written in that
// format. It reads no further than the end of the stream when src is an
// io.ByteReader, and may read more of src than the stream when it is not.
func NewReader(src io.Reader, format Format) *Reader {
	reader := &Reader{window: make([]byte, windowSize)}
	reader.Reset(src, format)

	return reader
}

// Reset makes the Reader read another stream, from its beginning, in the
// format that one is written in.
func (r *Reader) Reset(src io.Reader, format Format) {
	both, ok := src.(byteSource)
	if !ok {
		both = bufio.NewReader(src)
	}

	*r = Reader{src: both, format: format, window: r.window, fixed: r.fixed}
}

// Read gives the next bytes of the stream inflated, and io.EOF after the
// last block's.
func (r *Reader) Read(buf []byte) (int, error) {
	for r.given == r.at {
		if r.err != nil {
			return 0, r.err
		}

		if r.at == len(r.window) {
			r.at, r.given, r.filled = 0, 0, true
		}

		r.err = r.fill()
	}

	done := copy(buf, r.window[r.given:r.at])
	r.given += done

	return done, nil
}

// fill inflates until the window is written to its end, or the stream
// ends, which is io.EOF.
func (r *Reader) fill() error {
	for r.at < len(r.window) {
		var err error

		switch r.state {
		case inStored:
			err = r.stored()
		case inCodes:
			err = r.coded()
		case inMatch:
			r.match()
		default:
			if r.last {
				return io.EOF
			}

			err = r.header()
		}

		if err != nil {
			return err
		}
	}

	return nil
}

// short is the error of a source that gave no byte: where it ended, the
// stream ends before its last block does.
func short(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}

	return err
}

// take is the next count bits of the stream, at most 32, as a number.
func (r *Reader) take(count uint) (int, error) {
	bits, held := r.bits, r.held

	for held < count {
		next, err := r.src.ReadByte()
		if err != nil {
			return 0, short(err)
		}

		bits |= uint64(next) << held
		held += 8
	}

	r.bits, r.held = bits>>count, held-count

	return int(bits & (1<<count - 1)), nil // #nosec G115 -- 32 bits at most
}

// symbol is the next code of the stream by the table of a block's first
// alphabet, the one its code lengths are written in, whose codes are all in
// the table's first part. The bits a code needs are read as it turns out
// to need them.
func (r *Reader) symbol(alphabet *table) (int, error) {
	bits, held := r.bits, r.held
	need := alphabet.shortest

	for {
		for held < need {
			next, err := r.src.ReadByte()
			if err != nil {
				return 0, short(err)
			}

			bits |= uint64(next) << held
			held += 8
		}

		entry := alphabet.first[bits&(1<<direct-1)]
		if need = uint(entry & lengthMask); need <= held {
			if need == 0 {
				return 0, ErrCorrupt
			}

			r.bits, r.held = bits>>need, held-need

			return int(entry >> lengthBits), nil
		}
	}
}

// header reads the three first bits of a block, and what follows them
// before its data: the two lengths of a stored block, the code lengths of
// a dynamic one.
func (r *Reader) header() error {
	const (
		lastBit  = 1
		kindBits = 3
	)

	start, err := r.take(kindBits)
	if err != nil {
		return err
	}

	r.last = start&lastBit != 0

	switch start >> 1 {
	case storedBlock:
		return r.storing()
	case fixedBlock:
		if r.fixed == nil {
			r.fixed = fixedTables()
		}

		r.codes, r.places, r.state = &r.fixed[0], &r.fixed[1], inCodes

		return nil
	case dynamicBlock:
		return r.dynamic()
	}

	return ErrCorrupt
}

// storing reads the length of a stored block, which follows the byte its
// header ends in, twice: as it is, and with every bit the other way. The
// bits held are what is left of that byte, since no more bytes are read
// than a code or a number needs.
func (r *Reader) storing() error {
	const lengthBits = 16

	r.bits, r.held = 0, 0

	length, err := r.take(lengthBits)
	if err != nil {
		return err
	}

	check, err := r.take(lengthBits)
	if err != nil {
		return err
	}

	if length != check^(1<<lengthBits-1) {
		return ErrCorrupt
	}

	r.left, r.state = length, inStored

	return nil
}

// stored copies what the window has room for of a stored block.
func (r *Reader) stored() error {
	done, err := io.ReadFull(r.src, r.window[r.at:min(len(r.window), r.at+r.left)])

	r.at += done
	if r.left -= done; r.left == 0 {
		r.state = atHeader
	}

	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}

	return err //nolint:wrapcheck // the source's own error, or the end it reached too soon
}

// dynamic reads the code lengths of a dynamic block, and makes its two
// tables of them.
func (r *Reader) dynamic() error {
	const (
		countBits  = 5
		orderBits  = 4
		orderLeast = 4
		eachBits   = 3
	)

	// The order the lengths of the codes for code lengths come in.
	order := [orders]uint8{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}

	var counts [3]int

	for which, width := range [3]uint{countBits, countBits, orderBits} {
		count, err := r.take(width)
		if err != nil {
			return err
		}

		counts[which] = count
	}

	codes, places, ordered := counts[0]+firstLength, counts[1]+1, counts[2]+orderLeast

	var first [orders]uint8

	for _, symbol := range order[:ordered] {
		length, err := r.take(eachBits)
		if err != nil {
			return err
		}

		first[symbol] = uint8(length) // #nosec G115 -- three bits
	}

	// The table the code lengths are read by is the first of the block's
	// two until they are read. One code of one bit is read, and none at
	// all, which no length is then read by.
	if most, left := r.own[0].build(first[:]); left < 0 || left > 0 && most > 1 {
		return ErrCorrupt
	}

	var all [literals + distances]uint8

	if err := r.measured(all[:codes+places]); err != nil {
		return err
	}

	// Of the literal and length codes one code of one bit is read; the
	// distance codes can be any that are not too many.
	most, left := r.own[0].build(all[:codes])
	if left > 0 && most != 1 {
		return ErrIncomplete
	}

	if _, far := r.own[1].build(all[codes : codes+places]); left < 0 || far < 0 {
		return ErrCorrupt
	}

	r.codes, r.places, r.state = &r.own[0], &r.own[1], inCodes

	return nil
}

// The codes of the first alphabet that are not a length but a run: of the
// length before, 3 to 6 times; of no length, 3 to 10 times; and of no
// length, 11 to 138 times.
const (
	again = 16 + iota
	zeros
	zerosFar
)

// measured reads code lengths: each one as it is, or as a run.
func (r *Reader) measured(all []uint8) error {
	for next := 0; next < len(all); {
		length, err := r.symbol(&r.own[0])
		if err != nil {
			return err
		}

		if length < again {
			all[next] = uint8(length) // #nosec G115 -- less than 16
			next++

			continue
		}

		if next, err = r.run(length, all, next); err != nil {
			return err
		}
	}

	return nil
}

// run reads how long the run of one of those codes is, writes it at the
// next place in the lengths, and is the place after it. No run goes past
// the last length. Before the first length the length before is none, as
// Info-ZIP has it: other readers of the format refuse a run of it there.
func (r *Reader) run(code int, all []uint8, next int) (int, error) {
	var (
		width uint = 7
		least      = 11
		value uint8
	)

	switch code {
	case zeros:
		width, least = 3, 3
	case again:
		width, least = 2, 3

		if next != 0 {
			value = all[next-1]
		}
	}

	count, err := r.take(width)
	if err != nil {
		return next, err
	}

	if count += least; next+count > len(all) {
		return next, ErrCorrupt
	}

	for range count {
		all[next] = value
		next++
	}

	return next, nil
}

// coded reads codes of a compressed block while the window has room: a
// byte, the end of the block, or a match, which is copied as far as the
// window has room for it.
//
// What the reader holds of the stream and of the window is kept here while
// bytes follow one another, and a code is read here, without a call: most
// of the time to inflate is spent between two bytes. The bits a code needs
// are read as it turns out to need them: none is read past the last code of
// the stream.
//
//nolint:gocognit // one loop for that reason, which a call in it would undo
func (r *Reader) coded() error {
	codes, src, window := r.codes, r.src, r.window
	bits, held, written := r.bits, r.held, r.at

	for written < len(window) {
		need := codes.shortest

		var entry uint16

		for {
			for held < need {
				next, err := src.ReadByte()
				if err != nil {
					r.at = written

					return short(err)
				}

				bits |= uint64(next) << held
				held += 8
			}

			entry = codes.first[bits&(1<<direct-1)]
			if need = uint(entry & lengthMask); need > direct {
				// #nosec G115 -- six bits at most
				entry = codes.rest[int(entry>>lengthBits)<<codes.wide|int((bits>>direct)&(1<<codes.wide-1))]
				need = uint(entry & lengthMask)
			}

			if need <= held {
				break
			}
		}

		bits >>= need
		held -= need

		code := int(entry >> lengthBits)
		if code < endOfBlock && need != 0 {
			window[written] = byte(code) // #nosec G115 -- below 256
			written++

			continue
		}

		r.bits, r.held, r.at = bits, held, written

		switch {
		case need == 0:
			return ErrCorrupt
		case code == endOfBlock:
			r.state = atHeader

			return nil
		}

		if err := r.matched(code - firstLength); err != nil {
			return err
		}

		r.match()

		bits, held, written = r.bits, r.held, r.at
	}

	r.bits, r.held, r.at = bits, held, written

	return nil
}

// The lengths of matches by their code, and the bits that add to each: the
// last code is Deflate64's, any length in sixteen bits.
var (
	//nolint:gochecknoglobals // a table that is read, and never written
	lengthBase = [lengths]uint16{
		3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31,
		35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 3,
	}
	//nolint:gochecknoglobals // as above
	lengthMore = [lengths]uint8{
		0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2,
		3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 16,
	}
)

// How far back a match is by its code, and the bits that add to it.
var (
	//nolint:gochecknoglobals // as above
	backBase = [distances]uint16{
		1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193,
		257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577, 32769, 49153,
	}
	//nolint:gochecknoglobals // as above
	backMore = [distances]uint8{
		0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6,
		7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13, 14, 14,
	}
)

// matched reads the rest of a match, after the code of its length, counted
// from the first of those: the bits that add to the length, and how far
// back the match is, which is no further than what was written.
//
// It keeps what the reader holds of the stream as coded does, and reads the
// distance code as coded reads a code, for the same reason: in data that
// repeats, most of the time is spent here.
//
//nolint:gocognit // one function for that reason, which a call in it would undo
func (r *Reader) matched(code int) error {
	if code >= lengths {
		return ErrCorrupt
	}

	src, places := r.src, r.places
	bits, held := r.bits, r.held

	// #nosec G602 -- a code after the end of block's, and below lengths
	length, width := int(lengthBase[code]), uint(lengthMore[code])
	if code == lengths-1 && r.format == Deflate {
		length, width = deflateLongest, 0
	}

	for held < width {
		next, err := src.ReadByte()
		if err != nil {
			return short(err)
		}

		bits |= uint64(next) << held
		held += 8
	}

	length += int(bits & (1<<width - 1)) // #nosec G115 -- sixteen bits at most
	bits >>= width
	held -= width

	need := places.shortest

	var entry uint16

	for {
		for held < need {
			next, err := src.ReadByte()
			if err != nil {
				return short(err)
			}

			bits |= uint64(next) << held
			held += 8
		}

		entry = places.first[bits&(1<<direct-1)]
		if need = uint(entry & lengthMask); need > direct {
			// #nosec G115 -- six bits at most
			entry = places.rest[int(entry>>lengthBits)<<places.wide|int((bits>>direct)&(1<<places.wide-1))]
			need = uint(entry & lengthMask)
		}

		if need <= held {
			break
		}
	}

	if need == 0 {
		return ErrCorrupt
	}

	bits >>= need
	held -= need

	place := int(entry >> lengthBits)
	if place >= deflateDistances && r.format == Deflate {
		return ErrCorrupt
	}

	far := uint(backMore[place]) // #nosec G602 -- a table of 32 symbols at most

	for held < far {
		next, err := src.ReadByte()
		if err != nil {
			return short(err)
		}

		bits |= uint64(next) << held
		held += 8
	}

	// #nosec G115 G602 -- fourteen bits at most, and as above
	r.left, r.back = length, int(backBase[place])+int(bits&(1<<far-1))
	r.bits, r.held = bits>>far, held-far

	if r.back > r.at && !r.filled {
		return ErrCorrupt
	}

	r.state = inMatch

	return nil
}

// match copies what the window has room for of a match, a byte at a time
// where it runs into itself.
func (r *Reader) match() {
	count := min(r.left, len(r.window)-r.at)
	from := (r.at - r.back) & (windowSize - 1)

	r.left -= count
	if r.left == 0 {
		r.state = inCodes
	}

	for count > 0 {
		// As much at once as lies behind what is written and before the
		// window's end.
		part := min(count, r.back, len(r.window)-from)

		copy(r.window[r.at:r.at+part], r.window[from:from+part])

		r.at += part
		from = (from + part) & (windowSize - 1)
		count -= part
	}
}
