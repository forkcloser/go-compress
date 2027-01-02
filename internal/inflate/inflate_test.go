package inflate_test

import (
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/forkcloser/go-compress/internal/inflate"
	"github.com/forkcloser/go-compress/internal/inflate/inflatetest"
)

// noise is that many bytes that do not repeat, the same on every run.
func noise(length int, seed uint64) []byte {
	source := rand.New(rand.NewPCG(seed, seed))
	out := make([]byte, length)

	for at := range out {
		out[at] = byte(source.UintN(256))
	}

	return out
}

// samples are data that each ask something else of a format: nothing, one
// byte, text, bytes that do not repeat, one byte repeated further than a
// match of Deflate goes, a repeat as far back as Deflate reaches, one as
// far back as the window reaches and one byte less, and repeats that go
// around the window several times.
func samples() map[string][]byte {
	near := noise(inflatetest.DeflateFarthest, 8)
	far := noise(inflatetest.Farthest, 2)
	lap := noise(50000, 3)

	return map[string][]byte{
		"nothing":  nil,
		"one byte": []byte("a"),
		"text":     []byte(strings.Repeat("the quick brown fox jumps over the lazy dog, and again. ", 300)),
		"noise":    noise(100000, 1),
		"zeros":    make([]byte, 300000),
		"far":      slices.Concat(near, near[:300]),
		"farthest": slices.Concat(far, far[:5000], []byte("x"), far[5000:9000]),
		"laps":     bytes.Repeat(lap, 9),
	}
}

// The ways a stream is written of the same tokens: in the format's codes,
// in codes of its own, and in blocks of five hundred tokens that take
// turns.
const (
	fixed   = "fixed"
	dynamic = "dynamic"
	blocks  = "blocks"
)

// limits is a format, with the longest match it has and the farthest back.
type limits struct {
	format            inflate.Format
	longest, farthest int
}

// formats are the two, by name.
func formats() map[string]limits {
	return map[string]limits{
		"Deflate":   {inflate.Deflate, inflatetest.DeflateLongest, inflatetest.DeflateFarthest},
		"Deflate64": {inflate.Deflate64, inflatetest.Longest, inflatetest.Farthest},
	}
}

// written is a stream of tokens in a format, in one of those ways.
func written(tokens []inflatetest.Token, how string, format inflate.Format) []byte {
	stream := inflatetest.Stream{Format: format}

	switch how {
	case fixed:
		stream.Fixed(tokens, true)
	case dynamic:
		stream.Dynamic(tokens, true)
	default:
		const each = 500

		for at, turn := 0, 0; ; at, turn = at+each, turn+1 {
			block := tokens[min(at, len(tokens)):min(at+each, len(tokens))]
			last := at+each >= len(tokens)

			if turn%2 == 0 {
				stream.Dynamic(block, last)
			} else {
				stream.Fixed(block, last)
			}

			if last {
				break
			}
		}
	}

	return stream.Bytes()
}

// inflated is a stream of a format read to its end.
func inflated(t *testing.T, stream []byte, format inflate.Format) []byte {
	t.Helper()

	out, err := io.ReadAll(inflate.NewReader(bytes.NewReader(stream), format))
	if err != nil {
		t.Fatalf("after %d bytes: %v", len(out), err)
	}

	return out
}

// TestInflatesWhatWasWritten: data written as bytes and matches, as long
// and as far back as a format has them, in each kind of block, is read
// back as it was, in both formats.
func TestInflatesWhatWasWritten(t *testing.T) {
	t.Parallel()

	for which, format := range formats() {
		for name, data := range samples() {
			tokens := inflatetest.Tokens(data, format.longest, format.farthest)

			for _, how := range []string{fixed, dynamic, blocks} {
				got := inflated(t, written(tokens, how, format.format), format.format)
				if !bytes.Equal(got, data) {
					t.Errorf("%s, %s, %s: %d bytes read, %d written", which, name, how, len(got), len(data))
				}
			}
		}
	}
}

// TestMatchesAsLongAndAsFarAsAFormatHasThem: the samples do hold the
// longest match of each format and the farthest, so that reading them back
// is reading those.
func TestMatchesAsLongAndAsFarAsAFormatHasThem(t *testing.T) {
	t.Parallel()

	for which, format := range formats() {
		longest, farthest := 0, 0

		for _, data := range samples() {
			for _, token := range inflatetest.Tokens(data, format.longest, format.farthest) {
				longest, farthest = max(longest, token.Length), max(farthest, token.Back)
			}
		}

		if longest != format.longest || farthest != format.farthest {
			t.Errorf("%s: longest match %d, farthest %d", which, longest, farthest)
		}
	}
}

