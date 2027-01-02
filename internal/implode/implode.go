// Package implode reads data that was imploded, method 6 of a zip archive:
// bytes and matches no farther back than 8192 bytes, the lengths of the
// matches and the higher bits of how far back they are in codes whose
// lengths the data begins with, as the bytes are when the member says so.
//
// The data has no end of its own: it is read until it gave as many bytes
// as the member is long. A reader does with data no writer writes what
// Info-ZIP's unzip does with it: what a match reaches before the first
// byte is zeros, the last match is copied whole when it goes past the
// member's length, and the bits wanted after the data's last are ones.
package implode

import (
	"bufio"
	"errors"
	"io"
)

// ErrCorrupt is the error of data that does not begin with the lengths of
// its codes: lengths for another number of symbols than a code has, or
// lengths that are not those of a whole code.
var ErrCorrupt = errors.New("implode: corrupt input")

// The bits of a member's flags that say how its data was imploded.
const (
	// Wide is set when a match is up to 8192 bytes back, and 4096 when not.
	Wide = 1 << 1

	// Coded is set when the bytes are written in a code of their own, and
	// no match is shorter than three bytes: they are written as they are
	// when not, and a match is two bytes or more.
	Coded = 1 << 2
)

const (
	// windowSize is how far back a match is at most.
	windowSize = 1 << 13

	byteBits = 8

	literals = 256
	lengths  = 64
	places   = 64

	// longer is the code of a length that the next byte adds to.
	longer = lengths - 1
)

// byteSource is what data is read from one byte at a time.
type byteSource interface {
	io.Reader
	io.ByteReader
}

// Reader reads imploded data.
type Reader struct {
	src   byteSource
	bits  uint64 // read and not used yet, the next one lowest
	held  uint   // how many of them
	done  bool   // the source has no more bytes
	taken uint64 // the bytes read, those after the source's last among them

	coded bool
	low   uint // the bits of how far back a match is that are written as they are
	least int  // the length of the shortest match

	bytes, lengths, places table

	// The last bytes read, written around: all of it is history, zeros
	// before the data's first byte, and window[given:at] is still to be
	// read from the Reader.
	window    [windowSize]byte
	at, given int

	begun bool
	left  uint64 // of the member's length
	count int    // of a match
	back  int    // how far back that match is

	err error
}

// NewReader is a Reader of the imploded data in src, which a member with
// those flags holds, until it gave size bytes or more: a match that
// begins before that many is read whole. It reads no byte of src that the
// data does not need when src is an io.ByteReader, and may read more of
// src when it is not.
func NewReader(src io.Reader, flags uint16, size uint64) *Reader {
	const (
		narrow = 6
		short  = 2
	)

	both, ok := src.(byteSource)
	if !ok {
		both = bufio.NewReader(src)
	}

	reader := &Reader{src: both, low: narrow, least: short, left: size}

	if flags&Wide != 0 {
		reader.low++
	}

	if flags&Coded != 0 {
		reader.coded = true
		reader.least++
	}

	return reader
}

// Used is how many bytes of the data were needed for what was read so far,
// counted as Info-ZIP counts them: the bytes after the data's last, which
// were read as ones, are among them.
func (r *Reader) Used() uint64 {
	// No byte is taken before a bit of it is needed.
	return r.taken
}

// Read gives the next bytes of the data, and io.EOF after as many as the
// member is long, and the rest of a match they end in.
func (r *Reader) Read(buf []byte) (int, error) {
	for r.given == r.at {
		if r.err != nil {
			return 0, r.err
		}

		if r.at == len(r.window) {
			r.at, r.given = 0, 0
		}

		r.err = r.fill()
	}

	done := copy(buf, r.window[r.given:r.at])
	r.given += done

	return done, nil
}

// fill reads until the window is written to its end, or the data gave all
// its bytes, which is io.EOF.
func (r *Reader) fill() error {
	if !r.begun {
		if err := r.codes(); err != nil {
			return err
		}

		r.begun = true
	}

	for r.at < len(r.window) {
		switch {
		case r.count != 0:
			r.match()
		case r.left == 0:
			return io.EOF
		default:
			if err := r.token(); err != nil {
				return err
			}
		}
	}

	return nil
}

