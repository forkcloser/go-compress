// Package shrinktest writes shrunk data, method 1 of a zip archive, for
// tests of what reads it: nothing in this module writes it otherwise.
package shrinktest

import "slices"

const (
	codes   = 8192
	control = 256

	// An entry of the table a reader keeps, as package shrink keeps it.
	prefix = codes - 1
	free   = codes
	begins = codes << 1
)

// Stream is shrunk data as it is written, code by code.
type Stream struct {
	out   []byte
	bits  uint64
	held  uint
	width uint
}

// Code adds a code, in as many bits as codes have at that place: nine at
// first.
func (s *Stream) Code(code int) {
	const narrowest = 9

	if s.width == 0 {
		s.width = narrowest
	}

	s.bits |= uint64(code) << s.held // #nosec G115 -- a code, or what a test writes for one
	s.held += s.width

	for s.held >= 8 {
		s.out = append(s.out, byte(s.bits)) // #nosec G115 -- the lowest byte of them
		s.bits >>= 8
		s.held -= 8
	}
}

// Widen adds the two codes that say the codes after them have a bit more.
func (s *Stream) Widen() {
	s.Code(control)
	s.Code(1)
	s.width++
}

// GiveUp adds the two codes that say the codes which begin no other stand
// for nothing from there on.
func (s *Stream) GiveUp() {
	const giveUp = 2

	s.Code(control)
	s.Code(giveUp)
}

// Bytes is the data so far, its last byte filled with zeros.
func (s *Stream) Bytes() []byte {
	if s.held == 0 {
		return slices.Clone(s.out)
	}

	return append(slices.Clone(s.out), byte(s.bits)) // #nosec G115 -- the lowest byte of them
}

// table is what a reader knows of the codes after each one it reads, kept
// as it keeps it, and the code of each string that has one: by the code of
// all of the string but its last byte, and that byte.
type table struct {
	before [codes]int
	made   int
	old    int
	longer map[[2]int]int
}

// next is the code a reader gives a string next, and codes when it has
// none left.
func (t *table) next() int {
	code := t.made + 1
	for code < codes && t.before[code] != free {
		code++
	}

	return code
}

// stands is whether a code stands for a string.
func (t *table) stands(code int) bool {
	return code < control || t.before[code] != free
}

// release is what a reader does when told to give codes up, and forgets
// the strings of those it gave up.
func (t *table) release() {
	for code := control + 1; code <= t.made; code++ {
		if begun := t.before[code] & prefix; begun > control {
			t.before[begun] |= begins
		}
	}

	for code := control + 1; code <= t.made; code++ {
		if t.before[code]&begins != 0 {
			t.before[code] &^= begins
		} else {
			t.before[code] = free
		}
	}

	t.made = control

	for key, code := range t.longer {
		if !t.stands(code) || !t.stands(key[0]) {
			delete(t.longer, key)
		}
	}
}

// longest is the code of the longest string that has one where data begins,
// and how many bytes of it that is.
func (t *table) longest(data []byte) (code, length int) {
	code, length = int(data[0]), 1

	for length < len(data) && length < codes {
		longer, ok := t.longer[[2]int{code, int(data[length])}]
		if !ok {
			break
		}

		code, length = longer, length+1
	}

	return code, length
}

// Shrink is data shrunk: each code the longest string that has one, the
// codes widened as they come to need it, and those that begin no other
// given up when none is left, or after every so many codes when every is
// not 0, which no writer of the format does and a reader takes.
func Shrink(data []byte, every int) []byte {
	if len(data) == 0 {
		return nil
	}

	var stream Stream

	known := &table{made: control, old: int(data[0]), longer: map[[2]int]int{}}
	for code := control + 1; code < codes; code++ {
		known.before[code] = free
	}

	stream.Code(known.old)

	for place, count := 1, 1; place < len(data); count++ {
		if known.next() == codes || every != 0 && count%every == 0 {
			stream.GiveUp()
			known.release()
		}

		// What a reader makes of the code it reads next: the string before,
		// with the first byte of this one.
		making := known.next()
		if known.stands(known.old) {
			known.longer[[2]int{known.old, int(data[place])}] = making
		}

		code, length := known.longest(data[place:])
		for code >= 1<<stream.width {
			stream.Widen()
		}

		stream.Code(code)

		known.before[making], known.made, known.old = known.old, making, code
		place += length
	}

	return stream.Bytes()
}

// Case is data no writer of the format writes, and what a reader makes of
// it as Info-ZIP's unzip does: the bytes it reads, and whether it then
// refuses the data. Info-ZIP reads so, of a case that is Alone, only what
// no other shrunk member was read before.
type Case struct {
	Data    []byte
	Reads   string
	Refused bool
	Alone   bool
}

// coded is the data of those codes, a code of -1 being the two that widen
// the ones after it and one of -2 the two that give codes up, and then
// those bytes.
func coded(after string, written ...int) []byte {
	var stream Stream

	for _, code := range written {
		switch code {
		case -1:
			stream.Widen()
		case -2:
			stream.GiveUp()
		default:
			stream.Code(code)
		}
	}

	return append(stream.Bytes(), after...)
}

// Unwritten are such cases, by what is odd about each.
//
//nolint:mnd // codes, as a test names them
func Unwritten() map[string]Case {
	many := slices.Repeat([]int{'a'}, codes-control+1)

	// Strings enough to come to the code 500, which begins another and so
	// is not the next to stand for one.
	passed := slices.Concat([]int{'a', 500, 'b', -2}, slices.Repeat([]int{'c'}, 250), []int{500})

	return map[string]Case{
		"a code that is the next to stand for a string": {Data: coded("", 'a', 257), Reads: "aaa"},
		"a code that stands for nothing, and is not the next": {
			Data: coded("", 'a', 'b', 300), Reads: "abbb",
		},
		"a control code that says nothing":     {Data: coded("", 'a', control, 7, 'b'), Reads: "ab"},
		"a first code that is no byte":         {Data: coded("", 300, 'b', 257), Reads: ",bbbb"},
		"a first code that is the control":     {Data: coded("", control, 'x'), Reads: "\x00x"},
		"one byte, a code short of a bit":      {Data: []byte("A"), Reads: "A"},
		"a byte more, which ends another code": {Data: coded("\x00", 'a'), Reads: "a\x00"},
		"a byte more, which ends none": {
			Data: coded("B", 'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h'), Reads: "abcdefgh",
		},
		// The eight first bytes are seven codes to the bit, and the ninth is
		// taken alone.
		"a byte more, which is a code short of bits": {
			Data: coded("Z", 'a', 'b', 'c', 'd', -1, 'e'), Reads: "abcdeZ",
		},
		"codes wider than 13 bits": {Data: coded("", 'a', -1, -1, -1, -1, -1), Reads: "a", Refused: true},
		"more strings than codes": {
			Data: coded("", many...), Reads: string(slices.Repeat([]byte("a"), len(many))), Refused: true,
		},
		"a string that comes back to its own code": {Data: coded("", 'a', 300, 301), Reads: "aaa", Refused: true},
		// The code 500 begins the string of 258 when codes are given up, and
		// was never given a string: from then on it is a byte of zero after
		// the string of code 0, to a reader that has read nothing else.
		"a code that begins another and stands for nothing": {
			Data: coded("", 'a', 500, 'b', -2, 500, 'c', 500), Reads: "aaab\x00\x00c\x00\x00", Alone: true,
		},
		"such a code, when strings come to it": {
			Data:  coded("", passed...),
			Reads: "aaab" + string(slices.Repeat([]byte("c"), 250)) + "\x00\x00",
			Alone: true,
		},
	}
}
