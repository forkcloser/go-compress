// Package inflatetest writes Deflate and Deflate64 streams for tests:
// nothing in this module writes Deflate64 otherwise. It favours a stream a
// test can choose the shape of over a small one.
package inflatetest

import (
	"encoding/binary"
	"math/bits"
	"slices"

	"github.com/forkcloser/go-compress/internal/inflate"
)

// The longest match of Deflate64 and the farthest back, and those of
// Deflate.
const (
	Longest         = 65538
	Farthest        = 65536
	DeflateLongest  = 258
	DeflateFarthest = 32768
)

// Token is a byte of the data, or a match when its length is not 0: that
// many bytes, the same as those that far back.
type Token struct {
	Literal      byte
	Length, Back int
}

// Tokens is data as bytes and matches no longer and no farther back than
// asked: at each place, the longest match with the place before where the
// same three bytes were.
func Tokens(data []byte, longest, farthest int) []Token {
	const least = 3

	var tokens []Token

	seen := map[[least]byte]int{}

	for place := 0; place < len(data); {
		length, back := 1, 0

		if place+least <= len(data) {
			if before, found := seen[[least]byte(data[place:])]; found && place-before <= farthest {
				length, back = same(data, place, before, longest), place-before
			}
		}

		if length < least {
			tokens = append(tokens, Token{Literal: data[place]})
			length = 1
		} else {
			tokens = append(tokens, Token{Length: length, Back: back})
		}

		for ; length > 0 && place+least <= len(data); length-- {
			seen[[least]byte(data[place:])] = place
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

// Stream is a stream as it is written, bit by bit.
type Stream struct {
	// Format is the one its matches are written in, which are to stay
	// within what it has.
	Format inflate.Format

	// Lead is how many of the first code lengths of each dynamic block
	// written from now on, which are to be those of no code, are written
	// as runs of the length before, where none is: none, or three at
	// least. No writer of the format writes such a block.
	Lead int

	out  []byte
	bits uint64
	held uint
}

// Bits adds the count lowest bits of a value, the lowest first.
func (s *Stream) Bits(value uint64, count uint) {
	s.bits |= value << s.held
	s.held += count

	for s.held >= 8 {
		s.out = append(s.out, byte(s.bits)) // #nosec G115 -- the lowest byte of them
		s.bits >>= 8
		s.held -= 8
	}
}

// Bytes is the stream so far, its last byte filled with zeros.
func (s *Stream) Bytes() []byte {
	if s.held == 0 {
		return slices.Clone(s.out)
	}

	return append(slices.Clone(s.out), byte(s.bits)) // #nosec G115 -- the lowest byte of them
}

// Code adds a code of that many bits, whose first bit is its highest.
func (s *Stream) Code(value, length int) {
	// #nosec G115 -- a code of 15 bits at most
	s.Bits(uint64(bits.Reverse16(uint16(value))>>(16-length)), uint(length))
}

// Begin adds the three bits a block begins with: whether it is the last,
// and its kind, 0 to 3.
func (s *Stream) Begin(kind uint64, last bool) {
	if last {
		s.Bits(1, 1)
	} else {
		s.Bits(0, 1)
	}

	s.Bits(kind, 2)
}

// Stored adds a stored block of data, 65535 bytes at most.
func (s *Stream) Stored(data []byte, last bool) {
	s.Begin(0, last)
	s.Bits(0, (8-s.held%8)%8)

	length := uint16(len(data)) // #nosec G115 -- the caller's to keep within
	s.out = binary.LittleEndian.AppendUint16(s.out, length)
	s.out = binary.LittleEndian.AppendUint16(s.out, ^length)
	s.out = append(s.out, data...)
}

// Fixed adds a block of tokens in the codes of the format.
//
//nolint:mnd // the lengths the format gives those codes, and where each begins
func (s *Stream) Fixed(tokens []Token, last bool) {
	var sizes [288]int

	for symbol := range sizes {
		switch {
		case symbol < 144:
			sizes[symbol] = 8
		case symbol < 256:
			sizes[symbol] = 9
		case symbol < 280:
			sizes[symbol] = 7
		default:
			sizes[symbol] = 8
		}
	}

	places := slices.Repeat([]int{5}, 32)

	s.Begin(1, last)
	s.tokens(tokens, sizes[:], places)
}

// Dynamic adds a block of tokens in codes made for them, which it carries.
func (s *Stream) Dynamic(tokens []Token, last bool) {
	const (
		symbols = 286
		places  = 32
		longest = 15
	)

	used, far := make([]int, symbols), make([]int, places)
	used[256] = 1

	for _, token := range tokens {
		if token.Length == 0 {
			used[token.Literal]++

			continue
		}

		length, _, _ := lengthCode(token.Length, s.Format)
		back, _, _ := backCode(token.Back)

		used[length]++
		far[back]++
	}

	// No more lengths than are used: Deflate has two codes fewer.
	sizes, backs := Sizes(used, longest), Sizes(far, longest)
	for len(sizes) > 257 && sizes[len(sizes)-1] == 0 {
		sizes = sizes[:len(sizes)-1]
	}

	for len(backs) > 1 && backs[len(backs)-1] == 0 {
		backs = backs[:len(backs)-1]
	}

	s.Begin(2, last)
	s.Lengths(sizes, backs)
	s.tokens(tokens, sizes, backs)
}

// run is a code of the first alphabet: a length, or a run with what its
// bits hold, how many more it is than the shortest run of its kind.
type run struct{ symbol, more int }

// The codes of the first alphabet that are a run: of the length before,
// of no length, and of no length eleven times at least.
const (
	again = 16 + iota
	zeros
	zerosFar
)

// Lengths adds the code lengths a dynamic block carries, for its two
// alphabets, after their counts: as runs where a length repeats.
//
//nolint:mnd // the format's own numbers: what the counts leave out, and the widths of what is written
func (s *Stream) Lengths(sizes, backs []int) {
	const limit = 7

	runs := s.runs(slices.Concat(sizes, backs))

	used := make([]int, 19)
	for _, each := range runs {
		used[each.symbol]++
	}

	order := []int{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}
	first := Sizes(used, limit)

	s.Bits(uint64(len(sizes)-257), 5) // #nosec G115 -- 257 lengths place least
	s.Bits(uint64(len(backs)-1), 5)   // #nosec G115 -- one length place least
	s.Bits(uint64(len(order)-4), 4)   // #nosec G115 -- nineteen

	for _, symbol := range order {
		s.Bits(uint64(first[symbol]), 3) // #nosec G115 -- 7 place most
	}

	codes := Codes(first)

	for _, each := range runs {
		s.Code(codes[each.symbol], first[each.symbol])

		switch each.symbol {
		case again:
			s.Bits(uint64(each.more), 2) // #nosec G115 -- 0 to 3
		case zeros:
			s.Bits(uint64(each.more), 3) // #nosec G115 -- 0 to 7
		case zerosFar:
			s.Bits(uint64(each.more), 7) // #nosec G115 -- 0 to 127
		}
	}
}

// runs are code lengths as they are written, as runs where a length
// repeats, after the runs Lead asks for.
//
//nolint:mnd // the format's own numbers: how long a run of each kind is
func (s *Stream) runs(all []int) []run {
	var runs []run

	// Runs of three, and a last one of what is left.
	for left := s.Lead; left != 0; {
		same := left
		if left >= 6 {
			same = 3
		}

		runs = append(runs, run{again, same - 3})
		left -= same
	}

	for place := s.Lead; place < len(all); {
		same := 1
		for place+same < len(all) && all[place+same] == all[place] {
			same++
		}

		switch {
		case all[place] == 0 && same >= 11:
			same = min(same, 138)
			runs = append(runs, run{zerosFar, same - 11})
		case all[place] == 0 && same >= 3:
			runs = append(runs, run{zeros, same - 3})
		case same >= 4:
			// The length, then how many more of it.
			same = min(same-1, 6)
			runs = append(runs, run{all[place], 0}, run{again, same - 3})
			same++
		default:
			same = 1

			runs = append(runs, run{all[place], 0})
		}

		place += same
	}

	return runs
}

// tokens adds tokens and the end of their block, in the codes of those
// lengths.
func (s *Stream) tokens(tokens []Token, sizes, backs []int) {
	codes, far := Codes(sizes), Codes(backs)

	for _, token := range tokens {
		if token.Length == 0 {
			s.Code(codes[token.Literal], sizes[token.Literal])

			continue
		}

		length, more, width := lengthCode(token.Length, s.Format)
		s.Code(codes[length], sizes[length])
		s.Bits(uint64(more), width) // #nosec G115 -- what is left of a length

		back, more, width := backCode(token.Back)
		s.Code(far[back], backs[back])
		s.Bits(uint64(more), width) // #nosec G115 -- what is left of a distance
	}

	s.Code(codes[256], sizes[256])
}

// Block is a dynamic block, the last of its stream, written a code at a
// time: one that no writer of the format would write.
type Block struct {
	stream       Stream
	sizes, backs []int
	codes, far   []int
}

// Declared is such a block after the code lengths it carries: for that
// many literal and length codes and that many distance codes, of which
// those named have a code of that length.
func Declared(codes, places int, sizes, backs map[int]int) *Block {
	block := &Block{sizes: make([]int, codes), backs: make([]int, places)}

	for symbol, size := range sizes {
		block.sizes[symbol] = size
	}

	for place, size := range backs {
		block.backs[place] = size
	}

	block.stream.Begin(2, true)
	block.stream.Lengths(block.sizes, block.backs)
	block.codes, block.far = Codes(block.sizes), Codes(block.backs)

	return block
}

// Alone is the beginning of a dynamic block, the last of its stream, whose
// first alphabet is one code of one bit, for that symbol: the block's
// counts, for 257 literal and length codes and one distance code, and that
// alphabet. The 258 code lengths follow, a bit of 0 for each code.
//
//nolint:mnd // the format's own numbers: the alphabet's nineteen lengths, of three bits
func Alone(symbol int) *Stream {
	stream := &Stream{}

	stream.Begin(2, true)
	stream.Bits(0, 5)
	stream.Bits(0, 5)
	stream.Bits(19-4, 4)

	for _, each := range []int{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15} {
		if each == symbol {
			stream.Bits(1, 3)
		} else {
			stream.Bits(0, 3)
		}
	}

	return stream
}

// Symbols adds the codes of literals, of lengths, or of the end of the
// block.
func (b *Block) Symbols(symbols ...int) *Block {
	for _, symbol := range symbols {
		b.stream.Code(b.codes[symbol], b.sizes[symbol])
	}

	return b
}

// Back adds a distance code.
func (b *Block) Back(place int) *Block {
	b.stream.Code(b.far[place], b.backs[place])

	return b
}

// Bits adds bits as they are.
func (b *Block) Bits(value uint64, count uint) *Block {
	b.stream.Bits(value, count)

	return b
}

// Bytes is the stream so far, its last byte filled with zeros.
func (b *Block) Bytes() []byte {
	return b.stream.Bytes()
}

// lengthCode is the code of a match's length, and the bits that follow it.
// The last code is the longest match of Deflate, and any longer one of
// Deflate64, in which that length is written as the code before.
//
//nolint:mnd // the format's own numbers: the first length code, and the longest match before the last one
func lengthCode(length int, format inflate.Format) (code, more int, width uint) {
	const last = 285

	switch {
	case length > DeflateLongest:
		return last, length - 3, 16
	case length == DeflateLongest && format == inflate.Deflate:
		return last, 0, 0
	}

	base := []int{
		3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31,
		35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227,
	}
	widths := []uint{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5}

	found := len(base) - 1
	for base[found] > length {
		found--
	}

	return 257 + found, length - base[found], widths[found]
}

// backCode is the code of how far back a match is, and the bits that
// follow it.
func backCode(back int) (code, more int, width uint) {
	base := []int{
		1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193,
		257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577, 32769, 49153,
	}

	found := len(base) - 1
	for base[found] > back {
		found--
	}

	// #nosec G115 -- 0 to 14
	return found, back - base[found], uint(max(found/2-1, 0))
}

// Sizes is a length for the code of each symbol that is used, no longer
// than a limit, which makes a whole code of them: at least two symbols get
// one, as zlib has it.
func Sizes(used []int, limit int) []int {
	weights := slices.Clone(used)

	for forced := 0; len(weights)-count(weights, 0) < 2; forced++ {
		if weights[forced] == 0 {
			weights[forced] = 1
		}
	}

	for {
		sizes := huffman(weights)
		if slices.Max(sizes) <= limit {
			return sizes
		}

		// Flatter weights make a shallower code.
		for at, weight := range weights {
			if weight != 0 {
				weights[at] = weight/2 + 1
			}
		}
	}
}

// count is how many times a value is in a list.
func count(list []int, value int) int {
	found := 0

	for _, each := range list {
		if each == value {
			found++
		}
	}

	return found
}

// huffman is the length of each symbol's code in a Huffman code for those
// weights, and 0 for a symbol of no weight.
func huffman(weights []int) []int {
	type node struct {
		weight  int
		symbols []int
	}

	var nodes []node

	for symbol, weight := range weights {
		if weight != 0 {
			nodes = append(nodes, node{weight, []int{symbol}})
		}
	}

	sizes := make([]int, len(weights))

	for len(nodes) > 1 {
		slices.SortStableFunc(nodes, func(one, other node) int { return one.weight - other.weight })

		joined := node{nodes[0].weight + nodes[1].weight, slices.Concat(nodes[0].symbols, nodes[1].symbols)}
		for _, symbol := range joined.symbols {
			sizes[symbol]++
		}

		nodes = append([]node{joined}, nodes[2:]...)
	}

	return sizes
}

// Codes is the code of each symbol, for those lengths: in order of length,
// then of symbol.
func Codes(sizes []int) []int {
	codes := make([]int, len(sizes))
	code := 0

	for size := 1; size <= slices.Max(sizes); size++ {
		for symbol, has := range sizes {
			if has == size {
				codes[symbol] = code
				code++
			}
		}

		code <<= 1
	}

	return codes
}