// more adds a byte of the data to the bits held: ones, after its last.
func (r *Reader) more() error {
	fresh := byte(1<<byteBits - 1)

	if !r.done {
		read, err := r.src.ReadByte()

		switch {
		case err == nil:
			fresh = read
		case errors.Is(err, io.EOF):
			r.done = true
		default:
			return err //nolint:wrapcheck // the source's own error, as a reader gives it
		}
	}

	r.bits |= uint64(fresh) << r.held
	r.held += byteBits
	r.taken++

	return nil
}

// take is the next count bits of the data, at most 8, as a number.
func (r *Reader) take(count uint) (int, error) {
	for r.held < count {
		if err := r.more(); err != nil {
			return 0, err
		}
	}

	value := int(r.bits & (1<<count - 1)) // #nosec G115 -- eight bits at most

	r.bits >>= count
	r.held -= count

	return value, nil
}

// symbol is the next code of the data, read by an alphabet's table. The
// bits a code needs are read as it turns out to need them: none is read
// past the last code of the data.
func (r *Reader) symbol(alphabet *table) (int, error) {
	need := alphabet.shortest

	for {
		for r.held < need {
			if err := r.more(); err != nil {
				return 0, err
			}
		}

		// A code is written with every bit the other way. Those not held
		// yet are read as a code's zeros, which is how the shortest code
		// that begins with the bits held goes on.
		entry := alphabet.codes[^r.bits&(1<<r.held-1)&alphabet.mask]
		if need = uint(entry & lengthMask); need <= r.held {
			r.bits >>= need
			r.held -= need

			return int(entry >> lengthBits), nil
		}
	}
}

// codes reads what the data begins with: the code lengths of the bytes
// when they are in a code, of the lengths of matches, and of the higher
// bits of how far back a match is.
func (r *Reader) codes() error {
	if r.coded {
		if err := r.code(&r.bytes, literals); err != nil {
			return err
		}
	}

	if err := r.code(&r.lengths, lengths); err != nil {
		return err
	}

	return r.code(&r.places, places)
}

// code reads the code lengths of one alphabet, and makes its table: a
// byte that says how many bytes follow, less one, and in each of those a
// length less one, and above it how many symbols in a row have it, less
// one. They are lengths for every symbol of the alphabet and no more, and
// those of a whole code.
func (r *Reader) code(alphabet *table, symbols int) error {
	const (
		sizeBits = 4
		sizeMask = 1<<sizeBits - 1
	)

	runs, err := r.take(byteBits)
	if err != nil {
		return err
	}

	var sizes [literals]uint8

	next := 0

	for range runs + 1 {
		run, failed := r.take(byteBits)
		if failed != nil {
			return failed
		}

		count := run>>sizeBits + 1
		if next+count > symbols {
			return ErrCorrupt
		}

		for range count {
			sizes[next] = uint8(run&sizeMask) + 1 // #nosec G115 -- four bits
			next++
		}
	}

	if next != symbols || !alphabet.build(sizes[:symbols]) {
		return ErrCorrupt
	}

	return nil
}

// token reads a byte, or a match, which is then to be copied: how far back
// it is, lower bits first, then its length.
func (r *Reader) token() error {
	literal, err := r.take(1)
	if err != nil {
		return err
	}

	if literal != 0 {
		value, failed := r.literal()
		if failed != nil {
			return failed
		}

		r.window[r.at] = byte(value) // #nosec G115 -- eight bits, or a symbol below 256
		r.at++
		r.left--

		return nil
	}

	near, err := r.take(r.low)
	if err != nil {
		return err
	}

	far, err := r.symbol(&r.places)
	if err != nil {
		return err
	}

	length, err := r.symbol(&r.lengths)
	if err != nil {
		return err
	}

	more := 0
	if length == longer {
		if more, err = r.take(byteBits); err != nil {
			return err
		}
	}

	r.count, r.back = length+more+r.least, far<<r.low+near+1
	r.left -= min(r.left, uint64(r.count)) // #nosec G115 -- a length is above zero

	return nil
}

// literal is the next byte of the data: in its code, or as it is.
func (r *Reader) literal() (int, error) {
	if r.coded {
		return r.symbol(&r.bytes)
	}

	return r.take(byteBits)
}

// match copies what the window has room for of a match, a byte at a time
// where it runs into itself.
func (r *Reader) match() {
	count := min(r.count, len(r.window)-r.at)
	from := (r.at - r.back) & (windowSize - 1)

	r.count -= count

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
