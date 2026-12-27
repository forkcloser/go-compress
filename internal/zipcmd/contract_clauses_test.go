package zipcmd_test

// Two clauses no other test runs: the level asked for is the level used,
// and a directory that cannot be read under -r.

import (
	"archive/zip"
	"bytes"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/zipcmd"
)

// prose is text a higher level packs tighter: words drawn from a short
// list, in no order.
func prose() string {
	words := strings.Fields("the quick brown fox jumps over the lazy dog and runs home again before night")
	source := rand.New(rand.NewPCG(3, 4))

	var text strings.Builder
	for text.Len() < 200_000 {
		text.WriteString(words[source.IntN(len(words))] + " ")
	}

	return text.String()
}

// TestContractLevelIsTheLevelUsed: -1 and -9 deflate the same file to
// different sizes, the higher level the smaller, and both read back.
func TestContractLevelIsTheLevelUsed(t *testing.T) {
	tree(t)

	text := prose()
	writeFile(t, "prose.txt", text)

	sizes := map[string]uint64{}

	for _, level := range []string{"-1", "-9"} {
		archive := []byte(mustRun(t, "", "-q", level, "-", "prose.txt"))

		reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			t.Fatalf("%s: %v", level, err)
		}

		if len(reader.File) != 1 {
			t.Fatalf("%s: %d entries", level, len(reader.File))
		}

		entry := reader.File[0]
		if entry.Method != zip.Deflate {
			t.Errorf("%s: method %d, want deflate", level, entry.Method)
		}

		if got := readArchive(t, archive)[0].data; got != text {
			t.Errorf("%s: the entry does not read back", level)
		}

		sizes[level] = entry.CompressedSize64
	}

	if sizes["-9"] >= sizes["-1"] {
		t.Errorf("-9 deflates to %d bytes, -1 to %d", sizes["-9"], sizes["-1"])
	}
}

// TestContractUnreadableDirectory: under -r a directory that cannot be read
// is stored as its own entry, reported, and not descended; the rest is
// archived and the status is 18.
func TestContractUnreadableDirectory(t *testing.T) {
	if os.Getuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("root reads anything, and Windows has no mode to lock a directory with")
	}

	tree(t)
	writeFile(t, filepath.Join("d", "z.txt"), "after\n")

	locked := filepath.Join("d", "sub")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}

	// For the removal of the test's directory.
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	said := "\tzip warning: could not open for reading: d/sub\n"

	status, _, stderr := run(t, "", "-qr", "locked.zip", "d")
	if status != zipcmd.ExitInput || stderr != said {
		t.Errorf("exit %d, stderr %q, want %d and %q", status, stderr, zipcmd.ExitInput, said)
	}

	want := "d/ d/a.txt d/sub/ d/z.txt"
	if got := strings.Join(names(readArchiveFile(t, "locked.zip")), " "); got != want {
		t.Errorf("the archive holds %q, want %q", got, want)
	}
}
