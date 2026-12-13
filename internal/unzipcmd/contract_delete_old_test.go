package unzipcmd_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// TestContractADirectoryInAFilesWayStays: under -o what is at an entry's
// name is deleted as a file is, so a directory there stays, empty or not:
// it is said to be what could not be deleted, with the system's reason,
// the status is 50, and the entries around it are extracted.
func TestContractADirectoryInAFilesWayStays(t *testing.T) {
	t.Parallel()

	for _, held := range []string{"", "kept"} {
		dir := t.TempDir()
		out := filepath.Join(dir, "out")
		archive := build(t, filepath.Join(dir, "a.zip"),
			member{name: "a.txt", data: "a\n"},
			member{name: "inner.txt", data: "new\n"},
			member{name: "z.txt", data: "z\n"},
		)

		if err := os.MkdirAll(filepath.Join(out, "inner.txt"), 0o755); err != nil {
			t.Fatal(err)
		}

		if held != "" {
			if err := os.WriteFile(filepath.Join(out, "inner.txt", held), []byte("old\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		status, stdout, stderr := run(t, "-o", "-q", archive, "-d", out)
		if status != unzipcmd.ExitDisk || stdout != "" || !strings.HasPrefix(stderr, "error:  cannot delete old ") ||
			strings.Count(stderr, "\n") != 2 {
			t.Errorf("exit %d, stdout %q, stderr %q; want %d and the two lines of what cannot be deleted",
				status, stdout, stderr, unzipcmd.ExitDisk)
		}

		if info, err := os.Lstat(filepath.Join(out, "inner.txt")); err != nil || !info.IsDir() {
			t.Error("the directory is gone")
		}

		if held != "" {
			if got := readFile(t, filepath.Join(out, "inner.txt", held)); got != "old\n" {
				t.Errorf("what the directory held is %q", got)
			}
		}

		if got := readFile(t, filepath.Join(out, "a.txt")) + readFile(t, filepath.Join(out, "z.txt")); got != "a\nz\n" {
			t.Errorf("the entries around it hold %q", got)
		}
	}
}
