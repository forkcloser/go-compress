package compress_test

import (
	"bytes"
	"errors"
	"io"
	"os/exec"
	"testing"

	"github.com/forkcloser/go-compress"
	"github.com/forkcloser/go-compress/bzip2"
	"github.com/forkcloser/go-compress/gzip"
	"github.com/forkcloser/go-compress/internal/reference"
	"github.com/forkcloser/go-compress/lz4"
	"github.com/forkcloser/go-compress/xz"
	"github.com/forkcloser/go-compress/zstd"
)

// overNothing is what a format package's reader makes of a stream of no
// bytes: how much it read, and its error or its constructor's.
func overNothing(newReader func(io.Reader) (io.ReadCloser, error)) (int, error) {
	reader, err := newReader(bytes.NewReader(nil))
	if err != nil {
		return 0, err
	}

	got, err := io.ReadAll(reader)
	_ = reader.Close()

	return len(got), err
}

// TestContractPackageReaderOverNoBytes: "ErrCorrupt for a stream the
// decoder refuses or cut short, one of no bytes included", with
// io.ErrUnexpectedEOF in the chain as for any other cut, and without io.EOF,
// which is the end of a stream that had one.
func TestContractPackageReaderOverNoBytes(t *testing.T) {
	t.Parallel()

	for name, newReader := range map[string]func(io.Reader) (io.ReadCloser, error){
		"gzip":  gzip.NewReader,
		"xz":    xz.NewReader,
		"zstd":  zstd.NewReader,
		"bzip2": bzip2.NewReader,
	} {
		n, err := overNothing(newReader)
		if n != 0 || !errors.Is(err, compress.ErrCorrupt) || !errors.Is(err, io.ErrUnexpectedEOF) ||
			errors.Is(err, io.EOF) {
			t.Errorf("%s: %d bytes, %v; want ErrCorrupt with io.ErrUnexpectedEOF and without io.EOF", name, n, err)
		}
	}
}

// TestContractLz4ReaderOverNoBytes: "a stream of no bytes is one of no
// frames, and reads as nothing".
func TestContractLz4ReaderOverNoBytes(t *testing.T) {
	t.Parallel()

	if n, err := overNothing(lz4.NewReader); n != 0 || err != nil {
		t.Fatalf("%d bytes, %v; want nothing and no error", n, err)
	}
}

// TestContractInteropNoBytes: over no bytes, the zstd tool and the lz4 tool
// each say what the package's reader says: one refuses, the other reads
// nothing.
func TestContractInteropNoBytes(t *testing.T) {
	t.Parallel()

	for name, newReader := range map[string]func(io.Reader) (io.ReadCloser, error){
		"zstd": zstd.NewReader,
		"lz4":  lz4.NewReader,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			tool := reference.Find(t, name, "-V")

			cmd := exec.CommandContext(t.Context(), tool, "-d", "-c")
			cmd.Stdin = bytes.NewReader(nil)

			out, theirs := cmd.Output()
			_, ours := overNothing(newReader)

			if len(out) != 0 || (theirs == nil) != (ours == nil) {
				t.Fatalf("the tool: %d bytes, %v; the reader: %v", len(out), theirs, ours)
			}
		})
	}
}