// TestReadsDeflateAsFlateDoes: compress/flate reads the same bytes from a
// stream of Deflate. One written as Deflate64 whose matches stay within
// what Deflate has is Deflate too, and is read the same as both.
func TestReadsDeflateAsFlateDoes(t *testing.T) {
	t.Parallel()

	for name, data := range samples() {
		tokens := inflatetest.Tokens(data, inflatetest.DeflateLongest, inflatetest.DeflateFarthest)

		for which, format := range formats() {
			for _, how := range []string{fixed, dynamic, blocks} {
				stream := written(tokens, how, format.format)

				theirs, err := io.ReadAll(flate.NewReader(bytes.NewReader(stream)))
				if err != nil {
					t.Fatalf("%s, %s, written as %s: compress/flate: %v", name, how, which, err)
				}

				got, same := inflated(t, stream, inflate.Deflate), inflated(t, stream, format.format)
				if !bytes.Equal(got, data) || !bytes.Equal(same, data) || !bytes.Equal(theirs, data) {
					t.Errorf("%s, %s, written as %s: %d bytes read, %d by compress/flate, %d written",
						name, how, which, len(got), len(theirs), len(data))
				}
			}
		}
	}
}

// deflated is data as compress/flate writes it at a level.
func deflated(tb testing.TB, data []byte, level int) []byte {
	tb.Helper()

	var packed bytes.Buffer

	writer, err := flate.NewWriter(&packed, level)
	if err != nil {
		tb.Fatal(err)
	}

	if _, err = writer.Write(data); err != nil {
		tb.Fatal(err)
	}

	if err = writer.Close(); err != nil {
		tb.Fatal(err)
	}

	return packed.Bytes()
}

// TestReadsWhatFlateWrites: what compress/flate writes of the samples, at
// each of its levels, is read back as Deflate.
func TestReadsWhatFlateWrites(t *testing.T) {
	t.Parallel()

	for name, data := range samples() {
		for level := flate.HuffmanOnly; level <= flate.BestCompression; level++ {
			if got := inflated(t, deflated(t, data, level), inflate.Deflate); !bytes.Equal(got, data) {
				t.Errorf("%s, level %d: %d bytes read, %d written", name, level, len(got), len(data))
			}
		}
	}
}

// TestStoredBlocks: stored blocks are copied, an empty one too, one that
// begins in the middle of a byte, and a match after them reaches back into
// what they held.
func TestStoredBlocks(t *testing.T) {
	t.Parallel()

	// The second block goes past the end of the window.
	held := noise(80000, 4)

	for which, format := range formats() {
		stream := inflatetest.Stream{Format: format.format}

		stream.Stored(held[:40000], false)
		stream.Stored(held[40000:], false)
		stream.Stored(nil, false)
		stream.Fixed([]inflatetest.Token{{Literal: 'x'}}, false)
		stream.Stored([]byte("after"), false)
		stream.Fixed([]inflatetest.Token{{Length: format.longest, Back: format.farthest}}, true)

		all := slices.Concat(held, []byte("xafter"))
		for at := len(all); at < len(held)+6+format.longest; at++ {
			all = append(all, all[at-format.farthest])
		}

		if got := inflated(t, stream.Bytes(), format.format); !bytes.Equal(got, all) {
			t.Errorf("%s: %d bytes read, %d written", which, len(got), len(all))
		}
	}
}

// TestReadsAsAReaderShould: the stream is read the same in pieces of any
// length, from a source that gives one byte at a time.
func TestReadsAsAReaderShould(t *testing.T) {
	t.Parallel()

	data := samples()["laps"]

	for which, format := range formats() {
		stream := written(inflatetest.Tokens(data, format.longest, format.farthest), blocks, format.format)
		reader := inflate.NewReader(iotest.OneByteReader(bytes.NewReader(stream)), format.format)

		if err := iotest.TestReader(reader, data); err != nil {
			t.Errorf("%s: %v", which, err)
		}
	}
}

