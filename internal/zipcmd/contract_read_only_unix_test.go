//go:build unix

package zipcmd_test

// Unix alone: the archive is refused by its permission bits, and the words
// are the C library's.

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/forkcloser/go-compress/internal/zipcmd"
)

// TestContractReadOnlyArchive: an archive its user may not write is not
// updated, and not dated by -o, though the directory would let a new file
// take its name: Info-ZIP's status 15, the system's reason and "Could not
// create output file" with the archive's name. It is left as it was, mode
// and time too. With nothing to do, that is still what zip says first.
func TestContractReadOnlyArchive(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root is refused nothing")
	}

	tree(t)
	mustRun(t, "", "-q", "ro.zip", "d/a.txt")

	when := time.Date(2025, time.March, 4, 5, 6, 8, 0, time.UTC)
	if err := os.Chtimes("ro.zip", when, when); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod("ro.zip", 0o444); err != nil {
		t.Fatal(err)
	}

	archive, err := os.ReadFile("ro.zip")
	if err != nil {
		t.Fatal(err)
	}

	const refused = "zip I/O error: Permission denied\nzip error: Could not create output file (ro.zip)\n"

	for _, args := range [][]string{
		{"ro.zip", "d/sub/b.txt"},
		{"ro.zip", "d/a.txt"},
		{"-o", "ro.zip", "d/sub/b.txt"},
		{"-o", "ro.zip"},
	} {
		status, stdout, stderr := run(t, "", args...)
		if status != zipcmd.ExitCreate || stdout != "" || stderr != refused {
			t.Errorf("zip %v: exit %d, stdout %q, stderr %q; want %d and %q",
				args, status, stdout, stderr, zipcmd.ExitCreate, refused)
		}
	}

	for _, args := range [][]string{{"ro.zip"}, {"ro.zip", "missing"}} {
		status, _, stderr := run(t, "", args...)
		if status != zipcmd.ExitNothing || !strings.HasSuffix(stderr, "\nzip error: Nothing to do! (ro.zip)\n") {
			t.Errorf("zip %v: exit %d, stderr %q; want %d and nothing to do", args, status, stderr, zipcmd.ExitNothing)
		}
	}

	info, err := os.Stat("ro.zip")
	if err != nil {
		t.Fatal(err)
	}

	left, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}

	if got, readErr := os.ReadFile("ro.zip"); readErr != nil || !bytes.Equal(got, archive) ||
		info.Mode().Perm() != 0o444 || !info.ModTime().Equal(when) || len(left) != 2 {
		t.Errorf("ro.zip is %d bytes, %v of %v, %v, among %d entries; want it as it was, with d alone beside it",
			len(got), info.Mode().Perm(), info.ModTime().UTC(), readErr, len(left))
	}
}
