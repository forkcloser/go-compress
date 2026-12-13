package unzipcmd_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// TestContractLinkTargetTooLong: a symbolic link whose target is longer
// than a system takes is an error, status 2: no link is made, the file that
// stood for it is gone, and the entries around it are extracted.
func TestContractLinkTargetTooLong(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("what Windows says of a link it does not make depends on the account")
	}

	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	archive := build(t, filepath.Join(dir, "a.zip"),
		member{name: "before.txt", data: "b\n"},
		member{name: "long", link: strings.Repeat("x", 70*1024)},
		member{name: "after.txt", data: "a\n"},
	)

	said := out + "/long:  cannot create symbolic link: "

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
