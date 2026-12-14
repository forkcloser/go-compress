package unzipcmd_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// moded is an archive of two entries whose mode says directory and whose
// names do not end with a slash, one with data and one empty, and a member
// that is sound; with the directory it is in.
func moded(t *testing.T) (archive, dir string) {
	t.Helper()

	dir = t.TempDir()
	archive = build(t, filepath.Join(dir, "a.zip"),
		member{name: "k", data: "data\n", mode: fs.ModeDir | 0o755, store: true},
		member{name: "sub/empty", mode: fs.ModeDir | 0o755, store: true},
		member{name: "after.txt", data: "after\n", store: true},
	)

	return archive, dir
}

// TestContractAnEntryIsADirectoryByItsNameAlone: an entry whose mode says
// directory and whose name does not end with a slash is a file, as it is to
// Info-ZIP: it is extracted with its data, under -j too, and written under
// -p. It was made a directory, and under -j and -p passed over, its data
// nowhere and nothing said, status 0.
func TestContractAnEntryIsADirectoryByItsNameAlone(t *testing.T) {
	t.Parallel()

	archive, dir := moded(t)
	out := filepath.Join(dir, "out")

	status, stdout, stderr := run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitOK || stderr != "" || !strings.Contains(stdout, " extracting: "+out+"/k ") ||
		!slices.Equal(under(t, out), []string{"after.txt", "k", "sub/", "sub/empty"}) ||
		readFile(t, filepath.Join(out, "k")) != "data\n" {
		t.Errorf("exit %d\nstdout %q\nstderr %q\ncreated %q", status, stdout, stderr, under(t, out))
	}

	if info, err := os.Lstat(filepath.Join(out, "sub", "empty")); err != nil || !info.Mode().IsRegular() ||
		info.Size() != 0 {
		t.Errorf("the empty entry: %v, %v", info, err)
	}

	out = filepath.Join(dir, "junked")

	status, _, stderr = run(t, "-oj", archive, "-d", out)
	if status != unzipcmd.ExitOK || stderr != "" || !slices.Equal(under(t, out), []string{"after.txt", "empty", "k"}) {
		t.Errorf("-j: exit %d, stderr %q, created %q", status, stderr, under(t, out))
	}

	status, stdout, stderr = run(t, "-p", archive)
	if status != unzipcmd.ExitOK || stdout != "data\nafter\n" || stderr != "" {
		t.Errorf("-p: exit %d, stdout %q, stderr %q", status, stdout, stderr)
	}
}

// TestContractAnEntryIsADirectoryByItsNameAloneAsInfoZIP: Info-ZIP writes
// the same lines and creates the same files, with the same status.
func TestContractAnEntryIsADirectoryByItsNameAloneAsInfoZIP(t *testing.T) {
	t.Parallel()

	for _, option := range []string{"-o", "-oj", "-oq"} {
		t.Run(option, func(t *testing.T) {
			t.Parallel()

			archive, dir := moded(t)
			out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

			wantStatus, wantStdout, wantStderr := theirs(t, option, archive, "-d", theirOut)
			wantStdout = asTheSource(t, wantStdout)

			status, stdout, stderr := run(t, option, archive, "-d", out)
			if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout ||
				stderr != wantStderr || !slices.Equal(under(t, out), under(t, theirOut)) {
				t.Errorf(
					"exit %d\nstdout %q\nstderr %q\ncreated %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q\ncreated %q",
					status,
					stdout,
					stderr,
					under(t, out),
					wantStatus,
					wantStdout,
					wantStderr,
					under(t, theirOut),
				)
			}
		})
	}

	for _, option := range []string{"-p", "-t", "-l"} {
		t.Run(option, func(t *testing.T) {
			t.Parallel()

			archive, _ := moded(t)

			wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

			status, stdout, stderr := run(t, option, archive)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		})
	}
}
