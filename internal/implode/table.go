package implode

import "math/bits"

const (
	// longest is how many bits a code has at most.
	longest = 16

	// An entry of a table is a symbol above the length of its code.
	lengthBits = 5
	lengthMask = 1<<lengthBits - 1
)

// table reads the codes of one alphabet, a code's bits taken as a number
// with the first bit of the code lowest, as they come in the data once
// each is turned the other way.
type table struct {
	shortest uint     // the bits the shortest code has
	mask     uint64   // as many ones as the longest code has bits
	codes    []uint16 // an entry for every number of that many bits
}

// build makes the table of an alphabet from the length of each symbol's
// code, 1 to 16, and reports whether the lengths are those of a code:
// every sequence of bits begins with one code and one only.
func (t *table) build(sizes []uint8) bool {
	var count [longest + 1]int

	for _, size := range sizes {
		count[size]++
	}

	// The first code of each length, when codes are numbered in order of
	// length, then of symbol.
	var next [longest + 1]int

	code, most := 0, 0

	for size := 1; size <= longest; size++ {
		code <<= 1
		next[size] = code
		code += count[size]

		if count[size] != 0 {
			most = size
		}

		if most != 0 && t.shortest == 0 {
			t.shortest = uint(size) // #nosec G115 -- 16 at most
		}
	}

	// What is left of the codes of the longest length is none, when the
	// code is whole.
	if code != 1<<longest {
		return false
	}

	t.mask = 1<<most - 1
	t.codes = make([]uint16, 1<<most)

	for symbol, size := range sizes {
		// #nosec G115 -- a code of 16 bits at most
		turned := int(bits.Reverse16(uint16(next[size])) >> (longest - size))
		entry := uint16(symbol<<lengthBits | int(size)) // #nosec G115 -- a symbol below 256

		for at := turned; at < len(t.codes); at += 1 << size {
			t.codes[at] = entry
		}

		next[size]++
	}

	return true
}
