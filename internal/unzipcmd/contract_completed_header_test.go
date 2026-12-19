package unzipcmd_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// TestContractAHeaderAnEndRecordCompletes: a file cut 24 bytes into its last
// header, with an end record after the cut, has a whole header there: its
// size is the record's signature, it has no name, the record's count is
// the length of a comment the file does not have, and its member is at
// offset 0, where the first member is, whose local header gives its own
// size and CRC. It is worked on as the header of a
// member with no name that the file ends in the comment of: listed and
// tested under no name, after the line for the name its local header has,
// piped as the first member's data, and not extracted, in the words for a
// member with no name. The members before it are worked on, no file is
// written but theirs, and the status is 51. Info-ZIP works on it under
// the name of the member before, and writes over that member's file.
func TestContractAHeaderAnEndRecordCompletes(t *testing.T) {
	t.Parallel()

	const (
		ghost = "101010256  "
		blank = "    testing:                          OK\n"
	)

	other := misnamed("", "m0.txt")

	dir := t.TempDir()
	sound := buildRaw(t, filepath.Join(dir, "sound.zip"),
		raw{stored("m0.txt", "zero\n"), "zero\n"},
		raw{stored("m1.txt", "one.\n"), "one.\n"},
		raw{stored("m2.txt", "two.\n"), "two.\n"})
	archive := filepath.Join(dir, "completed.zip")

	if err := os.WriteFile(archive, endedAt(24)([]byte(readFile(t, sound))), 0o644); err != nil {
		t.Fatal(err)
	}

	listed := strings.SplitAfter(mustRun(t, "-qql", sound), "\n")

	status, stdout, stderr := run(t, "-qql", archive)
	if last, found := strings.CutPrefix(
		stdout,
		listed[0]+listed[1]+ghost,
	); status != unzipcmd.ExitEnd || stderr != "" ||
		!found || !strings.HasSuffix(last, "   \n") ||
		strings.Count(last, "\n") != 1 {
		t.Errorf("unzip -qql: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	tested := strings.SplitAfter(mustRun(t, "-t", sound), "\n")

	status, stdout, stderr = run(t, "-t", archive)
	if want := "Archive:  " + archive + "\n" + tested[1] + tested[2] + other + blank +
		"At least one error was detected in " + archive + ".\n"; status != unzipcmd.ExitEnd || stdout != want || stderr != "" {
		t.Errorf("unzip -t: exit %d\nstdout %q\nstderr %q\nwant %q", status, stdout, stderr, want)
	}

	status, stdout, stderr = run(t, "-p", archive)
	if status != unzipcmd.ExitEnd || stdout != "zero\none.\nzero\n" || stderr != other {
		t.Errorf("unzip -p: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	out := filepath.Join(dir, "out")

	status, _, stderr = run(t, "-q", archive, "-d", out)
	if status != unzipcmd.ExitEnd || stderr != other+noName ||
		!slices.Equal(under(t, out), []string{"m0.txt", "m1.txt"}) ||
		readFile(t, filepath.Join(out, "m0.txt")) != "zero\n" || readFile(t, filepath.Join(out, "m1.txt")) != "one.\n" {
		t.Errorf("unzip -q -d: exit %d\nstderr %q\ncreated %q", status, stderr, under(t, out))
	}
}
