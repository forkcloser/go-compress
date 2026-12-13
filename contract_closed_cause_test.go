package compress_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/forkcloser/go-compress"
	"github.com/forkcloser/go-compress/internal/constants"
)

// TestContractClosedCause: ErrClosed has "os.ErrClosed or io.ErrClosedPipe
// ... in the chain". It is os.ErrClosed for a Read or a Write after Close,
// of every reader and writer the module returns, and io.ErrClosedPipe for
// the two readers that are the end of a pipe, Compress's and Tar's.
func TestContractClosedCause(t *testing.T) {
	t.Parallel()

	content := payload(constants.KiB)
	one := make([]byte, 1)

	readers := map[string]func() (io.ReadCloser, error){
		"ReadAhead": func() (io.ReadCloser, error) {
			return compress.ReadAhead(io.NopCloser(bytes.NewReader(content))), nil
		},
	}

	for name, stream := range cutStreams(t) {
		readers[name+"'s own reader"] = func() (io.ReadCloser, error) {
			return stream.newReader(bytes.NewReader(stream.data))
		}
		readers["Decompress, "+name+" as a stream"] = func() (io.ReadCloser, error) {
			return compress.Decompress(streamOnly{bytes.NewReader(stream.data)})
		}
		readers["Decompress, "+name+" seekable"] = func() (io.ReadCloser, error) {
			return compress.Decompress(bytes.NewReader(stream.data))
		}
	}

	for name, open := range readers {
		reader, err := open()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if err := reader.Close(); err != nil {
			t.Fatalf("%s: Close: %v", name, err)
		}

		if _, err := reader.Read(one); !errors.Is(err, compress.ErrClosed) || !errors.Is(err, os.ErrClosed) {
			t.Errorf("%s, a Read after Close: %v; want ErrClosed with os.ErrClosed", name, err)
		}
	}

	for name, pkg := range codecPackages() {
		writer, err := pkg.newWriter(io.Discard)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if err := writer.Close(); err != nil {
			t.Fatalf("%s: Close: %v", name, err)
		}

		if _, err := writer.Write(one); !errors.Is(err, compress.ErrClosed) || !errors.Is(err, os.ErrClosed) {
			t.Errorf("%s's writer, a Write after Close: %v; want ErrClosed with os.ErrClosed", name, err)
		}
	}

	for name, pipe := range map[string]io.ReadCloser{
		"Compress": compress.Compress(bytes.NewReader(content)),
		"Tar":      compress.Tar(tree()),
	} {
		if err := pipe.Close(); err != nil {
			t.Fatalf("%s: Close: %v", name, err)
		}

		if _, err := pipe.Read(one); !errors.Is(err, compress.ErrClosed) || !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("%s, a Read after Close: %v; want ErrClosed with io.ErrClosedPipe", name, err)
		}
	}
}