// TestResetReadsAnotherStream: a Reader made to read another stream reads
// it from its beginning, in the format it is given for it, whatever it had
// read of the one before, and of its window.
func TestResetReadsAnotherStream(t *testing.T) {
	t.Parallel()

	first := samples()["laps"]
	second := []byte("another stream")

	tokens := inflatetest.Tokens(first, inflatetest.Longest, inflatetest.Farthest)
	reader := inflate.NewReader(bytes.NewReader(written(tokens, dynamic, inflate.Deflate64)), inflate.Deflate64)

	if _, err := io.ReadFull(reader, make([]byte, 200000)); err != nil {
		t.Fatal(err)
	}

	reader.Reset(
		bytes.NewReader(written(inflatetest.Tokens(second, 0, 0), fixed, inflate.Deflate64)),
		inflate.Deflate64,
	)

	if got, err := io.ReadAll(reader); err != nil || !bytes.Equal(got, second) {
		t.Errorf("read %q, %v", got, err)
	}

	// A match that reaches back before the stream's beginning is not one
	// into the window of the stream before.
	early := written([]inflatetest.Token{{Literal: 'a'}, {Length: 3, Back: 2}}, fixed, inflate.Deflate64)
	reader.Reset(bytes.NewReader(early), inflate.Deflate64)

	if _, err := io.ReadAll(reader); !errors.Is(err, inflate.ErrCorrupt) {
		t.Errorf("a match before the beginning: %v", err)
	}

	// The last length code is the one of the format the stream is in.
	third := bytes.Repeat([]byte("z"), 1+inflatetest.DeflateLongest)
	tokens = inflatetest.Tokens(third, inflatetest.DeflateLongest, inflatetest.DeflateFarthest)

	reader.Reset(bytes.NewReader(written(tokens, fixed, inflate.Deflate)), inflate.Deflate)

	if got, err := io.ReadAll(reader); err != nil || !bytes.Equal(got, third) {
		t.Errorf("as Deflate: %d bytes read, %v", len(got), err)
	}
}

// TestReadsNoFurtherThanTheStream: from a source that gives bytes one at a
// time, nothing is read after the byte the stream ends in.
func TestReadsNoFurtherThanTheStream(t *testing.T) {
	t.Parallel()

	for which, format := range formats() {
		for _, how := range []string{fixed, dynamic} {
			stream := written(inflatetest.Tokens([]byte("a stream, then more"), 0, 0), how, format.format)
			source := bytes.NewReader(append(stream, "what follows"...))

			if _, err := io.ReadAll(inflate.NewReader(source, format.format)); err != nil {
				t.Fatal(err)
			}

			if rest, _ := io.ReadAll(source); string(rest) != "what follows" {
				t.Errorf("%s, %s: left in the source: %q", which, how, rest)
			}
		}
	}
}

// TestTheLastLengthCode: in Deflate64 the last length code is any length
// in sixteen bits, three more than they say: the least, and the most. In
// Deflate it is 258 bytes, and no bits follow it.
func TestTheLastLengthCode(t *testing.T) {
	t.Parallel()

	// In a fixed block: a byte, 'a' is 0x30+0x61 in eight bits; the last
	// length code, 285, is 0xc0+5 in eight; the distance code 0, one byte
	// back, is five bits; the end of the block is seven bits of zero.
	last := func(more ...uint64) []byte {
		var stream inflatetest.Stream

		stream.Begin(1, true)
		stream.Code(0x30+'a', 8)
		stream.Code(0xc0+5, 8)

		for _, bits := range more {
			stream.Bits(bits, 16)
		}

		stream.Code(0, 5)
		stream.Code(0, 7)

		return stream.Bytes()
	}

	for more, length := range map[uint64]int{0: 3, 0xffff: 65538} {
		got := inflated(t, last(more), inflate.Deflate64)
		if !bytes.Equal(got, bytes.Repeat([]byte("a"), 1+length)) {
			t.Errorf("Deflate64, sixteen bits of %#x: %d bytes read", more, len(got))
		}
	}

	if got := inflated(t, last(), inflate.Deflate); !bytes.Equal(got, bytes.Repeat([]byte("a"), 1+258)) {
		t.Errorf("Deflate: %d bytes read", len(got))
	}
}

// TestTheTwoDistanceCodesDeflateHasNot: a match written in one of the two
// last distance codes is one of Deflate64, and no data of Deflate.
func TestTheTwoDistanceCodesDeflateHasNot(t *testing.T) {
	t.Parallel()

	held := noise(60000, 7)

	for back, place := range map[int]int{32769: 30, 49153: 31, inflatetest.Farthest: 31} {
		stream := inflatetest.Stream{Format: inflate.Deflate64}

		stream.Stored(held, false)
		stream.Stored(held[:10000], false)
		stream.Fixed([]inflatetest.Token{{Length: 3, Back: back}}, true)

		all := slices.Concat(held, held[:10000])
		all = append(all, all[len(all)-back:][:3]...)

		if got := inflated(t, stream.Bytes(), inflate.Deflate64); !bytes.Equal(got, all) {
			t.Errorf("code %d as Deflate64: %d bytes read, %d written", place, len(got), len(all))
		}

		out, err := io.ReadAll(inflate.NewReader(bytes.NewReader(stream.Bytes()), inflate.Deflate))
		if !errors.Is(err, inflate.ErrCorrupt) || !bytes.Equal(out, all[:len(all)-3]) {
			t.Errorf("code %d as Deflate: %d bytes read, %v", place, len(out), err)
		}
	}
}

