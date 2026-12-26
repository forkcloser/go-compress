package unzipcmd_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// idle is an archive of members and directory entries whose names have
// parts that are no directory, empty or ".", before a slash; with it, the
// name each is created under, and the directory to extract to.
func idle(t *testing.T) (archive string, names []string, out string) {
	t.Helper()

	dir := t.TempDir()
	archive = build(t, filepath.Join(dir, "a.zip"),
		member{name: "./x", data: "data\n", store: true},
		member{name: "a/./y", data: "data\n", store: true},
		member{name: "a//f", data: "data\n", store: true},
		member{name: ".//t", data: "data\n", store: true},
		member{name: "b/.//./c/z", data: "data\n", store: true},
		member{name: "d//e/"},
		member{name: "g/./"},
	)

	return archive, []string{"x", "a/y", "a/f", "t", "b/c/z", "d/e/", "g/"}, filepath.Join(dir, "out")
}

// TestContractPartsThatAreNoDirectoryAreNotInAName: a part of a name that
// is empty or "." before a slash is no directory, as in Info-ZIP: the entry
// is created, and named on its line, without it. The line named the entry
// as the archive has it, where the file created was the same.
func TestContractPartsThatAreNoDirectoryAreNotInAName(t *testing.T) {
	t.Parallel()

	archive, names, out := idle(t)

	lines := "Archive:  " + archive + "\n"

	for _, name := range names {
		if strings.HasSuffix(name, "/") {
			lines += fmt.Sprintf("%11s: %s\n", "creating", out+"/"+name)

			continue
		}

		lines += fmt.Sprintf("%11s: %-22s  \n", "extracting", out+"/"+name)
	}

	want := []string{"a/", "a/f", "a/y", "b/", "b/c/", "b/c/z", "d/", "d/e/", "g/", "t", "x"}

	status, stdout, stderr := run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitOK || stdout != lines || stderr != "" || !slices.Equal(under(t, out), want) {
		t.Errorf(
			"exit %d\nstdout %q\nstderr %q\ncreated %q\nwant stdout %q",
			status,
			stdout,
			stderr,
			under(t, out),
			lines,
		)
	}
}

// TestContractPartsThatAreNoDirectoryAsInfoZIP: Info-ZIP writes the same
// lines and creates the same files, with the same status.
func TestContractPartsThatAreNoDirectoryAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive, _, out := idle(t)
	theirOut := filepath.Join(filepath.Dir(out), "theirs")

	wantStatus, wantStdout, wantStderr := theirs(t, "-o", archive, "-d", theirOut)
	wantStdout = asTheSource(t, wantStdout)

	status, stdout, stderr := run(t, "-o", archive, "-d", out)
	if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout || stderr != wantStderr ||
		!slices.Equal(under(t, out), under(t, theirOut)) {
		t.Errorf("exit %d\nstdout %q\nstderr %q\ncreated %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q\ncreated %q",
			status, stdout, stderr, under(t, out), wantStatus, wantStdout, wantStderr, under(t, theirOut))
	}
}
