//go:build unix

package zipcmd_test

// Unix alone: the directories and the archive here are refused by their
// permission bits, and the words are the C library's.

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/forkcloser/go-compress/internal/zipcmd"
)

// TestContractArchiveTheSystemRefuses: an archive the system does not let
// zip open, or write beside, is not one whose structure is invalid. It is
// Info-ZIP's status 15, "Could not create output file" with the archive's
// name, after the system's reason on a line of its own that the error's
// line ends; an update that cannot create the file it is written to is
// status 10, "Temporary file failure" with that file's name. Nothing is
// written to standard output, and what was there is left as it was.
func TestContractArchiveTheSystemRefuses(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root is refused nothing")
	}

	dir, _ := tree(t)

	mustRun(t, "", "-q", "have.zip", "d/a.txt")

	archive, err := os.ReadFile("have.zip")
	if err != nil {
		t.Fatal(err)
	}

	for _, sub := range []string{"locked", "nowrite"} {
		if mkErr := os.Mkdir(sub, 0o755); mkErr != nil {
			t.Fatal(mkErr)
		}
	}

	writeFile(t, filepath.Join(dir, "nowrite", "have.zip"), string(archive))
	writeFile(t, filepath.Join(dir, "unreadable.zip"), string(archive))
	writeFile(t, filepath.Join(dir, "file"), "x")

	for name, mode := range map[string]os.FileMode{"locked": 0, "nowrite": 0o555, "unreadable.zip": 0} {
		if chErr := os.Chmod(name, mode); chErr != nil {
			t.Fatal(chErr)
		}
	}

	t.Cleanup(func() {
		_ = os.Chmod("locked", 0o755)
		_ = os.Chmod("nowrite", 0o755)
	})

	const denied = "zip I/O error: Permission denied"

	for _, row := range []struct {
		archive string
		status  int
		stderr  string
	}{
		{"locked/o.zip", zipcmd.ExitCreate, denied + "\nzip error: Could not create output file (locked/o.zip)\n"},
		{"unreadable.zip", zipcmd.ExitCreate, denied + "\nzip error: Could not create output file (unreadable.zip)\n"},
		{"nowrite/o.zip", zipcmd.ExitCreate, denied + "\nzip error: Could not create output file (nowrite/o.zip)\n"},
		{
			"missing/o.zip", zipcmd.ExitCreate,
			"zip I/O error: No such file or directory\nzip error: Could not create output file (missing/o.zip)\n",
		},
		{
			"file/o.zip", zipcmd.ExitCreate,
			"zip I/O error: Not a directory\nzip error: Could not create output file (file/o.zip)\n",
		},
		{"nowrite/have.zip", zipcmd.ExitTemp, denied + "\nzip error: Temporary file failure \\(nowrite/zi[0-9]+\\)\n"},
	} {
		status, stdout, stderr := run(t, "", row.archive, "d/sub/b.txt")

		said := stderr == row.stderr
		if row.status == zipcmd.ExitTemp {
			said = regexp.MustCompile("^" + row.stderr + "$").MatchString(stderr)
		}

		if status != row.status || stdout != "" || !said {
			t.Errorf("zip %s: exit %d, stdout %q, stderr %q; want %d and %q",
				row.archive, status, stdout, stderr, row.status, row.stderr)
		}
	}

	if chErr := os.Chmod("nowrite", 0o755); chErr != nil {
		t.Fatal(chErr)
	}

	left, err := os.ReadDir("nowrite")
	if err != nil {
		t.Fatal(err)
	}

	if got, readErr := os.ReadFile(filepath.Join("nowrite", "have.zip")); readErr != nil ||
		!bytes.Equal(got, archive) || len(left) != 1 {
		t.Errorf("nowrite holds %d entries and have.zip is %d bytes, %v; want the archive alone, as it was",
			len(left), len(got), readErr)
	}

	// What is no zip file keeps its own status and words, a directory too.
	writeFile(t, filepath.Join(dir, "junk.zip"), "not a zip file at all\n")

	if mkErr := os.Mkdir("dir.zip", 0o755); mkErr != nil {
		t.Fatal(mkErr)
	}

	for _, name := range []string{"junk.zip", "dir.zip"} {
		status, stdout, stderr := run(t, "", name, "d/sub/b.txt")
		if want := "\nzip error: Zip file structure invalid (" + name + ")\n"; status != zipcmd.ExitStructure ||
			stdout != "" || stderr != want {
			t.Errorf("zip %s: exit %d, stdout %q, stderr %q; want %d and %q",
				name, status, stdout, stderr, zipcmd.ExitStructure, want)
		}
	}
}
