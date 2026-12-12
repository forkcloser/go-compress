package compress_test

import (
	"errors"
	"io"
	"testing"
	"testing/synctest"

	"github.com/forkcloser/go-compress"
	"github.com/forkcloser/go-compress/internal/constants"
)

// TestContractCloseUnderAParkedRead: for zstd and xz as for gzip, a Read
// parked on a source that hangs comes back ErrClosed when another goroutine
// closes the reader, and Close returns once the source does; neither is
// left parked, and the two do not race. (The race lane is what holds the
// last: zstd's decoder is not safe under a Close of its own.)
func TestContractCloseUnderAParkedRead(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"zstd", "xz", "gzip"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			whole := encoders()[name](t, payload(4*constants.MiB+1))

			// In a bubble, where a goroutine is known to be parked, with no
			// clock: a Read or a Close left parked is the bubble's deadlock.
			synctest.Test(t, func(t *testing.T) {
				source := &stallingSource{data: whole[:len(whole)-2], release: make(chan struct{})}

				reader, err := compress.Decompress(source)
				if err != nil {
					t.Fatal(err)
				}

				readErr := make(chan error, 1)

				go func() {
					_, err := io.Copy(io.Discard, reader) // drains what was decoded, then parks on the stall
					readErr <- err
				}()

				synctest.Wait() // the Read is parked

				closeErr := make(chan error, 1)

				go func() { closeErr <- reader.Close() }()

				if err := <-readErr; !errors.Is(err, compress.ErrClosed) {
					t.Errorf("the parked Read returned %v, want ErrClosed", err)
				}

				close(source.release)

				if err := <-closeErr; err != nil {
					t.Error(err)
				}
			})
		})
	}
}
