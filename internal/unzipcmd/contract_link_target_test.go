package unzipcmd_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// overlongLink is an archive of a symbolic link whose target is longer than a
// system takes, between two files.
func overlongLink(t *testing.T, dir string) string {
	t.Helper()

	return build(t, filepath.Join(dir, "a.zip"),
		member{name: "before.txt", data: "b\n"},
		member{name: "long", link: strings.Repeat("x", 70*1024)},
		member{name: "after.txt", data: "a\n"},
	)
}

// TestContractLinkTargetTooLong: a symbolic link whose target is longer
// than a system takes is an error, status 2, said in Info-ZIP's words with
// the system's reason: no link is made, the file that stood for it is
// gone, and the entries around it are extracted.
func TestContractLinkTargetTooLong(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("what Windows says of a link it does not make depends on the account")
	}

	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	archive := overlongLink(t, dir)

	said := "symlink error: "

	status, _, stderr := run(t, "-q", archive, "-d", out)
	if status != unzipcmd.ExitError || !strings.HasPrefix(stderr, said) || strings.Count(stderr, "\n") != 1 {
		t.Errorf("exit %d, stderr %q, want %d and one line that begins %q", status, stderr, unzipcmd.ExitError, said)
	}

	if _, err := os.Lstat(filepath.Join(out, "long")); err == nil {
		t.Error("something is left at the link's name")
	}

	before, after := readFile(t, filepath.Join(out, "before.txt")), readFile(t, filepath.Join(out, "after.txt"))
	if got := before + after; got != "b\na\n" {
		t.Errorf("the entries around it hold %q", got)
	}
}

// TestContractLinkTargetTooLongAsInfoZIP: Info-ZIP says the same line of
// the link the system refuses. Its status is not compared: its source
// leaves the status as it was, and this command ends 2 for a link it did
// not make.
func TestContractLinkTargetTooLongAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	archive := overlongLink(t, dir)

	_, _, want := theirs(t, "-q", archive, "-d", filepath.Join(dir, "theirs"))

	if _, _, stderr := run(t, "-q", archive, "-d", filepath.Join(dir, "ours")); stderr != want {
		t.Errorf("stderr %q; Info-ZIP's %q", stderr, want)
	}
}
