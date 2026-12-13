package unzipcmd_test

import (
	"path/filepath"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// emptyRun is one thing asked of an archive without a member, and what is
// then written where.
type emptyRun struct {
	args           []string
	stdout, stderr string
}

// emptyRuns is each thing asked of the archive, an extraction with -d and a
// directory to extract to: the line that names the archive comes first
// unless -q or -p drops it, and the warning goes to standard error, under
// -t to standard output.
func emptyRuns(archive, out string) []emptyRun {
	named, warning := "Archive:  "+archive+"\n", "warning ["+archive+"]:  zipfile is empty\n"

	return []emptyRun{
		{[]string{archive, "-d", out}, named, warning},
		{[]string{"-q", archive, "-d", out}, "", warning},
		{[]string{archive, "member", "-d", out}, named, warning},
		{[]string{archive, "-x", "member", "-d", out}, named, warning},
		{[]string{"-l", archive}, named, warning},
		{[]string{"-ql", archive}, "", warning},
		{[]string{"-l", archive, "member"}, named, warning},
		{[]string{"-p", archive}, "", warning},
		{[]string{"-t", archive}, named + warning, ""},
		{[]string{"-qt", archive}, warning, ""},
		{[]string{"-t", archive, "member"}, named + warning, ""},
		{[]string{"-lt", archive}, named + warning, ""},
	}
}

// TestContractEmptyArchive: an archive without a member is a warning in
// Info-ZIP's words and status 1, whatever is asked of it, a member named or
// not: nothing is listed, tested or said to be without error.
func TestContractEmptyArchive(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	archive := build(t, filepath.Join(dir, "empty.zip"))

	for _, tc := range emptyRuns(archive, filepath.Join(dir, "out")) {
		status, stdout, stderr := run(t, tc.args...)
		if status != unzipcmd.ExitWarning || stdout != tc.stdout || stderr != tc.stderr {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q", tc.args, status, stdout, stderr)
		}
	}

	// Found without its suffix, it is named with it.
	status, stdout, stderr := run(t, "-q", filepath.Join(dir, "empty"))
	if status != unzipcmd.ExitWarning || stdout != "" || stderr != "warning ["+archive+"]:  zipfile is empty\n" {
		t.Errorf("unzip -q empty: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// TestContractEmptyArchiveAsInfoZIP: the same runs end with Info-ZIP's
// status, standard output and standard error.
func TestContractEmptyArchiveAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	archive := build(t, filepath.Join(dir, "empty.zip"))

	for _, tc := range emptyRuns(archive, filepath.Join(dir, "out")) {
		wantStatus, wantStdout, wantStderr := theirs(t, tc.args...)

		status, stdout, stderr := run(t, tc.args...)
		if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				tc.args, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}
	}
}
