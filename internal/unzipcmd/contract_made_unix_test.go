//go:build unix

package unzipcmd_test

// Unix alone: Windows has no umask to make a directory through.

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// TestContractDirectoriesMadeHere: the directory extracted into, and the
// parents of an entry that the archive has no entry for, are made as any
// directory is: with everything the umask lets through. Under a umask that
// leaves the group its write bit they have it, and are the ones the
// Info-ZIP unzip makes. Not in parallel: the umask is the whole program's.
//
//nolint:paralleltest // the umask it sets is the whole program's
func TestContractDirectoriesMadeHere(t *testing.T) {
	old := syscall.Umask(0o002)

	t.Cleanup(func() { syscall.Umask(old) })

	dir := t.TempDir()
	archive := buildRaw(t, filepath.Join(dir, "deep.zip"), raw{stored("a/b/c.txt", "c"), "c"})

	// made is the modes of the directory extracted into and of all in it.
	made := func(out string) map[string]fs.FileMode {
		found := perms(t, out)

		info, err := os.Stat(out)
		if err != nil {
			t.Fatal(err)
		}

		found["."] = info.Mode().Perm()

		return found
	}

	ours := filepath.Join(dir, "ours")
	mustRun(t, "-q", archive, "-d", ours)

	got := made(ours)

	want := map[string]fs.FileMode{".": 0o775, "a": 0o775, "a/b": 0o775, "a/b/c.txt": 0o644}
	for name, mode := range want {
		if got[name] != mode {
			t.Errorf("%s is %v under umask 002, want %v", name, got[name], mode)
		}
	}

	if len(got) != len(want) {
		t.Errorf("extracted %v", got)
	}

	// Last: where there is no Info-ZIP the test ends here.
	reference := filepath.Join(dir, "theirs")
	if status, _, stderr := theirs(t, "-q", archive, "-d", reference); status != 0 {
		t.Fatalf("Info-ZIP: exit %d\n%s", status, stderr)
	}

	for name, mode := range made(reference) {
		if got[name] != mode {
			t.Errorf("%s is %v under umask 002, Info-ZIP's is %v", name, got[name], mode)
		}
	}
}

// TestContractAFileLeftForAnUnknownMethodUnderAUmask: the empty file left
// for a member whose method only the local header names is made with
// everything the umask lets through of a file anyone reads and writes.
// Under a umask that leaves the group its write bit it has it, though the
// member's mode has not, and is the one the Info-ZIP unzip leaves. Not in
// parallel: the umask is the whole program's.
//
//nolint:paralleltest // the umask it sets is the whole program's
func TestContractAFileLeftForAnUnknownMethodUnderAUmask(t *testing.T) {
	old := syscall.Umask(0o002)

	t.Cleanup(func() { syscall.Umask(old) })

	archive, dir := leftUnread()["a file anyone runs"].archive(t)
	ours, reference := filepath.Join(dir, "ours"), filepath.Join(dir, "theirs")

	if status, _, stderr := run(t, "-o", archive, "-d", ours); status != unzipcmd.ExitWarning {
		t.Fatalf("exit %d\n%s", status, stderr)
	}

	got := perms(t, ours)["m"]
	if got != 0o664 {
		t.Errorf("left %v under umask 002, want %v", got, fs.FileMode(0o664))
	}

	// Last: where there is no Info-ZIP the test ends here.
	if status, _, stderr := theirs(t, "-o", archive, "-d", reference); status != unzipcmd.ExitWarning {
		t.Fatalf("Info-ZIP: exit %d\n%s", status, stderr)
	}

	if left := perms(t, reference)["m"]; got != left {
		t.Errorf("left %v under umask 002, Info-ZIP's is %v", got, left)
	}
}
