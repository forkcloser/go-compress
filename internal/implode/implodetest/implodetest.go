// Package implodetest writes imploded data, method 6 of a zip archive, for
// tests of what reads it: nothing in this module writes it otherwise.
package implodetest

import (
	"slices"
	"strings"

	"github.com/forkcloser/go-compress/internal/deflate64/deflate64test"
	"github.com/forkcloser/go-compress/internal/implode"
)

const (
	// Symbols is how many symbols the alphabet of the lengths of matches
	// has, and that of the higher bits of how far back they are.
	Symbols = 64

	// Literals is how many symbols the alphabet of the bytes has.
	Literals = 256

	// longer is the symbol of a length that a byte adds to.
	longer = Symbols - 1

	// extra is the most that byte adds.
	extra = 255

	longest = 16 // the bits a code has at most
)

// Token is a byte of the data, or a match when its length is not 0: that
// many bytes, the same as those that far back.
type Token struct {
	Literal      byte
	Length, Back int
}

// shape is what a member's flags say of its data: how many bits of how
// far back a match is are written as they are, and how long the shortest
// match is.
func shape(flags uint16) (low uint, least int) {
	low, least = 6, 2

	if flags&implode.Wide != 0 {
		low++
	}

	if flags&implode.Coded != 0 {
		least++
	}

	return low, least
}

// Tokens is data as bytes and matches, as long and as far back as a
// member with those flags has them: at each place, the longest match with
// the place before where the same first bytes were.
func Tokens(data []byte, flags uint16) []Token {
	low, least := shape(flags)
	most, farthest := least+longer+extra, Symbols<<low

	var tokens []Token

	seen := map[string]int{}

	for place := 0; place < len(data); {
		length, back := 1, 0

		if place+least <= len(data) {
			if before, found := seen[string(data[place:place+least])]; found && place-before <= farthest {
				length, back = same(data, place, before, most), place-before
			}
		}

		if back == 0 {
			tokens = append(tokens, Token{Literal: data[place]})
		} else {
			tokens = append(tokens, Token{Length: length, Back: back})
		}

		for ; length > 0 && place+least <= len(data); length-- {
			seen[string(data[place:place+least])] = place
			place++
		}

		place += length
	}

	return tokens
}

// same is how many bytes at a place are those at a place before, up to a
// number.
func same(data []byte, place, before, longest int) int {
	length := 0
	for length < longest && place+length < len(data) && data[place+length] == data[before+length] {
		length++
	}

	return length
}

// Stream is imploded data as it is written, bit by bit.
type Stream struct {
	out  []byte
	bits uint64
	held uint
}

// Bits adds the count lowest bits of a value, the lowest first.
func (s *Stream) Bits(value uint64, count uint) {
	s.bits |= value & (1<<count - 1) << s.held
	s.held += count

	for s.held >= 8 {
		s.out = append(s.out, byte(s.bits)) // #nosec G115 -- the lowest byte of them
		s.bits >>= 8
		s.held -= 8
	}
}

// Bytes is the data so far, its last byte filled with zeros.
func (s *Stream) Bytes() []byte {
	if s.held == 0 {
		return slices.Clone(s.out)
	}

	return append(slices.Clone(s.out), byte(s.bits)) // #nosec G115 -- the lowest byte of them
}

// Code adds a code of that many bits as the data has it: its highest bit
// first, and every bit the other way.
func (s *Stream) Code(value, length int) {
	for at := length - 1; at >= 0; at-- {
		s.Bits(uint64(^value>>at)&1, 1) // #nosec G115 -- one bit of a code
	}
}

// Runs adds code lengths as the data begins with them: a byte that says
// how many runs follow, which is any number here, and a byte for each run,
// which is a length and how many symbols in a row have it, 16 at most.
func (s *Stream) Runs(said int, runs ...[2]int) {
	s.Bits(uint64(said-1), 8) // #nosec G115 -- a byte, whatever the test says

	for _, run := range runs {
		s.Bits(uint64(run[1]-1)<<4|uint64(run[0]-1), 8) // #nosec G115 -- four bits each
	}
}

// Lengths adds the code lengths of an alphabet, one for each symbol, in as
// few runs as they make.
func (s *Stream) Lengths(sizes []int) {
	var runs [][2]int

	for _, size := range sizes {
		if last := len(runs) - 1; last >= 0 && runs[last][0] == size && runs[last][1] < 16 {
			runs[last][1]++
		} else {
			runs = append(runs, [2]int{size, 1})
		}
	}

	s.Runs(len(runs), runs...)
}

// Even is the lengths of a code for that many symbols, all of one length.
func Even(symbols int) []int {
	size := 0
	for 1<<size < symbols {
		size++
	}

	return slices.Repeat([]int{size}, symbols)
}

