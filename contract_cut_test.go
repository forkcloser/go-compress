package compress_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/forkcloser/go-compress"
	"github.com/forkcloser/go-compress/bzip2"
	"github.com/forkcloser/go-compress/internal/constants"
)

// cutStream is one format's stream to cut: its bytes, how many of them are
// its magic, and its own package's reader.
type cutStream struct {
	data      []byte
	magic     int
	newReader func(io.Reader) (io.ReadCloser, error)
}

// cutStreams is a short stream of every format, bzip2's from the fixture.
func cutStreams(t *testing.T) map[string]cutStream {
	t.Helper()

	fixture, err := os.ReadFile(filepath.Join("testdata", "payload.bz2"))
	if err != nil {
		t.Fatal(err)
	}

	streams := map[string]cutStream{"bzip2": {data: fixture, magic: 3, newReader: bzip2.NewReader}}

	for name, magic := range map[string]int{"zstd": 4, "gzip": 2, "xz": 6, "lz4": 4} {
		streams[name] = cutStream{
			data:      encoders()[name](t, payload(constants.KiB)),
			magic:     magic,
			newReader: codecPackages()[name].newReader,
		}
	}

	return streams
}

// readTo is the error of reading a decoder to its end, or of making it.
func readTo(reader io.ReadCloser, err error) error {
	if err != nil {
		return err
	}

	_, err = io.ReadAll(reader)
	_ = reader.Close()

	return err
}

// TestContractCutAtEveryByte: ErrCorrupt is "a stream cut short, with
// io.ErrUnexpectedEOF in the chain", wherever the cut falls: at every byte
// of every format's stream, read through Decompress as a stream and as a
// seekable input from where its magic is whole, and through the format's
// own reader from its first byte.
func TestContractCutAtEveryByte(t *testing.T) {
	t.Parallel()

	for name, stream := range cutStreams(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for at := 1; at < len(stream.data); at++ {
				cut := stream.data[:at]
				ways := map[string]error{"its own reader": readTo(stream.newReader(bytes.NewReader(cut)))}

				if at >= stream.magic {
					ways["Decompress, a stream"] = readTo(compress.Decompress(streamOnly{bytes.NewReader(cut)}))
					ways["Decompress, seekable"] = readTo(compress.Decompress(bytes.NewReader(cut)))
				}

				for way, err := range ways {
					if !errors.Is(err, compress.ErrCorrupt) || !errors.Is(err, io.ErrUnexpectedEOF) ||
						errors.Is(err, compress.ErrSource) {
						t.Errorf("cut at %d of %d, through %s: %v; want ErrCorrupt with io.ErrUnexpectedEOF",
							at, len(stream.data), way, err)
					}
				}
			}
		})
	}
}

// TestContractBzip2ReaderBehindASourceThatFails: bzip2's reader names "a
// failure of r" ErrSource as the other formats' do, with r's error in the
// chain, and never a stream that is at fault.
func TestContractBzip2ReaderBehindASourceThatFails(t *testing.T) {
	t.Parallel()

	stream := cutStreams(t)["bzip2"]

	err := readTo(stream.newReader(&halfThenFail{data: stream.data, err: errBoom}))
	if !errors.Is(err, compress.ErrSource) || !errors.Is(err, errBoom) || errors.Is(err, compress.ErrCorrupt) {
		t.Fatalf("%v; want ErrSource with the source's error", err)
	}
}
