package compress_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/forkcloser/go-compress"
	"github.com/forkcloser/go-compress/internal/constants"
)

// TestContractSeekableInputOffset: a seekable input "is decoded from its
// current offset to its end". Of a format with a seekable decoder, "its
// offset is left where it was"; of any other, it "is read as a stream,
// through Read, its offset moving with what is read".
func TestContractSeekableInputOffset(t *testing.T) {
	t.Parallel()

	const before = 12

	want := payload(300 * constants.KiB)

	for name, encode := range encoders() {
		data := append(make([]byte, before), encode(t, want)...)
		input := bytes.NewReader(data)

		if _, err := input.Seek(before, io.SeekStart); err != nil {
			t.Fatal(err)
		}

		reader, err := compress.Decompress(input)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if got := drain(t, reader); !bytes.Equal(got, want) {
			t.Fatalf("%s: %d bytes back from offset %d; want %d", name, len(got), before, len(want))
		}

		after, err := input.Seek(0, io.SeekCurrent)
		if err != nil {
			t.Fatal(err)
		}

		if end := int64(len(data)); name == "xz" && after != before || name != "xz" && after != end {
			t.Errorf(
				"%s: the input's offset is %d after it was decoded from %d to its end at %d",
				name,
				after,
				before,
				end,
			)
		}
	}
}