// broken are streams that are of neither format, by what is wrong with
// each.
func broken() map[string][]byte {
	bits := func(write func(stream *inflatetest.Stream)) []byte {
		var stream inflatetest.Stream

		write(&stream)

		return stream.Bytes()
	}

	// The lengths of a dynamic block's two alphabets, after counts for 257
	// codes, one distance code, and all nineteen lengths of the first
	// alphabet, written by write.
	lengths := func(write func(stream *inflatetest.Stream)) []byte {
		return bits(func(stream *inflatetest.Stream) {
			stream.Begin(2, true)
			stream.Bits(0, 5)
			stream.Bits(0, 5)
			stream.Bits(15, 4)
			write(stream)
		})
	}

	// The lengths of the first alphabet, for all nineteen of its symbols:
	// two bits for the code of each of the four named, which are then 0 to
	// 3 in the order of the symbols, and no code for the others.
	alphabet := func(stream *inflatetest.Stream, coded ...int) {
		for _, symbol := range []int{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15} {
			if slices.Contains(coded, symbol) {
				stream.Bits(2, 3)
			} else {
				stream.Bits(0, 3)
			}
		}
	}

	refused, two := inflatetest.Declared, map[int]int{0: 1, 1: 1}

	return map[string][]byte{
		"a block of no kind": bits(func(stream *inflatetest.Stream) { stream.Begin(3, true) }),
		"a stored block whose two lengths differ": bits(func(stream *inflatetest.Stream) {
			stream.Begin(0, true)
			stream.Bits(0, 5)
			stream.Bits(5, 16)
			stream.Bits(5, 16)
		}),
		"a length code past the last": bits(func(stream *inflatetest.Stream) {
			stream.Begin(1, true)
			stream.Code(0xc0+6, 8)
		}),
		"a match before the beginning": written(
			[]inflatetest.Token{{Literal: 'a'}, {Length: 3, Back: 2}}, fixed, inflate.Deflate,
		),
		"a match with nothing before": written([]inflatetest.Token{{Length: 3, Back: 1}}, dynamic, inflate.Deflate),
		"a first alphabet of half a code": lengths(func(stream *inflatetest.Stream) {
			alphabet(stream, 16)
		}),
		// But for the fourth code its first alphabet has not, a block that
		// ends at once.
		"a first alphabet of three codes in four": lengths(func(stream *inflatetest.Stream) {
			alphabet(stream, 0, 1, 18)
			stream.Code(2, 2)
			stream.Bits(127, 7)
			stream.Code(2, 2)
			stream.Bits(118-11, 7)
			stream.Code(1, 2)
			stream.Code(0, 2)
			stream.Code(0, 1)
		}),
		// Of the nineteen lengths the last but one alone, that of a length of
		// 1, is one bit: its code is a bit of 0, which two symbols get, and
		// the bit of 1 after them is none. Were it no length, those two would
		// be a whole code.
		"a bit that is no code of the first alphabet": lengths(func(stream *inflatetest.Stream) {
			stream.Bits(0, 51)
			stream.Bits(1, 3)
			stream.Bits(0, 3)
			stream.Bits(0, 2)
			stream.Bits(1, 1)
		}),
		"a first alphabet of too many codes": lengths(func(stream *inflatetest.Stream) {
			for range 19 {
				stream.Bits(1, 3)
			}
		}),
		// But for the eleven lengths of none where one is left, a block that
		// ends at once.
		"a run past the last length": lengths(func(stream *inflatetest.Stream) {
			alphabet(stream, 0, 1, 2, 18)
			stream.Code(3, 2)
			stream.Bits(127, 7)
			stream.Code(3, 2)
			stream.Bits(118-11, 7)
			stream.Code(1, 2)
			stream.Code(3, 2)
			stream.Bits(0, 7)
			stream.Code(0, 1)
		}),
		"lengths that give no code": lengths(func(stream *inflatetest.Stream) {
			alphabet(stream, 0, 16, 17, 18)
			stream.Code(3, 2)
			stream.Bits(127, 7)
			stream.Code(3, 2)
			stream.Bits(120-11, 7)
		}),
		"lengths that give half a code": lengths(func(stream *inflatetest.Stream) {
			alphabet(stream, 0, 1, 2, 18)
			stream.Code(2, 2)
			stream.Code(3, 2)
			stream.Bits(127, 7)
			stream.Code(3, 2)
			stream.Bits(119-11, 7)
		}),
		"the code after the last length code": refused(288, 2, beyond(), two).
			Symbols('a', 286).Back(0).Symbols(256).Bytes(),
		"the last code a block can declare": refused(288, 2, beyond(), two).
			Symbols('a', 287).Back(0).Symbols(256).Bytes(),
		"three distance codes of one bit": refused(258, 3, four(), map[int]int{0: 1, 1: 1, 2: 1}).
			Symbols('a', 'b', 'a', 256).Bytes(),
		"distance bits that are no code": refused(258, 2, four(), map[int]int{1: 2}).
			Symbols('a', 'b', 257).Bits(3, 2).Symbols(256).Bytes(),
	}
}

