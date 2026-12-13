package unzipcmd_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// ignored is Info-ZIP's line for a -d given to a run that extracts nothing.
const ignored = "caution:  not extracting; -d ignored\n"

// notExtracting are runs that extract nothing, each without -d: of the
// archive, of a pattern that matches none of its members, and of an archive
// that is not there.
func notExtracting(archive string) [][]string {
	missing := filepath.Join(filepath.Dir(archive), "no-such-archive")

	var runs [][]string

	for _, mode := range []string{"-l", "-t", "-p", "-lq", "-tq", "-pq", "-lt", "-lp", "-lno", "-tno", "-pno"} {
		runs = append(runs, []string{mode, archive}, []string{mode, archive, "no-such-member"}, []string{mode, missing})
	}

	return runs
}

// withExdir is the run with -d given each way: after the archive, before
// it, and with the directory in the option's own word.
func withExdir(args []string, dir string) [][]string {
	return [][]string{
		slices.Concat(args, []string{"-d", dir}),
		slices.Concat(args[:1], []string{"-d", dir}, args[1:]),
		slices.Concat(args, []string{"-d" + dir}),
	}
}

// TestContractExdirIgnored: a -d given with -l, -t or -p changes nothing but
// a caution, Info-ZIP's, written before the archive is looked for and after
// the one about -n and -o: on standard error, and on standard output under
// -t, which has one stream. The directory is not made. An extraction takes
// its -d and says nothing of it; so does a command line without an archive.
func TestContractExdirIgnored(t *testing.T) {
	t.Parallel()

	const both = "caution:  both -n and -o specified; ignoring -o\n"

	archive := pair(t)
	dir := filepath.Join(t.TempDir(), "into")

	for _, args := range notExtracting(archive) {
		wantStatus, wantStdout, wantStderr := run(t, args...)

		// Where the caution lands: at the head of the stream the run's
		// diagnostics go to, behind the caution about -n and -o.
		into := &wantStderr
		if strings.Contains(args[0], "t") {
			into = &wantStdout
		}

		if rest, found := strings.CutPrefix(*into, both); found {
			*into = both + ignored + rest
		} else {
			*into = ignored + *into
		}

		for _, given := range withExdir(args, dir) {
			status, stdout, stderr := run(t, given...)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nwant exit %d\nstdout %q\nstderr %q",
					given, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}

	if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the directory given to -d: %v", err)
	}

	for _, mode := range []string{"-l", "-t", "-p"} {
		wantStatus, wantStdout, wantStderr := run(t, mode)

		if status, stdout, stderr := run(t, mode, "-d", dir); status != wantStatus || stdout != wantStdout ||
			stderr != wantStderr || status != unzipcmd.ExitUsage {
			t.Errorf("unzip %s -d dir: exit %d\nstdout %q\nstderr %q", mode, status, stdout, stderr)
		}
	}

	if status, _, stderr := run(t, "-q", archive, "-d", dir); status != unzipcmd.ExitOK || stderr != "" {
		t.Errorf("unzip -q archive -d dir: exit %d, stderr %q", status, stderr)
	}

	if got := readFile(t, filepath.Join(dir, "x")); got != "1" {
		t.Errorf("extracted under -d: %q", got)
	}
}

// TestContractExdirIgnoredAsInfoZIP: the same runs give Info-ZIP's status,
// standard output and standard error, but for an archive that is not there
// under -p: Info-ZIP ends 9 on it without a word, and this command says
// which archive.
func TestContractExdirIgnoredAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive := pair(t)
	dir := filepath.Join(t.TempDir(), "into")

	for _, args := range notExtracting(archive) {
		for _, given := range withExdir(args, dir) {
			wantStatus, wantStdout, wantStderr := theirs(t, given...)

			if missing := args[1]; missing != archive && strings.Contains(args[0], "p") {
				wantStderr += fmt.Sprintf("unzip:  cannot find or open %[1]s, %[1]s.zip or %[1]s.ZIP.\n", missing)
			}

			// A listing's dates are in the order this command writes them.
			wantStdout = monthFirst(wantStdout)

			status, stdout, stderr := run(t, given...)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					given, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}
