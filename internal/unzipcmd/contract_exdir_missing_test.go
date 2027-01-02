package unzipcmd_test

import (
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// noExdir is Info-ZIP's line for a -d left without its directory.
const noExdir = "error:  must specify directory to which to extract with -d option\n"

// withoutExdir are command lines whose -d has no directory: the last word,
// before the archive's name or after it, and before the archive's name a
// word that begins with "-" where the directory would be. The reading ends
// there: a letter refused before it, and whatever follows, change nothing.
func withoutExdir(archive string) [][]string {
	return [][]string{
		{"-d"},
		{"-q", "-d"},
		{"-qd"},
		{"-Y", "-d"},
		{"-Yd"},
		{"-d", "-q", archive},
		{"-d", "-x", archive},
		{"-d", "-", archive},
		{"-d", "-Y", archive},
		{"-d", "-t", archive},
		{archive, "-d"},
		{"-l", archive, "-d"},
		{archive, "x", "-d"},
		{archive, "-x", "y", "-d"},
	}
}

// underTest are such lines with -t read before the -d: the one line goes
// where a test says everything.
func underTest(archive string) [][]string {
	return [][]string{
		{"-t", "-d"},
		{"-td"},
		{"-t", "-d", "-q", archive},
		{"-t", archive, "-d"},
	}
}

// TestContractExdirWithoutADirectory: a -d left without its directory is
// status 10 and one line, Info-ZIP's, with no usage after it: on standard
// error, and on standard output once -t was read. Nothing is extracted.
// After the archive's name a word that begins with "-" is the directory,
// as any word there is; and a letter refused before the archive's name
// still gets the usage when the -d comes after it.
func TestContractExdirWithoutADirectory(t *testing.T) {
	t.Parallel()

	archive := pair(t)

	for _, args := range withoutExdir(archive) {
		status, stdout, stderr := run(t, args...)
		if status != unzipcmd.ExitUsage || stdout != "" || stderr != noExdir {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q", args, status, stdout, stderr)
		}
	}

	for _, args := range underTest(archive) {
		status, stdout, stderr := run(t, args...)
		if status != unzipcmd.ExitUsage || stdout != noExdir || stderr != "" {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q", args, status, stdout, stderr)
		}
	}

	status, stdout, stderr := run(t, "-l", archive, "-d", "-x")
	if status != unzipcmd.ExitOK || stderr != ignored || !strings.Contains(stdout, "2 files") {
		t.Errorf("a directory named -x after the archive: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	status, stdout, stderr = run(t, "-Y", archive, "-d")
	if first, _, _ := strings.Cut(stderr, "\n"); status != unzipcmd.ExitUsage || stdout != "" ||
		first != "unzip:  invalid option -- 'Y'" || !strings.Contains(stderr, "Usage: unzip") {
		t.Errorf("a letter refused before the archive: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// TestContractExdirWithoutADirectoryAsInfoZIP: Info-ZIP ends each of these
// lines with the same status and the same two streams.
func TestContractExdirWithoutADirectoryAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive := pair(t)

	lines := append(withoutExdir(archive), underTest(archive)...)
	lines = append(lines, []string{"-l", archive, "-d", "-x"})

	for _, args := range lines {
		wantStatus, wantStdout, wantStderr := theirs(t, args...)
		wantStdout = monthFirst(wantStdout)

		status, stdout, stderr := run(t, args...)
		if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				args, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}
	}
}