// four is a whole code for two letters, the end of a block, and a match of
// three bytes.
func four() map[int]int {
	return map[int]int{'a': 2, 'b': 2, 256: 2, 257: 2}
}

// beyond is a whole code for those and three more symbols, two of them the
// two a block can declare past the last length code.
func beyond() map[int]int {
	return map[int]int{0: 3, 'a': 2, 'b': 3, 256: 3, 257: 3, 286: 3, 287: 3}
}

// TestBlocksBeyondTheFormat: a block is read, in both formats, that
// declares more literal and length codes than the format has, when its
// data is in none of them, and one whose distance codes are less than a
// whole code, or one code, or none: the distance alphabet alone can be so.
// One of Deflate is read that declares the two distance codes Deflate has
// not, when no match is written in them.
func TestBlocksBeyondTheFormat(t *testing.T) {
	t.Parallel()

	plain := func(codes, places int, sizes, backs map[int]int) []byte {
		return inflatetest.Declared(codes, places, sizes, backs).Symbols('a', 'b', 'a', 256).Bytes()
	}

	match := func(places int, backs map[int]int, place int) []byte {
		return inflatetest.Declared(258, places, four(), backs).Symbols('a', 'b', 257).Back(place).Symbols(256).Bytes()
	}

	two := map[int]int{0: 1, 1: 1}

	for name, block := range map[string]struct {
		stream []byte
		reads  string
	}{
		"no distance code":                       {plain(257, 1, map[int]int{'a': 2, 'b': 2, 256: 1}, nil), "aba"},
		"none, and a length code no match uses":  {plain(258, 1, four(), nil), "aba"},
		"one distance code of one bit":           {match(3, map[int]int{1: 1}, 1), "ababa"},
		"one distance code of two bits":          {match(3, map[int]int{1: 2}, 1), "ababa"},
		"one distance code of fifteen bits":      {match(3, map[int]int{1: 15}, 1), "ababa"},
		"two distance codes of two bits":         {match(3, map[int]int{0: 2, 1: 2}, 0), "abbbb"},
		"of two and twelve bits, the longer one": {match(3, map[int]int{0: 2, 1: 12}, 1), "ababa"},
		"of two and twelve bits, the other":      {match(3, map[int]int{0: 2, 1: 12}, 0), "abbbb"},
		"one distance code that no match uses":   {plain(258, 2, four(), map[int]int{0: 2}), "aba"},
		"288 literal and length codes":           {plain(288, 2, beyond(), two), "aba"},
		"287 of them":                            {plain(287, 2, four(), two), "aba"},
		"288 of them, and 32 distance codes":     {plain(288, 32, beyond(), two), "aba"},
		"31 distance codes, the last unused":     {match(31, map[int]int{1: 1, 30: 1}, 1), "ababa"},
		"32 distance codes, the last unused":     {match(32, map[int]int{1: 1, 31: 1}, 1), "ababa"},
		"one code of one bit, the end of the block": {
			inflatetest.Declared(257, 1, map[int]int{256: 1}, nil).Symbols(256).Bytes(), "",
		},
	} {
		for which, format := range formats() {
			if got := string(inflated(t, block.stream, format.format)); got != block.reads {
				t.Errorf("%s, as %s: read as %q, not %q", name, which, got, block.reads)
			}
		}
	}
}

// TestARunOfTheLengthBeforeTheFirst: code lengths that begin with runs of
// the length before, where none is, begin with as many lengths of no code,
// in each block that begins so whatever the last length of the block
// before: the stream is read, as Info-ZIP reads it, in both formats.
func TestARunOfTheLengthBeforeTheFirst(t *testing.T) {
	t.Parallel()

	// No byte below a space, the 32 first literals.
	data := []byte(strings.Repeat("a run of the length before the first one; ", 30))

	for which, format := range formats() {
		tokens := inflatetest.Tokens(data, format.longest, format.farthest)
		//nolint:nilaway // no tokens at all are halved as any are
		half, rest := tokens[:len(tokens)/2], tokens[len(tokens)/2:]

		for _, lead := range []int{3, 4, 5, 6, 11, ' '} {
			one := inflatetest.Stream{Format: format.format, Lead: lead}
			one.Dynamic(tokens, true)

			two := inflatetest.Stream{Format: format.format, Lead: lead}
			two.Dynamic(half, false)
			two.Dynamic(rest, true)

			for blocks, stream := range map[string][]byte{"one block": one.Bytes(), "two blocks": two.Bytes()} {
				if got := inflated(t, stream, format.format); !bytes.Equal(got, data) {
					t.Errorf(
						"%s, %s, %d first lengths in runs: %d bytes read, not those written",
						which,
						blocks,
						lead,
						len(got),
					)
				}
			}
		}
	}
}

