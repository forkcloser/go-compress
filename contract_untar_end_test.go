package compress_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress"
)

// untarCompressed extracts the compressed archive data into a new root, read
// as a stream or as the *bytes.Reader it is, and returns Decompress's error
// or Untar's.
func untarCompressed(t *testing.T, data []byte, stream bool) error {
	t.Helper()

	var source io.Reader = bytes.NewReader(data)
	if stream {
		source = streamOnly{r: bytes.NewReader(data)}
	}

	root, _ := openRoot(t)

	reader, err := compress.Decompress(source)
	if err != nil {
		return err
	}

	defer func() { _ = reader.Close() }()

	return compress.Untar(reader, root)
}

// oneFile is an archive of a.txt, and what a.txt holds.
func oneFile(t *testing.T) ([]byte, string) {
	t.Helper()

	content := strings.Repeat("alpha ", 700)

	return archiveOf(t, func(w *tar.Writer) {
		writeEntry(t, w, &tar.Header{Name: "a.txt", Typeflag: tar.TypeReg, Mode: 0o644}, content)
	}), content
}

// TestContractUntarHearsTheStreamsCheck: "Untar reads reader to its end, not
// to the archive's: a compressed stream keeps its check after the archive's
// last block". An archive whose stream is damaged or cut in its last bytes,
// after everything the archive holds, is ErrCorrupt from Untar over
// Decompress, in every format.
func TestContractUntarHearsTheStreamsCheck(t *testing.T) {
	t.Parallel()

	archive, _ := oneFile(t)

	// The last bytes of each format's stream, all of them after the
	// archive's own: gzip's CRC-32 and size, zstd's checksum, lz4's end
	// mark and checksum, xz's index and footer.
	for name, tail := range map[string]int{"gzip": 8, "zstd": 4, "lz4": 8, "xz": 32} {
		whole := encoders()[name](t, archive)

		for _, stream := range []bool{true, false} {
			if err := untarCompressed(t, whole, stream); err != nil {
				t.Errorf("%s, whole (stream %t): %v", name, stream, err)
			}

			for back := 1; back <= tail; back++ {
				damaged := bytes.Clone(whole)
				damaged[len(damaged)-back] ^= 0x01

				if err := untarCompressed(t, damaged, stream); !errors.Is(err, compress.ErrCorrupt) {
					t.Errorf("%s, a bit flipped %d from the end (stream %t): %v; want ErrCorrupt",
						name, back, stream, err)
				}

				if err := untarCompressed(t, whole[:len(whole)-back], stream); !errors.Is(err, compress.ErrCorrupt) {
					t.Errorf("%s, cut %d from the end (stream %t): %v; want ErrCorrupt", name, back, stream, err)
				}
			}
		}
	}
}

// TestContractUntarAfterACompressedStream: what follows a compressed stream
// is its decoder's to judge, and Untar tells what it says: padding and a
// second stream are read, and anything else is ErrCorrupt.
func TestContractUntarAfterACompressedStream(t *testing.T) {
	t.Parallel()

	archive, _ := oneFile(t)
	garbage := []byte("garbage!")

	for name, zeros := range map[string]bool{"gzip": true, "xz": true, "zstd": false, "lz4": false} {
		whole := encoders()[name](t, archive)

		for _, stream := range []bool{true, false} {
			if err := untarCompressed(t, slices.Concat(whole, whole), stream); err != nil {
				t.Errorf("%s, two streams (stream %t): %v", name, stream, err)
			}

			if err := untarCompressed(
				t,
				slices.Concat(whole, garbage),
				stream,
			); !errors.Is(
				err,
				compress.ErrCorrupt,
			) {
				t.Errorf("%s and garbage (stream %t): %v; want ErrCorrupt", name, stream, err)
			}

			err := untarCompressed(t, slices.Concat(whole, make([]byte, 512)), stream)
			if zeros && err != nil {
				t.Errorf("%s and 512 zeros (stream %t): %v; want them taken for padding", name, stream, err)
			}

			if !zeros && !errors.Is(err, compress.ErrCorrupt) {
				t.Errorf("%s and 512 zeros (stream %t): %v; want ErrCorrupt", name, stream, err)
			}
		}
	}
}

// TestContractUntarReadsWhatFollowsTheArchive: "What follows the archive is
// read and discarded: nothing of reader is left for its caller". A reader
// that fails after the archive's end is ErrSource, its error in the chain,
// an error that wraps io.EOF included, "with the entries read before it
// already extracted".
func TestContractUntarReadsWhatFollowsTheArchive(t *testing.T) {
	t.Parallel()

	archive, content := oneFile(t)
	following := bytes.Repeat([]byte("what follows "), 5000)

	for _, after := range [][]byte{nil, following[:1], following, make([]byte, 4096)} {
		root, dir := openRoot(t)
		reader := bytes.NewReader(slices.Concat(archive, after))

		if err := compress.Untar(reader, root); err != nil {
			t.Errorf("an archive and %d bytes: %v", len(after), err)
		}

		if reader.Len() != 0 {
			t.Errorf("an archive and %d bytes: %d left unread", len(after), reader.Len())
		}

		if got, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(got) != content {
			t.Errorf("an archive and %d bytes: a.txt is %d bytes, %v", len(after), len(got), err)
		}
	}

	for label, failure := range map[string]error{
		"an error":             errBroken,
		"an error of the end":  fmt.Errorf("%w: %w", errBroken, io.EOF),
		"the end, in an error": fmt.Errorf("read: %w", io.EOF),
	} {
		for _, after := range [][]byte{nil, following} {
			root, dir := openRoot(t)
			source := &thenFail{data: slices.Concat(archive, after), err: failure}

			if err := compress.Untar(source, root); !errors.Is(err, compress.ErrSource) || !errors.Is(err, failure) {
				t.Errorf("an archive, %d bytes and a reader that fails with %s: %v; want ErrSource",
					len(after), label, err)
			}

			if got, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(got) != content {
				t.Errorf("an archive, %d bytes and a reader that fails with %s: a.txt is %d bytes, %v",
					len(after), label, len(got), err)
			}
		}
	}
}
