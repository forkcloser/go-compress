// Package shrink reads data that was shrunk, method 1 of a zip archive: LZW
// in codes of 9 to 13 bits, where the data says when the codes widen and
// when those that begin no other are given up.
//
// The format has no description that says what a reader does with data no
// writer writes. This one does what Info-ZIP's unzip does with it, code for
// code: a code that stands for nothing yet is the string before it and that
// string's first byte, whichever code it is; the codes given up are those
// up to the last one made since they were last given up; and the data ends
// where its bytes do.
package shrink

import (
	"bufio"
	"errors"
	"io"
)

// ErrCorrupt is the error of data that is not shrunk data: its codes widen
// past 13 bits, give a string longer than 8192 bytes, or make more strings
// than there are codes for.
var ErrCorrupt = errors.New("shrink: corrupt input")

const (
	codes     = 1 << widest // as many as there are, the bytes among them
	narrowest = 9
	widest    = 13

	// control is the code that is no string: the code after it says what
	// to do.
	control = 256
	widen   = 1
	giveUp  = 2

	// What a code's string begins with is the lower bits of an entry: the
	// code of all of it but the last byte, or control for a string of one
	// byte. Above them, a code that stands for nothing, and one that
	// another begins with, which is set only while codes are given up.
	prefix = codes - 1
	free   = codes
	begins = codes << 1
)

// byteSource is what data is read from one byte at a time.
type byteSource interface {
	io.Reader
	io.ByteReader
}

// Reader reads shrunk data.
type Reader struct {
	src  byteSource
	bits uint64 // read and not used yet, the next one lowest
	held int    // how many of them: fewer than none after a code short of bits
	done bool   // the source has no more bytes

	width  uint
	before [codes]uint16 // an entry for each code
	last   [codes]byte   // the last byte of each code's string
	made   int           // the last code given a string, since codes were given up
	old    int           // the code before
	first  byte          // what that code's string begins with
	begun  bool

	// The string of the last code read is the end of text: what is still
	// to be read of it starts at next.
	text [codes]byte
	next int

	err error
}

// NewReader is a Reader of the shrunk data in src, all of it: the data has
// no end of its own.
func NewReader(src io.Reader) *Reader {
	both, ok := src.(byteSource)
	if !ok {
		both = bufio.NewReader(src)
	}

	reader := &Reader{src: both, width: narrowest, made: control, next: codes}

	for code := range control {
		reader.before[code], reader.last[code] = control, byte(code)
	}

	for code := control + 1; code < codes; code++ {
		reader.before[code] = free
	}

	return reader
}

// Read gives the next bytes of the data unshrunk, and io.EOF after the
// last.
func (r *Reader) Read(buf []byte) (int, error) {
	for r.next == len(r.text) {
		if r.err != nil {
			return 0, r.err
		}

		r.step()
	}

	done := copy(buf, r.text[r.next:])
	r.next += done

	return done, nil
}

// code is the next code of the data, and io.EOF where a code is wanted and
// no byte is left.
//
// Bytes are taken as Info-ZIP takes them where a long has 64 bits, since
// that decides what the last code is when bytes follow the last whole one:
// when the bits held are too few, as many bytes as the bits have room for;
// and a code that is short of bits after that is read with zeros for them.
func (r *Reader) code() (int, error) {
	const room = 64 - 8

	if int(r.width) > r.held {
		fresh := false

		for r.held <= room && !r.done {
			next, err := r.src.ReadByte()
			if errors.Is(err, io.EOF) {
				r.done = true

				break
			}

			if err != nil {
				return 0, err //nolint:wrapcheck // the source's own error, as a reader gives it
			}

			r.bits |= uint64(next) << r.held
			r.held += 8
			fresh = true
		}

		if !fresh {
			return 0, io.EOF
		}
	}

	code := int(r.bits & (1<<r.width - 1)) // #nosec G115 -- 13 bits at most

	r.bits >>= r.width
	r.held -= int(r.width)

	return code, nil
}

// step reads codes up to one that is a string, which it leaves to be read,
// or to the error that ends the data.
func (r *Reader) step() {
	for r.err == nil && r.next == len(r.text) {
		var code int

		if code, r.err = r.code(); r.err != nil {
			return
		}

		switch {
		case !r.begun:
			// The first code is a byte, whatever it is.
			r.begun, r.old, r.first = true, code, byte(code) // #nosec G115 -- the lowest byte of it
			r.next = len(r.text) - 1
			r.text[r.next] = r.first
		case code != control:
			r.expand(code)
		default:
			r.told()
		}
	}
}

// told does what the code after a control code says: any other than the
// two that say something says nothing.
func (r *Reader) told() {
	var what int

	if what, r.err = r.code(); r.err != nil {
		return
	}

	switch what {
	case widen:
		r.width++
		if r.width > widest {
			r.err = ErrCorrupt
		}
	case giveUp:
		r.release()
	}
}

// expand writes the string of a code at the end of text, last byte first,
// and gives the next code that stands for nothing the string of the code
// before with this one's first byte.
func (r *Reader) expand(code int) {
	place, link := len(r.text), code

	for link != control {
		if place == 0 {
			r.err = ErrCorrupt

			return
		}

		place--

		// A code that stands for nothing is the code before, then the
		// first byte of that one's string: here, and wherever a string
		// comes to one.
		if r.before[link] == free {
			r.text[place], link = r.first, r.old
		} else {
			r.text[place], link = r.last[link], int(r.before[link]&prefix)
		}
	}

	r.next, r.first = place, r.text[place]

	r.made++
	for r.made < codes && r.before[r.made] != free {
		r.made++
	}

	// The string was whole, and is read before the error.
	if r.made == codes {
		r.err = ErrCorrupt

		return
	}

	r.last[r.made], r.before[r.made] = r.first, uint16(r.old) // #nosec G115 -- a code, below 8192
	r.old = code
}

// release gives up the codes that begin no other, among those up to the
// last one made: each then stands for nothing, and the search for a code
// to make starts over.
func (r *Reader) release() {
	for code := control + 1; code <= r.made; code++ {
		if begun := r.before[code] & prefix; begun > control {
			r.before[begun] |= begins
		}
	}

	for code := control + 1; code <= r.made; code++ {
		if r.before[code]&begins != 0 {
			r.before[code] &^= begins
		} else {
			r.before[code] = free
		}
	}

	r.made = control
}