// TestRefusesWhatIsNoStream: a stream that is wrong in each of those ways
// is an error that says so, in both formats, and not a panic or an end.
func TestRefusesWhatIsNoStream(t *testing.T) {
	t.Parallel()

	for name, stream := range broken() {
		// What follows is never what was missing.
		stream = append(stream, make([]byte, 64)...)

		for which, format := range formats() {
			out, err := io.ReadAll(inflate.NewReader(bytes.NewReader(stream), format.format))
			if !errors.Is(err, inflate.ErrCorrupt) {
				t.Errorf("%s, as %s: %d bytes read, %v", name, which, len(out), err)
			}
		}
	}
}

// TestIncompleteLiteralAndLengthCodes: a block whose literal and length
// codes are none at all, or less than a whole code, is ErrIncomplete, in
// both formats, whatever its distance codes are, and when its lengths come
// in a first alphabet of one code. Too many of them is not, nor one code
// of one bit, which is read, nor what is wrong with other codes, nor a
// length in the bit that is no code of such a first alphabet.
func TestIncompleteLiteralAndLengthCodes(t *testing.T) {
	t.Parallel()

	two := map[int]int{0: 1, 1: 1}
	three := map[int]int{'a': 2, 'b': 2, 256: 2}
	many := map[int]int{0: 1, 1: 1, 2: 1}

	// The 258 lengths of a block, in a first alphabet whose one code, a
	// bit of 0, is that symbol: each written as that bit, or as the other.
	alone := func(symbol int, bit uint64) []byte {
		stream := inflatetest.Alone(symbol)

		for range 258 {
			stream.Bits(bit, 1)
		}

		return stream.Bytes()
	}

	// The same as two runs of no length, of 138 and of 120.
	runs := inflatetest.Alone(18)
	runs.Bits(0, 1)
	runs.Bits(127, 7)
	runs.Bits(0, 1)
	runs.Bits(109, 7)

	for name, block := range map[string]struct {
		stream     []byte
		incomplete bool
	}{
		"no code at all":                    {inflatetest.Declared(257, 2, nil, two).Bytes(), true},
		"three codes of two bits":           {inflatetest.Declared(257, 2, three, two).Bytes(), true},
		"one code of two bits":              {inflatetest.Declared(257, 2, map[int]int{256: 2}, two).Bytes(), true},
		"of fifteen bits":                   {inflatetest.Declared(257, 2, map[int]int{256: 15}, two).Bytes(), true},
		"and too many distance codes":       {inflatetest.Declared(257, 3, three, many).Bytes(), true},
		"by one first code, no length":      {alone(0, 0), true},
		"by one first code, two runs":       {runs.Bytes(), true},
		"by one first code, nine bits each": {alone(9, 0), true},
		"by one first code, one bit each":   {alone(1, 0), false},
		"by the bit that is no first code":  {alone(0, 1), false},
		"too many codes":                    {inflatetest.Declared(257, 2, map[int]int{'a': 1, 'b': 1, 256: 1}, two).Bytes(), false},
		"too many, a long one in a short":   {inflatetest.Declared(257, 2, map[int]int{0: 1, 1: 1, 256: 10}, two).Bytes(), false},
		"a whole code, too many distances":  {inflatetest.Declared(258, 3, four(), many).Bytes(), false},
		"one code of one bit, then no code": {inflatetest.Declared(257, 2, map[int]int{'a': 1}, two).Symbols('a').Bits(1, 1).Bytes(), false},
	} {
		// What follows is never what was missing.
		stream := slices.Concat(block.stream, make([]byte, 64))

		for which, format := range formats() {
			_, err := io.ReadAll(inflate.NewReader(bytes.NewReader(stream), format.format))
			if !errors.Is(err, inflate.ErrCorrupt) || errors.Is(err, inflate.ErrIncomplete) != block.incomplete {
				t.Errorf("%s, as %s: %v", name, which, err)
			}
		}
	}
}

