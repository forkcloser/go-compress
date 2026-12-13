package compress_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress"
	"github.com/forkcloser/go-compress/internal/codec"
	"github.com/forkcloser/go-compress/internal/constants"
)

// errResetAtEOF is a failure worded as an end: an error that wraps io.EOF,
// which no reader's end is.
var errResetAtEOF = fmt.Errorf("connection reset: %w", io.EOF)

// wantSourceFailure fails the test unless err is the source's failure and
// nothing else: its class, its error, and no word of a bad stream or of
// calls out of order.
func wantSourceFailure(t *testing.T, what string, err error) {
	t.Helper()

	if !errors.Is(err, compress.ErrSource) || !errors.Is(err, errResetAtEOF) ||
		errors.Is(err, compress.ErrCorrupt) || errors.Is(err, compress.ErrClosed) {
		t.Errorf("%s: %v; want ErrSource with the source's error", what, err)
	}
}

// cuts are where the source fails: before a byte, inside the stream, and
// after all of it, where a decoder waits for the end.
func cuts(data []byte) map[string]int {
	return map[string]int{"before a byte": 0, "inside the stream": len(data) / 2, "after the stream": len(data)}
}

// read is what reading all of a decoder gave, the decoder's own refusal
// included.
func read(reader io.ReadCloser, err error) error {
	if err != nil {
		return err
	}

	_, err = io.ReadAll(reader)
	_ = reader.Close()

	return err
}

// TestContractSourceErrorThatWrapsEOF: "a source that fails, here or later,
// is ErrSource", and a source's end is io.EOF itself, as io.Copy and
// io.ReadAll have it: an error that wraps io.EOF is a failure. It is never
// taken for the end, wherever in the stream it comes and whatever the
// decoder makes of it.
func TestContractSourceErrorThatWrapsEOF(t *testing.T) {
	t.Parallel()

	content := payload(300 * constants.KiB)

	t.Run("Compress", func(t *testing.T) {
		t.Parallel()

		compressed := compress.Compress(&thenFail{data: content, err: errResetAtEOF})
		wantSourceFailure(t, "read", read(compressed, nil))
	})

	for name, encode := range encoders() {
		t.Run("Decompress/"+name, func(t *testing.T) {
			t.Parallel()

			data := encode(t, content)

			for where, at := range cuts(data) {
				wantSourceFailure(t, where, read(compress.Decompress(&thenFail{data: data[:at], err: errResetAtEOF})))
			}
		})
	}

	for name, pkg := range codecPackages() {
		t.Run("NewReader/"+name, func(t *testing.T) {
			t.Parallel()

			data := encoders()[name](t, content)

			for where, at := range cuts(data) {
				wantSourceFailure(t, where, read(pkg.newReader(&thenFail{data: data[:at], err: errResetAtEOF})))
			}
		})
	}
}

// TestContractSeekableSourceErrorThatWrapsEOF: the same of an input read at
// offsets, at its magic and under the decoder.
func TestContractSeekableSourceErrorThatWrapsEOF(t *testing.T) {
	t.Parallel()

	data := xzBlocks(t, payload(300*constants.KiB), 64*constants.KiB)

	for where, at := range map[string]int64{"at the magic": 0, "under the decoder": int64(len(data) / 2)} {
		input := &failingAt{Reader: bytes.NewReader(data), off: at, err: errResetAtEOF}

		wantSourceFailure(t, where, read(compress.Decompress(input)))
	}
}

// TestContractUntarSourceErrorThatWrapsEOF: "a reader that fails is
// ErrSource", between two entries as inside one: an archive its source cut
// short is never an archive that ended there.
func TestContractUntarSourceErrorThatWrapsEOF(t *testing.T) {
	t.Parallel()

	const block = 512

	archive := archiveOf(t, func(w *tar.Writer) {
		writeEntry(t, w, &tar.Header{Name: "a", Mode: 0o644, Typeflag: tar.TypeReg}, "aaaa")
		writeEntry(t, w, &tar.Header{Name: "b", Mode: 0o644, Typeflag: tar.TypeReg}, "bbbb")
	})

	for where, at := range map[string]int{
		"before a byte":      0,
		"inside the first":   block,
		"between the two":    2 * block,
		"inside the second":  3 * block,
		"before the trailer": 4 * block,
	} {
		root, _ := openRoot(t)

		wantSourceFailure(t, where, compress.Untar(&thenFail{data: archive[:at], err: errResetAtEOF}, root))
	}
}

// TestContractDecoderErrorThatWrapsEOF: a decoder's end is io.EOF itself
// too. An error of its own that wraps io.EOF, over a source that did not
// fail, is ErrCorrupt after what it decoded, never the end of it.
func TestContractDecoderErrorThatWrapsEOF(t *testing.T) {
	t.Parallel()

	errFrame := fmt.Errorf("frame cut: %w", io.EOF)

	reader, err := codec.Reader(func(io.Reader) (io.ReadCloser, error) {
		return io.NopCloser(&thenFail{data: []byte("decoded"), err: errFrame}), nil
	}, strings.NewReader("a stream"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := io.ReadAll(reader)
	if string(got) != "decoded" || !errors.Is(err, compress.ErrCorrupt) || !errors.Is(err, errFrame) ||
		errors.Is(err, compress.ErrSource) {
		t.Fatalf("%q, %v; want what was decoded, then ErrCorrupt with the decoder's error", got, err)
	}

	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
}