// Steep is the lengths of a code for that many symbols, 64 or 256, whose
// first ones have codes of one bit, of two, and so on, and whose last ones
// have codes of 16 bits, the longest there are.
func Steep(symbols int) []int {
	rising := 10
	if symbols == Literals {
		rising = 8
	}

	var sizes []int

	for size := 1; size <= rising; size++ {
		sizes = append(sizes, size)
	}

	// What is left is a code of that many bits, in units of the longest
	// code: codes of 15 bits take two each.
	left := 1 << (longest - rising)
	shorter := left - (symbols - rising)

	sizes = append(sizes, slices.Repeat([]int{longest - 1}, shorter)...)

	return append(sizes, slices.Repeat([]int{longest}, symbols-rising-shorter)...)
}

// Data is imploded data written a token at a time.
type Data struct {
	stream Stream
	flags  uint16
	sizes  [3][]int
	codes  [3][]int
}

// Begun is such data, for a member with those flags, after the code
// lengths it begins with: those of the bytes, which are written only when
// the flags say the bytes are in a code and may be none when they do not,
// of the lengths of matches, and of the higher bits of how far back they
// are.
func Begun(flags uint16, literals, lengths, places []int) *Data {
	data := &Data{flags: flags, sizes: [3][]int{literals, lengths, places}}

	for which, sizes := range data.sizes {
		if which == 0 && flags&implode.Coded == 0 {
			continue
		}

		data.codes[which] = deflate64test.Codes(sizes)
		data.stream.Lengths(sizes)
	}

	return data
}

// Byte adds a byte.
func (d *Data) Byte(value byte) *Data {
	d.stream.Bits(1, 1)

	if d.flags&implode.Coded != 0 {
		d.stream.Code(d.codes[0][value], d.sizes[0][value])
	} else {
		d.stream.Bits(uint64(value), 8)
	}

	return d
}

// Match adds a match of that many bytes, that far back.
func (d *Data) Match(length, back int) *Data {
	low, least := shape(d.flags)
	far, symbol := (back-1)>>low, min(length-least, longer)

	d.stream.Bits(0, 1)
	d.stream.Bits(uint64(back-1), low) // #nosec G115 -- its lower bits
	d.stream.Code(d.codes[2][far], d.sizes[2][far])
	d.stream.Code(d.codes[1][symbol], d.sizes[1][symbol])

	if symbol == longer {
		d.stream.Bits(uint64(length-least-longer), 8) // #nosec G115 -- a byte
	}

	return d
}

// Bytes is the data so far, its last byte filled with zeros.
func (d *Data) Bytes() []byte {
	return d.stream.Bytes()
}

// Implode is data imploded as a member with those flags holds it, in
// codes made for it: the more a symbol is used, the shorter its code.
func Implode(data []byte, flags uint16) []byte {
	low, least := shape(flags)
	tokens := Tokens(data, flags)

	// Every symbol has a code, used or not.
	used := [3][]int{
		slices.Repeat([]int{1}, Literals), slices.Repeat([]int{1}, Symbols), slices.Repeat([]int{1}, Symbols),
	}

	for _, token := range tokens {
		if token.Length == 0 {
			used[0][token.Literal]++
		} else {
			used[1][min(token.Length-least, longer)]++
			used[2][(token.Back-1)>>low]++
		}
	}

	return Written(tokens, flags, deflate64test.Sizes(used[0], longest), deflate64test.Sizes(used[1], longest),
		deflate64test.Sizes(used[2], longest))
}

// Written is tokens as a member with those flags holds them, in codes of
// those lengths.
func Written(tokens []Token, flags uint16, literals, lengths, places []int) []byte {
	data := Begun(flags, literals, lengths, places)

	for _, token := range tokens {
		if token.Length == 0 {
			data.Byte(token.Literal)
		} else {
			data.Match(token.Length, token.Back)
		}
	}

	return data.Bytes()
}

// Case is data no writer of the format writes, in a member of those flags
// and of that length, and what a reader makes of it as Info-ZIP's unzip
// does: it refuses the data, or reads those bytes of it, for which it
// needs that many bytes of data, the data's own or more.
type Case struct {
	Data    []byte
	Flags   uint16
	Size    uint64
	Reads   string
	Used    int
	Refused bool
}

// flat is data for a member with those flags, begun with codes that are
// all of one length.
func flat(flags uint16) *Data {
	return Begun(flags, Even(Literals), Even(Symbols), Even(Symbols))
}

// sound is data of eight bytes to the bit, which a member of eleven bytes
// with those flags holds.
func sound(flags uint16) *Data {
	return flat(flags).Byte('a').Byte('b').Byte('c').Match(6, 3).Byte('d').Byte('e')
}