// TestTooManyCodesWhereTheStreamEnds: codes that are too many, a block's
// first ones or its literal and length ones, are no stream whatever follows
// them, and when nothing does: not a stream that ends too soon.
func TestTooManyCodesWhereTheStreamEnds(t *testing.T) {
	t.Parallel()

	// A block's three first bits, its counts for 257 codes, one distance
	// code and five lengths of the first alphabet, and those five of one
	// bit: four bytes, to the bit.
	var first inflatetest.Stream

	first.Begin(2, true)
	first.Bits(0, 5)
	first.Bits(0, 5)
	first.Bits(1, 4)

	for range 5 {
		first.Bits(1, 3)
	}

	streams := map[string][]byte{"the first codes": first.Bytes()}

	// Blocks that end with the lengths of codes of one bit, three and more,
	// of which those that end with a byte too are kept: how many codes one
	// has, next to one another and apart, moves where its lengths end.
	for together := range 12 {
		for apart := 2; apart <= 12; apart++ {
			sizes := map[int]int{256: 1}
			for symbol := range together {
				sizes[symbol] = 1
			}

			for symbol := range apart {
				sizes[100+3*symbol] = 1
			}

			block := inflatetest.Declared(257, 1, sizes, nil)

			if whole := block.Bytes(); len(block.Bits(0, 1).Bytes()) > len(whole) {
				streams[fmt.Sprintf("%d literal and length codes, %d together", together+apart+1, together)] = whole
			}
		}
	}

	if len(streams) == 1 {
		t.Fatal("no block ends with a byte")
	}

	for name, stream := range streams {
		for which, format := range formats() {
			_, err := io.ReadAll(inflate.NewReader(bytes.NewReader(stream), format.format))
			if !errors.Is(err, inflate.ErrCorrupt) || errors.Is(err, inflate.ErrIncomplete) {
				t.Errorf("%s, as %s: %v", name, which, err)
			}
		}
	}
}

// TestAStreamCutShort: a stream that ends before its last block does, at
// any byte, is an unexpected end, after the bytes that were whole. Its
// matches are of twenty bytes, seven hundred back, so that each has bits
// after the code of its length and after that of its distance, and the
// stream is cut in those too.
func TestAStreamCutShort(t *testing.T) {
	t.Parallel()

	data := bytes.Repeat(noise(700, 9), 3)
	tokens := inflatetest.Tokens(data, 20, inflatetest.Farthest)

	var stored inflatetest.Stream

	stored.Stored(data, true)

	streams := map[string][]byte{
		fixed:    written(tokens, fixed, inflate.Deflate64),
		dynamic:  written(tokens, dynamic, inflate.Deflate64),
		"stored": stored.Bytes(),
	}

	for how, stream := range streams {
		for length := range stream {
			out, err := io.ReadAll(inflate.NewReader(bytes.NewReader(stream[:length]), inflate.Deflate64))
			if !errors.Is(err, io.ErrUnexpectedEOF) || !bytes.HasPrefix(data, out) {
				t.Fatalf("%s, %d bytes of %d: %d bytes read, %v", how, length, len(stream), len(out), err)
			}
		}
	}
}

// TestACutStreamGivesEveryWholeByte: of bytes that are each a code of the
// format's own, a stream cut at any byte gives those whose code it holds
// all of, and then its error.
func TestACutStreamGivesEveryWholeByte(t *testing.T) {
	t.Parallel()

	data := noise(300, 6)
	stream := written(inflatetest.Tokens(data, 0, 0), fixed, inflate.Deflate)

	for length := range stream {
		// After the three bits a block begins with, a byte below 144 is a
		// code of eight bits, and any other one of nine.
		whole, bits := 0, 3

		for _, value := range data {
			if bits += 8 + int(value/144); bits > 8*length {
				break
			}

			whole++
		}

		out, err := io.ReadAll(inflate.NewReader(bytes.NewReader(stream[:length]), inflate.Deflate))
		if !errors.Is(err, io.ErrUnexpectedEOF) || !bytes.Equal(out, data[:whole]) {
			t.Fatalf("%d bytes of %d: %d bytes read, not %d, %v", length, len(stream), len(out), whole, err)
		}
	}
}

// errBroken is the error of a source that fails.
var errBroken = errors.New("the source failed")

// TestASourceThatFails: the error of the source is the Reader's, as it
// is, in a block of each kind.
func TestASourceThatFails(t *testing.T) {
	t.Parallel()

	data := noise(5000, 5)

	var stored inflatetest.Stream

	stored.Stored(data, true)

	for how, stream := range map[string][]byte{
		dynamic:  written(inflatetest.Tokens(data, 0, 0), dynamic, inflate.Deflate),
		"stored": stored.Bytes(),
	} {
		source := io.MultiReader(bytes.NewReader(stream[:len(stream)/2]), iotest.ErrReader(errBroken))

		if _, err := io.ReadAll(inflate.NewReader(source, inflate.Deflate)); !errors.Is(err, errBroken) {
			t.Errorf("%s: %v", how, err)
		}
	}
}

