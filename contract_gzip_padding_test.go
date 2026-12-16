package compress_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"testing"

	"github.com/forkcloser/go-compress"
	cgzip "github.com/forkcloser/go-compress/gzip"
)

// gzipReaders are the two ways to a gzip reader: Decompress, which finds
// the format, and the format's own package.
func gzipReaders() map[string]func(io.Reader) (io.ReadCloser, error) {
	return map[string]func(io.Reader) (io.ReadCloser, error){
		"Decompress":     compress.Decompress,
		"gzip.NewReader": cgzip.NewReader,
	}
}

// readGzip reads source whole through open.
func readGzip(open func(io.Reader) (io.ReadCloser, error), source io.Reader) ([]byte, error) {
	reader, err := open(source)
	if err != nil {
		return nil, err
	}

	data, err := io.ReadAll(reader)
	if err != nil {
		_ = reader.Close() // the read's error is the one to tell

		return data, err
	}

	return data, reader.Close()
}

// TestContractGzipPadding: zeros after a gzip stream's last member are
// padding, as gzip takes them, of a tape's block say: the stream ends there
// and nothing is wrong with it. Anything else after the last member is
// ErrCorrupt, a member after the padding included, and what the members
// held is read whole first. A source that fails there is ErrSource.
func TestContractGzipPadding(t *testing.T) {
	t.Parallel()

	first, second := payload(3000), payload(70000)
	one := encoders()["gzip"](t, first)
	two := slices.Concat(one, encoders()["gzip"](t, second))
	garbage := []byte("garbage!")

	for name, open := range gzipReaders() {
		for _, zeros := range []int{0, 1, 2, 7, 512, 10240} {
			padding := make([]byte, zeros)

			got, err := readGzip(open, bytes.NewReader(slices.Concat(one, padding)))
			if err != nil || !bytes.Equal(got, first) {
				t.Errorf("%s, a member and %d zeros: %d bytes, %v; want the member, whole", name, zeros, len(got), err)
			}

			got, err = readGzip(open, bytes.NewReader(slices.Concat(two, padding)))
			if err != nil || !bytes.Equal(got, slices.Concat(first, second)) {
				t.Errorf("%s, two members and %d zeros: %d bytes, %v; want both, whole", name, zeros, len(got), err)
			}
		}

		for label, after := range map[string][]byte{
			"garbage":                   garbage,
			"zeros and garbage":         slices.Concat(make([]byte, 8), garbage),
			"zeros and a member":        slices.Concat(make([]byte, 512), one),
			"a member's first byte":     {0x1f},
			"a first byte and no magic": {0x1f, 0x00},
		} {
			got, err := readGzip(open, bytes.NewReader(slices.Concat(one, after)))
			if !errors.Is(err, compress.ErrCorrupt) || errors.Is(err, compress.ErrSource) || !bytes.Equal(got, first) {
				t.Errorf(
					"%s, a member and %s: %d bytes, %v; want the member and ErrCorrupt",
					name,
					label,
					len(got),
					err,
				)
			}
		}

		for label, failure := range map[string]error{
			"an error":             errBroken,
			"an error of the end":  fmt.Errorf("%w: %w", errBroken, io.EOF),
			"an error of a cut":    fmt.Errorf("%w: %w", errBroken, io.ErrUnexpectedEOF),
			"the end, in an error": fmt.Errorf("read: %w", io.EOF),
		} {
			for _, zeros := range []int{0, 8} {
				source := &thenFail{data: slices.Concat(one, make([]byte, zeros)), err: failure}

				got, err := readGzip(open, source)
				if !errors.Is(err, compress.ErrSource) || !errors.Is(err, failure) || !bytes.Equal(got, first) {
					t.Errorf(
						"%s, a member, %d zeros and a source that fails with %s: %d bytes, %v; want the member and ErrSource",
						name,
						zeros,
						label,
						len(got),
						err,
					)
				}
			}
		}
	}
}
