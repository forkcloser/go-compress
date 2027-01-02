package inflate

import "math/bits"

const (
	// longest is how many bits a code has at most.
	longest = 15

	// direct is how many bits of a code the first part of a table is read
	// by: a longer code is read in two steps.
	direct = 9

	// An entry of a table is a symbol above the length of its code, or of a
	// code longer than direct, in the first part, the number of the part
	// that holds the codes which begin so, above a length of direct+1.
	lengthBits = 4
	lengthMask = 1<<lengthBits - 1
)

// table reads the codes of one alphabet, a code's bits taken as a number
// with the first bit of the code lowest, as they come in the stream.
type table struct {
	shortest uint // the bits the shortest code has
	wide     uint // the bits the longest code has beyond direct
	first    [1 << direct]uint16
	rest     []uint16 // parts of 1<<wide entries, for the bits beyond direct
}

// build makes the table of an alphabet from the length of each symbol's
// code, where 0 is a symbol with none. It is the longest of those lengths,
// and what they leave of a code: nothing when every sequence of bits begins
// with one code and one only, more than nothing when some begin with none,
// and less when some would begin with two, which makes no table. A
// sequence that begins with no code is read as no symbol.
func (t *table) build(sizes []uint8) (most, left int) {
	var count [longest + 1]int

	for _, size := range sizes {
		count[size]++
	}

	*t = table{rest: t.rest[:0]}

	// The first code of each length, when codes are numbered in order of
	// length, then of symbol.
	var next [longest + 1]int

	code := 0

	for size := 1; size <= longest; size++ {
		code <<= 1
		next[size] = code
		code += count[size]

		if count[size] != 0 {
			most = size
		}

		if most != 0 && t.shortest == 0 {
			t.shortest = uint(size) // #nosec G115 -- 15 at most
		}
	}

	// In codes of the longest length a code can have.
	if left = 1<<longest - code; left < 0 {
		return most, left
	}

	t.wide = uint(max(most-direct, 0)) // #nosec G115 -- 6 at most

	for symbol, size := range sizes {
		if size != 0 {
			t.set(symbol, size, next[size])
			next[size]++
		}
	}

	return most, left
}

// set gives a symbol its code, of that many bits: in the first part at
// every place whose lowest bits are the code, or, for a longer code, in
// the part of those that begin as it does, which is made when the first
// of them comes.
func (t *table) set(symbol int, size uint8, code int) {
	// #nosec G115 -- a code of 15 bits at most
	turned := int(bits.Reverse16(uint16(code)) >> (16 - size))
	entry := uint16(symbol<<lengthBits | int(size)) // #nosec G115 -- a symbol below 288

	if size <= direct {
		for at := turned; at < len(t.first); at += 1 << size {
			t.first[at] = entry
		}

		return
	}

	low := turned & (1<<direct - 1)
	if t.first[low] == 0 {
		part := len(t.rest) >> t.wide

		t.first[low] = uint16(part<<lengthBits | (direct + 1)) // #nosec G115 -- 512 parts at most
		t.rest = append(t.rest, make([]uint16, 1<<t.wide)...)
	}

	part := t.rest[int(t.first[low]>>lengthBits)<<t.wide:]
	for at := turned >> direct; at < 1<<t.wide; at += 1 << (size - direct) {
		part[at] = entry
	}
}

// fixedTables are the two tables of a block that carries none.
//
//nolint:mnd // the lengths the format gives the codes of such a block, and where each begins
func fixedTables() *[2]table {
	var sizes [288]uint8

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

	var places [distances]uint8

	for place := range places {
		places[place] = 5
	}

	tables := &[2]table{}
	tables[0].build(sizes[:])
	tables[1].build(places[:])

	return tables
}
