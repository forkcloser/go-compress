package compress_test

import (
	"errors"
	"io"
	"testing"

	"github.com/forkcloser/go-compress"
	"github.com/forkcloser/go-compress/internal/constants"
)

// shortWriter takes half of what it is given and reports no error, which
// io.Writer forbids and a destination may do all the same.
type shortWriter struct{ taken int }

func (w *shortWriter) Write(p []byte) (int, error) {
	n := len(p) / 2
	w.taken += n

	return n, nil
}

// TestContractWriterOverShortWrites: a destination that takes less than it
// is given without an error is a destination that failed: ErrDestination,
// with io.ErrShortWrite in the chain, from NewWriter, Write or Close,
// whichever reaches it. No encoder leaves a stream cut short unreported.
func TestContractWriterOverShortWrites(t *testing.T) {
	t.Parallel()

	for name, pkg := range codecPackages() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			destination := &shortWriter{}
			writer, newErr := pkg.newWriter(destination)

			var writeErr, closeErr error
			if newErr == nil {
				_, writeErr = writer.Write(payload(constants.MiB))
				closeErr = writer.Close()
			}

			if newErr == nil && writeErr == nil && closeErr == nil {
				t.Fatalf("%d bytes of a stream reached the destination, short, and nothing said so", destination.taken)
			}

			for _, err := range []error{newErr, writeErr, closeErr} {
				if err != nil && (!errors.Is(err, compress.ErrDestination) || !errors.Is(err, io.ErrShortWrite)) {
					t.Fatalf("got %v, want ErrDestination wrapping io.ErrShortWrite", err)
				}
			}
		})
	}
}
