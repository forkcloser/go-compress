package unzipcmd_test

import (
	"os"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// TestContractExdirEmpty: a -d whose directory is the empty word is a -d
// without its directory: status 10 and the one line, wherever it stands,
// and nothing lands in the current directory, which is where an empty
// directory's name leads. It is what an unset variable leaves of
// -d "$dir".
func TestContractExdirEmpty(t *testing.T) {
	archive := pair(t)
	here := t.TempDir()

	t.Chdir(here)

	for _, args := range [][]string{
		{"-d", "", archive},
		{"-qd", "", archive},
		{archive, "-d", ""},
		{archive, "x", "-d", ""},
		{archive, "-x", "y", "-d", ""},
		{"-d", "", "-d", "two", archive},
		{"-d", "", archive, "-d", "two"},
		{archive, "-d", "", "-d", "two"},
	} {
		status, stdout, stderr := run(t, args...)
		if status != unzipcmd.ExitUsage || stdout != "" || stderr != noExdir {
			t.Errorf("unzip %q: exit %d\nstdout %q\nstderr %q", args, status, stdout, stderr)
		}
	}

	left, err := os.ReadDir(here)
	if err != nil {
		t.Fatal(err)
	}

	if len(left) != 0 {
		t.Errorf("%d names in the current directory, the first %s", len(left), left[0].Name())
	}
}