// FuzzInflate: whatever the bytes and the format, they are read to an end
// or an error; nothing panics, and nothing goes on without reading. What
// compress/flate reads to its end is read as Deflate to the same bytes.
func FuzzInflate(f *testing.F) {
	for _, stream := range broken() {
		f.Add(stream, false)
	}

	f.Add(
		written(inflatetest.Tokens([]byte(strings.Repeat("seed ", 50)), 300, 70000), dynamic, inflate.Deflate64),
		true,
	)
	f.Add(written(inflatetest.Tokens(make([]byte, 70000), inflatetest.Longest, 1), fixed, inflate.Deflate64), true)
	f.Add(
		written(inflatetest.Tokens(make([]byte, 70000), inflatetest.DeflateLongest, 1), fixed, inflate.Deflate),
		false,
	)

	f.Add(deflated(f, []byte(strings.Repeat("what compress/flate writes ", 20)), flate.BestCompression), false)

	f.Fuzz(func(t *testing.T, stream []byte, wide bool) {
		// A few bytes can be a great many: no more than this is read.
		const most = 1 << 24

		format := inflate.Deflate
		if wide {
			format = inflate.Deflate64
		}

		got, err := io.ReadAll(io.LimitReader(inflate.NewReader(bytes.NewReader(stream), format), most))

		if wide {
			return
		}

		theirs, failed := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(stream)), most))
		if failed == nil && (err != nil || !bytes.Equal(got, theirs)) {
			t.Fatalf("compress/flate reads %d bytes: %d bytes read, %v", len(theirs), len(got), err)
		}
	})
}

// FuzzInflatesWhatWasWritten: whatever the data and the format, and
// however long and far its matches may be within it, it is read back as it
// was; and as compress/flate reads it, when it is Deflate.
func FuzzInflatesWhatWasWritten(f *testing.F) {
	f.Add([]byte("abcabcabcabc"), uint16(300), uint16(4), false, true)
	f.Add(make([]byte, 1000), uint16(255), uint16(1), true, false)
	f.Add([]byte{}, uint16(0), uint16(0), true, true)

	f.Fuzz(func(t *testing.T, data []byte, longest, farthest uint16, codes, wide bool) {
		how := fixed
		if codes {
			how = dynamic
		}

		format := formats()["Deflate"]
		if wide {
			format = formats()["Deflate64"]
		}

		// Matches of three bytes at least, as far back as the window goes.
		tokens := inflatetest.Tokens(data, min(int(longest)+3, format.longest), min(int(farthest)+1, format.farthest))
		stream := written(tokens, how, format.format)

		if got := inflated(t, stream, format.format); !bytes.Equal(got, data) {
			t.Fatalf("%d bytes read, %d written", len(got), len(data))
		}

		if wide {
			return
		}

		theirs, err := io.ReadAll(flate.NewReader(bytes.NewReader(stream)))
		if err != nil || !bytes.Equal(theirs, data) {
			t.Fatalf("compress/flate: %d bytes read, %v", len(theirs), err)
		}
	})
}

// BenchmarkInflate reads a megabyte of text that compress/flate wrote, by
// this package and by compress/flate.
func BenchmarkInflate(b *testing.B) {
	var text bytes.Buffer

	for line := 0; text.Len() < 1<<20; line++ {
		text.WriteString(strings.Repeat("word ", line%7+1))
		text.Write(noise(line%13, uint64(line)))
		text.WriteByte('\n')
	}

	stream := deflated(b, text.Bytes(), flate.DefaultCompression)

	b.Run("inflate", func(b *testing.B) {
		reader := inflate.NewReader(bytes.NewReader(stream), inflate.Deflate)

		b.SetBytes(int64(text.Len()))

		for b.Loop() {
			reader.Reset(bytes.NewReader(stream), inflate.Deflate)

			if _, err := io.Copy(io.Discard, reader); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("flate", func(b *testing.B) {
		reader := flate.NewReader(bytes.NewReader(stream))

		b.SetBytes(int64(text.Len()))

		for b.Loop() {
			if err := reader.(flate.Resetter).Reset(bytes.NewReader(stream), nil); err != nil {
				b.Fatal(err)
			}

			if _, err := io.Copy(io.Discard, reader); err != nil {
				b.Fatal(err)
			}
		}
	})
}
