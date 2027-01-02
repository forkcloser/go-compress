package unzipcmd_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// twoExdirs is Info-ZIP's line for a second -d among the options.
const twoExdirs = "error:  -d option used more than once (only one exdir allowed)\n"

// exdirTwice are command lines with a second -d before the archive's name,
// each way a -d is written. It is the second one that is refused, with or
// without a directory of its own; a letter refused before it, and whatever
// follows, change nothing.
func exdirTwice(archive, one, two string) [][]string {
	return [][]string{
		{"-d", one, "-d", two, archive},
		{"-d" + one, "-d" + two, archive},
		{"-d", one, "-qd" + two, archive},
		{"-d", one, "-d", two},
		{"-d", one, "-d"},
		{"-Y", "-d", one, "-d", two, archive},
		{"-d", one, "-Yd" + two, archive},
		{"-d", one, "-d", two, "-t", archive},
	}
}

// TestContractExdirGivenTwice: a second -d among the options is status 10
// and one line, Info-ZIP's, with no usage after it: on standard error, and
// on standard output once -t was read. Neither directory is made. After the
// archive's name a -d that follows one given before it is a member's name.
func TestContractExdirGivenTwice(t *testing.T) {
	t.Parallel()

	archive := pair(t)
	dir := t.TempDir()
	one, two := filepath.Join(dir, "one"), filepath.Join(dir, "two")

	for _, args := range exdirTwice(archive, one, two) {
		status, stdout, stderr := run(t, args...)
		if status != unzipcmd.ExitUsage || stdout != "" || stderr != twoExdirs {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q", args, status, stdout, stderr)
		}
	}

	status, stdout, stderr := run(t, "-t", "-d", one, "-d", two, archive)
	if status != unzipcmd.ExitUsage || stdout != twoExdirs || stderr != "" {
		t.Errorf("under -t: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	status, stdout, stderr = run(t, "-q", "-d", one, archive, "x", "-d", two)
	if status != unzipcmd.ExitNoMatch || stdout != "" ||
		stderr != "caution: filename not matched:  -d\ncaution: filename not matched:  "+two+"\n" {
		t.Errorf("a -d after the archive: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	if content := readFile(t, filepath.Join(one, "x")); content != "1" {
		t.Errorf("x under the first directory holds %q", content)
	}

	if _, err := os.Stat(two); err == nil {
		t.Errorf("%s was made", two)
	}
}

// TestContractExdirGivenTwiceAsInfoZIP: Info-ZIP ends each of these lines
// with the same status and the same two streams.
func TestContractExdirGivenTwiceAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive := pair(t)
	dir := t.TempDir()
	one, two := filepath.Join(dir, "one"), filepath.Join(dir, "two")

	lines := append(exdirTwice(archive, one, two),
		[]string{"-t", "-d", one, "-d", two, archive},
		[]string{"-q", "-d", filepath.Join(dir, "theirs"), archive, "x", "-d", two})

	for index, args := range lines {
		wantStatus, wantStdout, wantStderr := theirs(t, args...)

		// The last line extracts: ours goes to a directory of its own.
		if index == len(lines)-1 {
			args[2] = filepath.Join(dir, "ours")
		}

		status, stdout, stderr := run(t, args...)
		if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				args, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}
	}
}
