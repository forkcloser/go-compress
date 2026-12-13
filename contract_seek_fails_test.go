package compress_test

import (
	"bytes"
	"sync/atomic"
	"testing"

	"github.com/forkcloser/go-compress"
	"github.com/forkcloser/go-compress/internal/constants"
)

// seekFailsAt is a seekable input whose Seek fails on one of its calls,
// before it moves anything, and that counts what is read through Read.
type seekFailsAt struct {
	*bytes.Reader

	call  int
	calls int
	reads atomic.Int64
}

func (s *seekFailsAt) Seek(offset int64, whence int) (int64, error) {
	s.calls++
	if s.calls == s.call {
		return 0, errSeek
	}

	return s.Reader.Seek(offset, whence)
}

func (s *seekFailsAt) Read(p []byte) (int, error) {
	s.reads.Add(1)

	return s.Reader.Read(p)
}

// TestContractSeekThatFailsBeforeTheOffsetMoved: an input whose Seek fails
// when asked where it is, or when asked for its end, has not moved: it is
// no seekable input after all, and is read as the stream it is, whole. Only
// a Seek that cannot put the offset back is the input's failure.
func TestContractSeekThatFailsBeforeTheOffsetMoved(t *testing.T) {
	t.Parallel()

	want := payload(300 * constants.KiB)
	data := xzBlocks(t, want, 64*constants.KiB)

	for call, asked := range map[int]string{1: "where it is", 2: "for its end"} {
		input := &seekFailsAt{Reader: bytes.NewReader(data), call: call}

		reader, err := compress.Decompress(input)
		if err != nil {
			t.Fatalf("a Seek that fails when asked %s: %v; want the input read as a stream", asked, err)
		}

		if got := drain(t, reader); !bytes.Equal(got, want) {
			t.Fatalf("a Seek that fails when asked %s: %d bytes back; want %d", asked, len(got), len(want))
		}

		if input.reads.Load() == 0 {
			t.Fatalf("a Seek that fails when asked %s: the input was not read through Read", asked)
		}
	}
}
