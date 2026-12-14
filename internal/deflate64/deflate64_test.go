package deflate64_test

import (
	"bytes"
	"compress/flate"
	"errors"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/forkcloser/go-compress/internal/deflate64"
	"github.com/forkcloser/go-compress/internal/deflate64/deflate64test"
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

// samples are data that each ask something else of the format: nothing,
// one byte, text, bytes that do not repeat, one byte repeated further than
// a match of Deflate goes, a repeat as far back as the window reaches and
// one byte less, and repeats that go around the window several times.
func samples() map[string][]byte {
	far := noise(deflate64test.Farthest, 2)
	lap := noise(50000, 3)

	return map[string][]byte{
		"nothing":  nil,
		"one byte": []byte("a"),
		"text":     []byte(strings.Repeat("the quick brown fox jumps over the lazy dog, and again. ", 300)),
		"noise":    noise(100000, 1),
		"zeros":    make([]byte, 300000),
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

// written is a stream of tokens, in one of those ways.
func written(tokens []deflate64test.Token, how string) []byte {
	var stream deflate64test.Stream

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

// inflated is a stream read to its end.
func inflated(t *testing.T, stream []byte) []byte {
	t.Helper()

	out, err := io.ReadAll(deflate64.NewReader(bytes.NewReader(stream)))
	if err != nil {
		t.Fatalf("after %d bytes: %v", len(out), err)
	}

	return out
}

// TestInflatesWhatWasWritten: data written as bytes and matches, as long
// and as far back as Deflate64 has them, in each kind of block, is read
// back as it was.
func TestInflatesWhatWasWritten(t *testing.T) {
	t.Parallel()

	for name, data := range samples() {
		tokens := deflate64test.Tokens(data, deflate64test.Longest, deflate64test.Farthest)

		for _, how := range []string{fixed, dynamic, blocks} {
			if got := inflated(t, written(tokens, how)); !bytes.Equal(got, data) {
				t.Errorf("%s, %s: %d bytes read, %d written", name, how, len(got), len(data))
			}
		}
	}
}

// TestMatchesBeyondDeflate: the samples do hold what Deflate has not, a
// match longer than 258 bytes and one further back than 32768, so that
// reading them back is reading those.
func TestMatchesBeyondDeflate(t *testing.T) {
	t.Parallel()

	longest, farthest := 0, 0

	for _, data := range samples() {
		for _, token := range deflate64test.Tokens(data, deflate64test.Longest, deflate64test.Farthest) {
			longest, farthest = max(longest, token.Length), max(farthest, token.Back)
		}
	}

	if longest != deflate64test.Longest || farthest != deflate64test.Farthest {
		t.Errorf("longest match %d, farthest %d", longest, farthest)
	}
}

// TestReadsDeflateAsFlateDoes: a stream that stays within what Deflate
// has is the same stream in both formats, and compress/flate reads the
// same bytes from it.
func TestReadsDeflateAsFlateDoes(t *testing.T) {
	t.Parallel()

	for name, data := range samples() {
		tokens := deflate64test.Tokens(data, deflate64test.DeflateLongest, deflate64test.DeflateFarthest)

		for _, how := range []string{fixed, dynamic, blocks} {
			stream := written(tokens, how)

			theirs, err := io.ReadAll(flate.NewReader(bytes.NewReader(stream)))
			if err != nil {
				t.Fatalf("%s, %s: compress/flate: %v", name, how, err)
			}

			if got := inflated(t, stream); !bytes.Equal(got, data) || !bytes.Equal(theirs, data) {
				t.Errorf("%s, %s: %d bytes read, %d by compress/flate, %d written",
					name, how, len(got), len(theirs), len(data))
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

	var stream deflate64test.Stream

	stream.Stored(held[:40000], false)
	stream.Stored(held[40000:], false)
	stream.Stored(nil, false)
	stream.Fixed([]deflate64test.Token{{Literal: 'x'}}, false)
	stream.Stored([]byte("after"), false)
	stream.Fixed([]deflate64test.Token{{Length: deflate64test.Longest, Back: deflate64test.Farthest}}, true)

	all := slices.Concat(held, []byte("xafter"))
	for at := len(all); at < len(held)+6+deflate64test.Longest; at++ {
		all = append(all, all[at-deflate64test.Farthest])
	}

	if got := inflated(t, stream.Bytes()); !bytes.Equal(got, all) {
		t.Errorf("%d bytes read, %d written", len(got), len(all))
	}
}

// TestReadsAsAReaderShould: the stream is read the same in pieces of any
// length, from a source that gives one byte at a time.
func TestReadsAsAReaderShould(t *testing.T) {
	t.Parallel()

	data := samples()["laps"]
	stream := written(deflate64test.Tokens(data, deflate64test.Longest, deflate64test.Farthest), blocks)

	if err := iotest.TestReader(deflate64.NewReader(iotest.OneByteReader(bytes.NewReader(stream))), data); err != nil {
		t.Error(err)
	}
}

// TestResetReadsAnotherStream: a Reader made to read another stream reads
// it from its beginning, whatever it had read of the one before, and of
// its window.
func TestResetReadsAnotherStream(t *testing.T) {
	t.Parallel()

	first := samples()["laps"]
	second := []byte("another stream")

	tokens := deflate64test.Tokens(first, deflate64test.Longest, deflate64test.Farthest)
	reader := deflate64.NewReader(bytes.NewReader(written(tokens, dynamic)))

	if _, err := io.ReadFull(reader, make([]byte, 200000)); err != nil {
		t.Fatal(err)
	}

	reader.Reset(bytes.NewReader(written(deflate64test.Tokens(second, 0, 0), fixed)))

	if got, err := io.ReadAll(reader); err != nil || !bytes.Equal(got, second) {
		t.Errorf("read %q, %v", got, err)
	}

	// A match that reaches back before the stream's beginning is not one
	// into the window of the stream before.
	reader.Reset(bytes.NewReader(written([]deflate64test.Token{{Literal: 'a'}, {Length: 3, Back: 2}}, fixed)))

	if _, err := io.ReadAll(reader); !errors.Is(err, deflate64.ErrCorrupt) {
		t.Errorf("a match before the beginning: %v", err)
	}
}

// TestReadsNoFurtherThanTheStream: from a source that gives bytes one at a
// time, nothing is read after the byte the stream ends in.
func TestReadsNoFurtherThanTheStream(t *testing.T) {
	t.Parallel()

	for _, how := range []string{fixed, dynamic} {
		stream := written(deflate64test.Tokens([]byte("a stream, then more"), 0, 0), how)
		source := bytes.NewReader(append(stream, "what follows"...))

		if _, err := io.ReadAll(deflate64.NewReader(source)); err != nil {
			t.Fatal(err)
		}

		if rest, _ := io.ReadAll(source); string(rest) != "what follows" {
			t.Errorf("%s: left in the source: %q", how, rest)
		}
	}
}

// TestTheWideLengthCode: the last length code is any length in sixteen
// bits, three more than they say: the least, and the most.
func TestTheWideLengthCode(t *testing.T) {
	t.Parallel()

	// In a fixed block: a byte, 'a' is 0x30+0x61 in eight bits; the last
	// length code, 285, is 0xc0+5 in eight; the distance code 0, one byte
	// back, is five bits; the end of the block is seven bits of zero.
	for more, length := range map[uint64]int{0: 3, 0xffff: 65538} {
		var stream deflate64test.Stream

		stream.Begin(1, true)
		stream.Code(0x30+'a', 8)
		stream.Code(0xc0+5, 8)
		stream.Bits(more, 16)
		stream.Code(0, 5)
		stream.Code(0, 7)

		if got := inflated(t, stream.Bytes()); !bytes.Equal(got, bytes.Repeat([]byte("a"), 1+length)) {
			t.Errorf("sixteen bits of %#x: %d bytes read", more, len(got))
		}
	}
}

// broken are streams that are not Deflate64, by what is wrong with each.
func broken() map[string][]byte {
	bits := func(write func(stream *deflate64test.Stream)) []byte {
		var stream deflate64test.Stream

		write(&stream)

		return stream.Bytes()
	}

	// The lengths of a dynamic block's two alphabets, after counts for 257
	// codes, one distance code, and all nineteen lengths of the first
	// alphabet, written by write.
	lengths := func(write func(stream *deflate64test.Stream)) []byte {
		return bits(func(stream *deflate64test.Stream) {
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
	alphabet := func(stream *deflate64test.Stream, coded ...int) {
		for _, symbol := range []int{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15} {
			if slices.Contains(coded, symbol) {
				stream.Bits(2, 3)
			} else {
				stream.Bits(0, 3)
			}
		}
	}

	refused, two := deflate64test.Declared, map[int]int{0: 1, 1: 1}

	return map[string][]byte{
		"a block of no kind": bits(func(stream *deflate64test.Stream) { stream.Begin(3, true) }),
		"a stored block whose two lengths differ": bits(func(stream *deflate64test.Stream) {
			stream.Begin(0, true)
			stream.Bits(0, 5)
			stream.Bits(5, 16)
			stream.Bits(5, 16)
		}),
		"a length code past the last": bits(func(stream *deflate64test.Stream) {
			stream.Begin(1, true)
			stream.Code(0xc0+6, 8)
		}),
		"a match before the beginning": written([]deflate64test.Token{{Literal: 'a'}, {Length: 3, Back: 2}}, fixed),
		"a match with nothing before":  written([]deflate64test.Token{{Length: 3, Back: 1}}, dynamic),
		"a first alphabet of half a code": lengths(func(stream *deflate64test.Stream) {
			alphabet(stream, 16)
		}),
		// But for the fourth code its first alphabet has not, a block that
		// ends at once.
		"a first alphabet of three codes in four": lengths(func(stream *deflate64test.Stream) {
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
		"a bit that is no code of the first alphabet": lengths(func(stream *deflate64test.Stream) {
			stream.Bits(0, 51)
			stream.Bits(1, 3)
			stream.Bits(0, 3)
			stream.Bits(0, 2)
			stream.Bits(1, 1)
		}),
		"a first alphabet of too many codes": lengths(func(stream *deflate64test.Stream) {
			for range 19 {
				stream.Bits(1, 3)
			}
		}),
		"the length before, with none before": lengths(func(stream *deflate64test.Stream) {
			alphabet(stream, 0, 16, 17, 18)
			stream.Code(1, 2)
			stream.Bits(0, 2)
		}),
		// But for the eleven lengths of none where one is left, a block that
		// ends at once.
		"a run past the last length": lengths(func(stream *deflate64test.Stream) {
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
		"lengths that give no code": lengths(func(stream *deflate64test.Stream) {
			alphabet(stream, 0, 16, 17, 18)
			stream.Code(3, 2)
			stream.Bits(127, 7)
			stream.Code(3, 2)
			stream.Bits(120-11, 7)
		}),
		"lengths that give half a code": lengths(func(stream *deflate64test.Stream) {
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

// TestBlocksBeyondTheFormat: a block is read that declares more literal
// and length codes than the format has, when its data is in none of them,
// and one whose distance codes are less than a whole code, or one code, or
// none: the distance alphabet alone can be so.
func TestBlocksBeyondTheFormat(t *testing.T) {
	t.Parallel()

	plain := func(codes, places int, sizes, backs map[int]int) []byte {
		return deflate64test.Declared(codes, places, sizes, backs).Symbols('a', 'b', 'a', 256).Bytes()
	}

	match := func(backs map[int]int, place int) []byte {
		return deflate64test.Declared(258, 3, four(), backs).Symbols('a', 'b', 257).Back(place).Symbols(256).Bytes()
	}

	two := map[int]int{0: 1, 1: 1}

	for name, block := range map[string]struct {
		stream []byte
		reads  string
	}{
		"no distance code":                       {plain(257, 1, map[int]int{'a': 2, 'b': 2, 256: 1}, nil), "aba"},
		"none, and a length code no match uses":  {plain(258, 1, four(), nil), "aba"},
		"one distance code of one bit":           {match(map[int]int{1: 1}, 1), "ababa"},
		"one distance code of two bits":          {match(map[int]int{1: 2}, 1), "ababa"},
		"one distance code of fifteen bits":      {match(map[int]int{1: 15}, 1), "ababa"},
		"two distance codes of two bits":         {match(map[int]int{0: 2, 1: 2}, 0), "abbbb"},
		"of two and twelve bits, the longer one": {match(map[int]int{0: 2, 1: 12}, 1), "ababa"},
		"of two and twelve bits, the other":      {match(map[int]int{0: 2, 1: 12}, 0), "abbbb"},
		"one distance code that no match uses":   {plain(258, 2, four(), map[int]int{0: 2}), "aba"},
		"288 literal and length codes":           {plain(288, 2, beyond(), two), "aba"},
		"287 of them":                            {plain(287, 2, four(), two), "aba"},
		"288 of them, and 32 distance codes":     {plain(288, 32, beyond(), two), "aba"},
		"one code of one bit, the end of the block": {
			deflate64test.Declared(257, 1, map[int]int{256: 1}, nil).Symbols(256).Bytes(), "",
		},
	} {
		if got := string(inflated(t, block.stream)); got != block.reads {
			t.Errorf("%s: read as %q, not %q", name, got, block.reads)
		}
	}
}

// TestRefusesWhatIsNoStream: a stream that is wrong in each of those ways
// is an error that says so, and not a panic or an end.
func TestRefusesWhatIsNoStream(t *testing.T) {
	t.Parallel()

	for name, stream := range broken() {
		// What follows is never what was missing.
		stream = append(stream, make([]byte, 64)...)

		if out, err := io.ReadAll(deflate64.NewReader(bytes.NewReader(stream))); !errors.Is(err, deflate64.ErrCorrupt) {
			t.Errorf("%s: %d bytes read, %v", name, len(out), err)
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
	tokens := deflate64test.Tokens(data, 20, deflate64test.Farthest)

	var stored deflate64test.Stream

	stored.Stored(data, true)

	streams := map[string][]byte{
		fixed:    written(tokens, fixed),
		dynamic:  written(tokens, dynamic),
		"stored": stored.Bytes(),
	}

	for how, stream := range streams {
		for length := range stream {
			out, err := io.ReadAll(deflate64.NewReader(bytes.NewReader(stream[:length])))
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
	stream := written(deflate64test.Tokens(data, 0, 0), fixed)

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

		out, err := io.ReadAll(deflate64.NewReader(bytes.NewReader(stream[:length])))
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

	var stored deflate64test.Stream

	stored.Stored(data, true)

	for how, stream := range map[string][]byte{
		dynamic:  written(deflate64test.Tokens(data, 0, 0), dynamic),
		"stored": stored.Bytes(),
	} {
		source := io.MultiReader(bytes.NewReader(stream[:len(stream)/2]), iotest.ErrReader(errBroken))

		if _, err := io.ReadAll(deflate64.NewReader(source)); !errors.Is(err, errBroken) {
			t.Errorf("%s: %v", how, err)
		}
	}
}

// FuzzInflate: whatever the bytes, they are read to an end or an error;
// nothing panics, and nothing goes on without reading.
func FuzzInflate(f *testing.F) {
	for _, stream := range broken() {
		f.Add(stream)
	}

	f.Add(written(deflate64test.Tokens([]byte(strings.Repeat("seed ", 50)), 300, 70000), dynamic))
	f.Add(written(deflate64test.Tokens(make([]byte, 70000), deflate64test.Longest, 1), fixed))

	f.Fuzz(func(_ *testing.T, stream []byte) {
		// A few bytes can be a great many: no more than this is read.
		const most = 1 << 24

		_, _ = io.Copy(io.Discard, io.LimitReader(deflate64.NewReader(bytes.NewReader(stream)), most))
	})
}

// FuzzInflatesWhatWasWritten: whatever the data, and however long and far
// its matches may be, it is read back as it was; and as compress/flate
// reads it, when the matches stay within Deflate's.
func FuzzInflatesWhatWasWritten(f *testing.F) {
	f.Add([]byte("abcabcabcabc"), uint16(300), uint16(4), false)
	f.Add(make([]byte, 1000), uint16(257), uint16(1), true)
	f.Add([]byte{}, uint16(0), uint16(0), true)

	f.Fuzz(func(t *testing.T, data []byte, longest, farthest uint16, codes bool) {
		how := fixed
		if codes {
			how = dynamic
		}

		// Matches of three bytes at least, as far back as the window goes.
		tokens := deflate64test.Tokens(data, int(longest)+3, int(farthest)+1)
		stream := written(tokens, how)

		if got := inflated(t, stream); !bytes.Equal(got, data) {
			t.Fatalf("%d bytes read, %d written", len(got), len(data))
		}

		if int(longest)+3 > deflate64test.DeflateLongest || int(farthest)+1 > deflate64test.DeflateFarthest {
			return
		}

		theirs, err := io.ReadAll(flate.NewReader(bytes.NewReader(stream)))
		if err != nil || !bytes.Equal(theirs, data) {
			t.Fatalf("compress/flate: %d bytes read, %v", len(theirs), err)
		}
	})
}

// BenchmarkInflate reads a megabyte of text, written within what Deflate
// has, by this package and by compress/flate.
func BenchmarkInflate(b *testing.B) {
	var text bytes.Buffer

	for line := 0; text.Len() < 1<<20; line++ {
		text.WriteString(strings.Repeat("word ", line%7+1))
		text.Write(noise(line%13, uint64(line)))
		text.WriteByte('\n')
	}

	tokens := deflate64test.Tokens(text.Bytes(), deflate64test.DeflateLongest, deflate64test.DeflateFarthest)
	stream := written(tokens, blocks)

	b.Run("deflate64", func(b *testing.B) {
		reader := deflate64.NewReader(bytes.NewReader(stream))

		b.SetBytes(int64(text.Len()))

		for b.Loop() {
			reader.Reset(bytes.NewReader(stream))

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
