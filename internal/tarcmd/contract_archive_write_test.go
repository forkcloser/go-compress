package tarcmd_test

import (
	"bytes"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// unwritten is a directory with one file in it, "big", of size bytes that
// no compression makes fewer.
func unwritten(t *testing.T, size int) string {
	t.Helper()

	content := make([]byte, size)
	noise := rand.NewChaCha8([32]byte{})

	if _, err := noise.Read(content); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "big"), content, 0o644); err != nil {
		t.Fatal(err)
	}

	return dir
}

// TestContractArchiveThatCannotBeWritten: when the archive cannot be
// written the run ends there, and what is said names the archive, "-" for
// standard output, and not the member being written: at its header, in its
// content and at the end of the archive, plain or compressed. The reason
// is the writer's own; a compressor's of a writer that is no file has the
// compressor's words before it.
func TestContractArchiveThatCannotBeWritten(t *testing.T) {
	t.Parallel()

	const size = 64 << 10

	dir := unwritten(t, size)
	said, reason := "tar: -: Cannot write: ", errStdoutGone.Error()+"\ntar: Error is not recoverable: exiting now\n"

	for _, flags := range [][]string{nil, {"-z"}, {"-J"}, {"--zstd"}, {"--lz4"}} {
		// The header, the content, and for the archive that is as long as
		// what it holds, the blocks that end it.
		places := []int{0, 1000}
		if flags == nil {
			places = append(places, 512+size)
		}

		for _, after := range places {
			var diag bytes.Buffer

			args := append(append([]string{}, flags...), "-cf", "-", "-C", dir, "big")

			status := tarcmd.Run(args, nil, &stdoutThatFails{after: after}, &diag, "test")

			got := diag.String()
			if status != tarcmd.ExitError || !strings.HasPrefix(got, said) || !strings.HasSuffix(got, reason) ||
				flags == nil && got != said+reason {
				t.Errorf("%v, failing after %d: exit %d, %q; want 2, %q", flags, after, status, got, said+reason)
			}
		}
	}
}
