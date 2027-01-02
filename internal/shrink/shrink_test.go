package shrink_test

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/forkcloser/go-compress/internal/shrink"
	"github.com/forkcloser/go-compress/internal/shrink/shrinktest"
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
// it: text that shrinks, and that goes on making strings.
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
// times, bytes that shrink to more than they were, and text long enough to
// use every code several times over.
func samples() map[string][]byte {
	return map[string][]byte{
		"nothing":  nil,
		"one byte": []byte("x"),
		"text":     []byte(strings.Repeat("the quick brown fox jumps over the lazy dog. ", 50)),
		"a run":    bytes.Repeat([]byte("a"), 100000),
		"noise":    noise(30000, 1),
		"words":    words(40000),
	}
}

// unshrunk is shrunk data read to its end.
func unshrunk(data []byte) ([]byte, error) {
	return io.ReadAll(shrink.NewReader(bytes.NewReader(data)))
}

// TestUnshrinksWhatWasShrunk: data shrunk is read back as it was, when the
// codes are given up as a writer gives them up, and when they are given up
// sooner and more often than one does.
func TestUnshrinksWhatWasShrunk(t *testing.T) {
	t.Parallel()

	for name, sample := range samples() {
		for _, every := range []int{0, 300, 7} {
			got, err := unshrunk(shrinktest.Shrink(sample, every))
			if err != nil || !bytes.Equal(got, sample) {
				t.Errorf("%s, given up every %d: %d bytes read of %d, %v", name, every, len(got), len(sample), err)
			}
		}
	}
}

// TestShrinkingShrinks: text is shrunk to less than a third of itself, so
// what the reader is tested on is strings of many bytes, in more of them
// than there are codes: codes of every width, given up when none is left.
func TestShrinkingShrinks(t *testing.T) {
	t.Parallel()

	sample := samples()["words"]

	if shrunk := shrinktest.Shrink(sample, 0); len(shrunk) > len(sample)/3 {
		t.Errorf("%d bytes shrunk to %d", len(sample), len(shrunk))
	}
}

// TestReadsAsAReaderShould: the reader gives its bytes whatever is asked of
// it, from a source that gives its own a byte at a time.
func TestReadsAsAReaderShould(t *testing.T) {
	t.Parallel()

	sample := words(8000)
	shrunk := shrinktest.Shrink(sample, 0)

	if err := iotest.TestReader(shrink.NewReader(bytes.NewReader(shrunk)), sample); err != nil {
		t.Error(err)
	}

	if err := iotest.TestReader(shrink.NewReader(iotest.OneByteReader(bytes.NewReader(shrunk))), sample); err != nil {
		t.Error(err)
	}
}

// TestWhatNoWriterWrites: data that no writer writes is read as Info-ZIP
// reads it, and refused where Info-ZIP refuses it, after the bytes it read
// of it.
func TestWhatNoWriterWrites(t *testing.T) {
	t.Parallel()

	for name, odd := range shrinktest.Unwritten() {
		got, err := unshrunk(odd.Data)
		if string(got) != odd.Reads || errors.Is(err, shrink.ErrCorrupt) != odd.Refused || err != nil && !odd.Refused {
			t.Errorf("%s: %d bytes read, %q, %v; they are %d, %q", name, len(got), cut(got), err, len(odd.Reads),
				cut([]byte(odd.Reads)))
		}
	}
}

// cut is the first bytes of some.
func cut(all []byte) []byte {
	return all[:min(len(all), 20)]
}

// TestDataEndsWhereItsBytesDo: shrunk data cut at any byte is data all the
// same, and what is read of it begins as the whole does up to the last
// codes: the data has no end of its own to miss.
func TestDataEndsWhereItsBytesDo(t *testing.T) {
	t.Parallel()

	sample := samples()["text"]
	shrunk := shrinktest.Shrink(sample, 0)

	for length := range shrunk {
		got, err := unshrunk(shrunk[:length])
		if err != nil {
			t.Fatalf("cut at %d: %v", length, err)
		}

		// The last code may be one the data has not all the bits of.
		if whole := max(0, length*8/9-1); len(got) < whole || !bytes.HasPrefix(sample, got[:whole]) {
			t.Fatalf("cut at %d: %d bytes read, which are not how the data begins", length, len(got))
		}
	}
}

// TestASourceThatFails: an error of the source is the reader's, after what
// was read before it, and stays its error.
func TestASourceThatFails(t *testing.T) {
	t.Parallel()

	sample := samples()["text"]
	shrunk := shrinktest.Shrink(sample, 0)
	broken := errors.New("broken")

	reader := shrink.NewReader(io.MultiReader(io.LimitReader(bytes.NewReader(shrunk), 100), iotest.ErrReader(broken)))

	got, err := io.ReadAll(reader)
	if !errors.Is(err, broken) || !bytes.HasPrefix(sample, got) || len(got) == 0 {
		t.Errorf("%d bytes read, %v", len(got), err)
	}

	if held, again := reader.Read(make([]byte, 1)); held != 0 || !errors.Is(again, broken) {
		t.Errorf("read again: %d bytes, %v", held, again)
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

	reader := shrink.NewReader(&resumed{parts: [][]byte{[]byte("A"), []byte("BCD")}})

	for range 3 {
		if got, err := io.ReadAll(reader); err != nil || string(got) != "A" && len(got) != 0 {
			t.Fatalf("%q read, %v", got, err)
		}
	}
}

// FuzzUnshrink: any bytes are data that is read to its end or refused, and
// never more than a string for each code they hold.
func FuzzUnshrink(f *testing.F) {
	for _, sample := range samples() {
		f.Add(shrinktest.Shrink(sample[:min(len(sample), 3000)], 0))
	}

	for _, odd := range shrinktest.Unwritten() {
		f.Add(odd.Data)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		const longest = 8192

		got, err := unshrunk(data)
		if err != nil && !errors.Is(err, shrink.ErrCorrupt) {
			t.Fatalf("%d bytes read, %v", len(got), err)
		}

		if most := (len(data)*8/9 + 1) * longest; len(got) > most {
			t.Fatalf("%d bytes read of %d", len(got), len(data))
		}
	})
}

// FuzzUnshrinksWhatWasShrunk: any data shrunk, with codes given up at any
// pace, is read back as it was.
func FuzzUnshrinksWhatWasShrunk(f *testing.F) {
	f.Add([]byte("abababababababab"), uint8(0))
	f.Add(samples()["text"], uint8(5))
	f.Add(noise(2000, 9), uint8(1))

	f.Fuzz(func(t *testing.T, data []byte, every uint8) {
		got, err := unshrunk(shrinktest.Shrink(data, int(every)))
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("%d bytes read of %d, %v", len(got), len(data), err)
		}
	})
}

func BenchmarkUnshrink(b *testing.B) {
	sample := words(150000)
	shrunk := shrinktest.Shrink(sample, 0)

	b.SetBytes(int64(len(sample)))

	for b.Loop() {
		if _, err := io.Copy(io.Discard, shrink.NewReader(bytes.NewReader(shrunk))); err != nil {
			b.Fatal(err)
		}
	}
}
