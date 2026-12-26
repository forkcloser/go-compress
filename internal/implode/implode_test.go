package implode_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/forkcloser/go-compress/internal/implode"
	"github.com/forkcloser/go-compress/internal/implode/implodetest"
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

// words is that many words of a few, each with a letter of its own after
// it: text whose matches are of many lengths, at many distances.
func words(count int) []byte {
	source := rand.New(rand.NewPCG(3, 4))

	var out bytes.Buffer

	for range count {
		out.WriteString([]string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta"}[source.IntN(6)])
		out.WriteByte(byte('a' + source.IntN(26)))
		out.WriteByte(' ')
	}

	return out.Bytes()
}

// samples are data of each kind: none, one byte, text, one byte many
// times, which is matches of the longest there are, bytes with no match,
// words, and bytes that come again as far back as a match is at most,
// 4096 bytes and 8192.
func samples() map[string][]byte {
	return map[string][]byte{
		"nothing":  nil,
		"one byte": []byte("x"),
		"text":     []byte(strings.Repeat("the quick brown fox jumps over the lazy dog. ", 50)),
		"a run":    bytes.Repeat([]byte("a"), 100000),
		"noise":    noise(30000, 1),
		"words":    words(40000),
		"far":      bytes.Repeat(noise(4096, 2), 3),
		"farther":  bytes.Repeat(noise(8192, 3), 3),
	}
}

// every is the flags of each kind of member.
func every() []uint16 {
	return []uint16{0, implode.Wide, implode.Coded, implode.Wide | implode.Coded}
}

// exploded is the data of a member with those flags and of that length,
// read to its end, and the bytes of it that were needed.
func exploded(data []byte, flags uint16, size int) (got []byte, used uint64, err error) {
	reader := implode.NewReader(bytes.NewReader(data), flags, uint64(size))
	got, err = io.ReadAll(reader)

	return got, reader.Used(), err
}

// TestExplodesWhatWasImploded: data imploded is read back as it was, from
// all the bytes it was imploded to, for each kind of member: in codes made
// for the data, in codes that are all of one length, and in codes of every
// length up to the 16 bits one has at most.
func TestExplodesWhatWasImploded(t *testing.T) {
	t.Parallel()

	for name, sample := range samples() {
		for _, flags := range every() {
			tokens := implodetest.Tokens(sample, flags)

			for codes, imploded := range map[string][]byte{
				"made for it": implodetest.Implode(sample, flags),
				"even": implodetest.Written(tokens, flags, implodetest.Even(implodetest.Literals),
					implodetest.Even(implodetest.Symbols), implodetest.Even(implodetest.Symbols)),
				"steep": implodetest.Written(tokens, flags, implodetest.Steep(implodetest.Literals),
					implodetest.Steep(implodetest.Symbols), implodetest.Steep(implodetest.Symbols)),
			} {
				got, used, err := exploded(imploded, flags, len(sample))
				if err != nil || !bytes.Equal(got, sample) || used != uint64(len(imploded)) {
					t.Errorf("%s, flags %d, codes %s: %d bytes read of %d, from %d bytes of %d, %v",
						name, flags, codes, len(got), len(sample), used, len(imploded), err)
				}
			}
		}
	}
}

// TestAMatchOfEveryLength: a match is read at each length there is, from
// the shortest, which is two bytes or three, to the longest, which a byte
// after the last code of a length adds to.
func TestAMatchOfEveryLength(t *testing.T) {
	t.Parallel()

	const lengths = 64 + 255

	even := func(flags uint16) *implodetest.Data {
		return implodetest.Begun(flags, implodetest.Even(implodetest.Literals),
			implodetest.Even(implodetest.Symbols), implodetest.Even(implodetest.Symbols))
	}

	for _, flags := range every() {
		least := 2 + int(flags&implode.Coded)/implode.Coded

		for length := least; length < least+lengths; length++ {
			imploded := even(flags).Byte('x').Match(length, 1).Byte('y').Bytes()
			sample := strings.Repeat("x", length+1) + "y"

			got, used, err := exploded(imploded, flags, len(sample))
			if err != nil || string(got) != sample || used != uint64(len(imploded)) {
				t.Fatalf("flags %d, a match of %d: %d bytes read, from %d bytes of %d, %v",
					flags, length, len(got), used, len(imploded), err)
			}
		}
	}
}

// TestImplodingImplodes: what the reader is tested on is matches, of every
// length and as far back as the flags let them be, and codes of several
// lengths: text is imploded to less than half of itself, a run to the
// longest matches there are, and bytes that come again 8192 bytes back are
// matches only where matches reach that far.
func TestImplodingImplodes(t *testing.T) {
	t.Parallel()

	const longest = 320

	for _, flags := range every() {
		sample := samples()["words"]
		if imploded := implodetest.Implode(sample, flags); len(imploded) > len(sample)/2 {
			t.Errorf("flags %d: %d bytes imploded to %d", flags, len(sample), len(imploded))
		}

		run := implodetest.Tokens(samples()["a run"], flags)
		if most := slices.MaxFunc(
			run,
			func(one, other implodetest.Token) int { return one.Length - other.Length },
		); most.
			Length != longest+int(
			flags&implode.Coded,
		)/implode.Coded {
			t.Errorf("flags %d: the longest match of a run is %d bytes", flags, most.Length)
		}

		far := implodetest.Tokens(samples()["farther"], flags)
		if matched := slices.ContainsFunc(
			far,
			func(token implodetest.Token) bool { return token.Back == 8192 },
		); matched !=
			(flags&implode.Wide != 0) {
			t.Errorf("flags %d: a match 8192 bytes back: %v", flags, matched)
		}

		if near := implodetest.Tokens(samples()["far"], flags); !slices.ContainsFunc(near,
			func(token implodetest.Token) bool { return token.Back == 4096 }) {
			t.Errorf("flags %d: no match 4096 bytes back", flags)
		}
	}
}

// TestReadsAsAReaderShould: the reader gives its bytes whatever is asked of
// it, from a source that gives its own a byte at a time.
func TestReadsAsAReaderShould(t *testing.T) {
	t.Parallel()

	sample := words(8000)

	for _, flags := range every() {
		imploded := implodetest.Implode(sample, flags)
		size := uint64(len(sample))

		if err := iotest.TestReader(implode.NewReader(bytes.NewReader(imploded), flags, size), sample); err != nil {
			t.Error(err)
		}

		slow := iotest.OneByteReader(bytes.NewReader(imploded))
		if err := iotest.TestReader(implode.NewReader(slow, flags, size), sample); err != nil {
			t.Error(err)
		}
	}
}

// TestReadsNoByteItDoesNotNeed: from a source that gives its bytes one at a
// time, the reader takes those the member's length needs and leaves the
// ones after them.
func TestReadsNoByteItDoesNotNeed(t *testing.T) {
	t.Parallel()

	sample := words(8000)

	for _, flags := range every() {
		source := bytes.NewReader(append(implodetest.Implode(sample, flags), "what follows"...))

		got, err := io.ReadAll(implode.NewReader(source, flags, uint64(len(sample))))
		if rest, _ := io.ReadAll(source); err != nil || !bytes.Equal(got, sample) || string(rest) != "what follows" {
			t.Errorf("flags %d: %d bytes read, %v, and %q left", flags, len(got), err, rest)
		}
	}
}

// TestWhatNoWriterWrites: data that no writer writes is read as Info-ZIP
// reads it, from as many bytes as Info-ZIP counts, and refused where
// Info-ZIP refuses it.
func TestWhatNoWriterWrites(t *testing.T) {
	t.Parallel()

	for name, odd := range implodetest.Unwritten() {
		reader := implode.NewReader(bytes.NewReader(odd.Data), odd.Flags, odd.Size)

		got, err := io.ReadAll(reader)
		if string(got) != odd.Reads || errors.Is(err, implode.ErrCorrupt) != odd.Refused || err != nil && !odd.Refused {
			t.Errorf("%s: %q read, %v; it is %q", name, got, err, odd.Reads)
		}

		if used := reader.Used(); !odd.Refused && used != uint64(odd.Used) {
			t.Errorf("%s: %d bytes needed of %d; they are %d", name, used, len(odd.Data), odd.Used)
		}
	}
}

// TestDataThatEndsEarly: imploded data cut at any byte is refused when it
// is cut in the lengths of its codes, and otherwise read to the member's
// length with ones after its last bit, which needs more bytes than it has.
func TestDataThatEndsEarly(t *testing.T) {
	t.Parallel()

	sample := samples()["text"]

	for _, flags := range every() {
		imploded := implodetest.Implode(sample, flags)

		refused := 0

		for length := range imploded {
			got, used, err := exploded(imploded[:length], flags, len(sample))

			switch {
			case errors.Is(err, implode.ErrCorrupt):
				refused++
			case err != nil || len(got) < len(sample) || used <= uint64(length):
				t.Fatalf("flags %d, cut at %d: %d bytes read from %d, %v", flags, length, len(got), used, err)
			}
		}

		if refused == 0 || refused > len(imploded)/2 {
			t.Errorf("flags %d: refused at %d cuts of %d", flags, refused, len(imploded))
		}
	}
}

// TestASourceThatFails: an error of the source is the reader's, wherever
// in the data the source fails, after what was read before it, and stays
// its error.
func TestASourceThatFails(t *testing.T) {
	t.Parallel()

	sample := slices.Concat(words(40), bytes.Repeat([]byte("a"), 400), noise(20, 4))
	broken := errors.New("broken")

	for _, flags := range every() {
		imploded := implodetest.Implode(sample, flags)
		most := 0

		for sound := range imploded {
			source := io.MultiReader(bytes.NewReader(imploded[:sound]), iotest.ErrReader(broken))
			reader := implode.NewReader(source, flags, uint64(len(sample)))

			got, err := io.ReadAll(reader)
			if !errors.Is(err, broken) || !bytes.HasPrefix(sample, got) || len(got) < most {
				t.Fatalf("flags %d, after %d bytes: %d bytes read, %v", flags, sound, len(got), err)
			}

			if held, again := reader.Read(make([]byte, 1)); held != 0 || !errors.Is(again, broken) {
				t.Fatalf("flags %d, after %d bytes, read again: %d bytes, %v", flags, sound, held, again)
			}

			most = len(got)
		}

		if most < len(sample)/2 {
			t.Errorf("flags %d: %d bytes read at most of %d", flags, most, len(sample))
		}
	}
}

// resumed is a source that has more bytes after it said it had none.
type resumed struct {
	parts [][]byte
}

func (r *resumed) Read(buf []byte) (int, error) {
	if len(r.parts) == 0 || len(r.parts[0]) == 0 {
		r.parts = r.parts[min(1, len(r.parts)):]

		return 0, io.EOF
	}

	done := copy(buf, r.parts[0])
	r.parts[0] = r.parts[0][done:]

	return done, nil
}

// TestASourceThatGoesOnAfterItsEnd: the data ends where the source first
// says it does, whatever the source gives after that.
func TestASourceThatGoesOnAfterItsEnd(t *testing.T) {
	t.Parallel()

	odd := implodetest.Unwritten()["data that ends before the member does"]
	reader := implode.NewReader(&resumed{parts: [][]byte{odd.Data, []byte("more of it")}}, odd.Flags, odd.Size)

	if got, err := io.ReadAll(reader); err != nil || string(got) != odd.Reads {
		t.Errorf("%q read, %v", got, err)
	}
}

// FuzzExplode: any bytes are data that is refused, or read to the length
// of its member and no further than a match past it, for a member of any
// kind.
func FuzzExplode(f *testing.F) {
	for _, flags := range every() {
		for _, sample := range samples() {
			f.Add(implodetest.Implode(sample[:min(len(sample), 3000)], flags), flags, uint16(min(len(sample), 3000)))
		}
	}

	for _, odd := range implodetest.Unwritten() {
		f.Add(odd.Data, odd.Flags, uint16(odd.Size))
	}

	f.Fuzz(func(t *testing.T, data []byte, flags, size uint16) {
		const longest = 321

		got, used, err := exploded(data, flags, int(size))
		if errors.Is(err, implode.ErrCorrupt) {
			return
		}

		if err != nil || len(got) < int(size) || len(got) >= int(size)+longest || used == 0 {
			t.Fatalf("%d bytes read of %d, from %d bytes, %v", len(got), size, used, err)
		}
	})
}

// FuzzExplodesWhatWasImploded: any data imploded, for a member of any
// kind, is read back as it was.
func FuzzExplodesWhatWasImploded(f *testing.F) {
	f.Add([]byte("abababababababab"), uint16(0))
	f.Add(samples()["text"], uint16(implode.Coded))
	f.Add(noise(2000, 9), uint16(implode.Wide))

	f.Fuzz(func(t *testing.T, data []byte, flags uint16) {
		imploded := implodetest.Implode(data, flags)

		got, used, err := exploded(imploded, flags, len(data))
		if err != nil || !bytes.Equal(got, data) || used != uint64(len(imploded)) {
			t.Fatalf("%d bytes read of %d, from %d bytes of %d, %v", len(got), len(data), used, len(imploded), err)
		}
	})
}

func BenchmarkExplode(b *testing.B) {
	sample := words(150000)

	for _, flags := range every() {
		imploded := implodetest.Implode(sample, flags)

		b.Run(fmt.Sprintf("flags %d", flags), func(b *testing.B) {
			b.SetBytes(int64(len(sample)))

			for b.Loop() {
				reader := implode.NewReader(bytes.NewReader(imploded), flags, uint64(len(sample)))
				if _, err := io.Copy(io.Discard, reader); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