// Unwritten are such cases, by what is odd about each.
//
//nolint:mnd // lengths and bytes, as a test names them
func Unwritten() map[string]Case {
	// A case that needs the bytes its data has, and no other.
	exact := func(data *Data, size uint64, reads string) Case {
		return Case{Data: data.Bytes(), Flags: data.flags, Size: size, Reads: reads, Used: len(data.Bytes())}
	}

	whole := len(sound(0).Bytes())

	cases := map[string]Case{
		"a match that begins before the data": exact(flat(0).Byte('a').Match(5, 3), 6, "a\x00\x00a\x00\x00"),
		"a match before any byte, as far back as one is": exact(
			flat(implode.Wide).Match(4, 8192).Byte('z'), 5, "\x00\x00\x00\x00z",
		),
		"a last match that goes past the member's length": exact(
			flat(0).Byte('a').Byte('b').Match(10, 2), 5, "abababababab",
		),
		"bytes after the data's last": {
			Data: append(sound(0).Bytes(), "more"...), Size: 11, Reads: "abcabcabcde", Used: whole,
		},
		"a member of no length": {Data: sound(0).Bytes(), Used: len(flat(0).Bytes())},

		// A bit of one is a byte, and the eight after it the byte itself:
		// nine bytes of ones are eight bytes of them.
		"data that ends before the member does": {
			Data: sound(0).Bytes(), Size: 19, Reads: "abcabcabcde" + strings.Repeat("\xff", 8), Used: whole + 9,
		},

		// In a code, the bits after that one are the first symbol's code.
		"data in a code that ends before the member does": {
			Data: sound(implode.Coded).Bytes(), Flags: implode.Coded, Size: 21,
			Reads: "abcabcabcde" + strings.Repeat("\x00", 10), Used: len(sound(implode.Coded).Bytes()) + 12,
		},
	}

	for name, refused := range refused() {
		cases[name] = Case{Data: refused.Bytes(), Flags: implode.Coded, Size: 4, Refused: true}
	}

	// A byte of ones is sixteen symbols of sixteen bits: with them, these
	// lengths are those of a whole code.
	var cut Stream

	cut.Lengths(Even(Symbols))
	cut.Runs(12, [2]int{6, 16}, [2]int{6, 16}, [2]int{6, 1}, [2]int{4, 6}, [2]int{5, 3}, [2]int{7, 1},
		[2]int{8, 1}, [2]int{9, 1}, [2]int{10, 1}, [2]int{11, 1}, [2]int{12, 1})

	cases["lengths that end with the data, and are a whole code with ones after them"] = Case{
		Data: cut.Bytes(), Size: 3, Reads: "\xff\xff\xff", Used: len(cut.Bytes()) + 5,
	}

	return cases
}

// refused is the beginning of data that is refused, for a member whose
// bytes are in a code: the lengths of a whole code for a symbol more than
// an alphabet has, and for one less, lengths that leave no room for one
// another, and lengths that leave sequences of bits which begin with no
// code, in each alphabet; and data that ends in them, or before them.
//
//nolint:mnd // lengths, as a test names them
func refused() map[string]*Stream {
	const alphabets = 3

	cases := map[string]*Stream{"no data at all": {}}

	for which, alphabet := range [alphabets]string{"bytes", "lengths", "distances"} {
		symbols := Symbols
		if which == 0 {
			symbols = Literals
		}

		whole := Even(symbols)
		less := slices.Concat([]int{whole[0] - 1}, whole[1:])
		more := slices.Concat([]int{whole[0] + 1}, whole[1:])

		// A code is whole all the same with two codes of a bit more for
		// one, and with one of a bit less for two.
		for kind, sizes := range map[string][]int{
			"lengths for a symbol more than there are of ":  append(slices.Clone(more), more[0]),
			"lengths for a symbol less than there are of ":  less[:len(less)-1],
			"lengths that leave no room for one another, ":  less,
			"lengths that leave bits which begin no code, ": more,
		} {
			var stream Stream

			for before := range which {
				stream.Lengths(Even([alphabets]int{Literals, Symbols, Symbols}[before]))
			}

			stream.Lengths(sizes)

			for after := which + 1; after < alphabets; after++ {
				stream.Lengths(Even(Symbols))
			}

			stream.Bits(0x5a5a5a5a, 32)

			cases[kind+alphabet] = &stream
		}

		// The run that is missing is a byte of ones: sixteen symbols of
		// sixteen bits each, which make no whole code with the others.
		var ends Stream

		for before := range which {
			ends.Lengths(Even([alphabets]int{Literals, Symbols, Symbols}[before]))
		}

		ends.Runs(symbols/16, slices.Repeat([][2]int{{whole[0], 16}}, symbols/16-1)...)

		cases["data that ends in the lengths of "+alphabet] = &ends
	}

	return cases
}
