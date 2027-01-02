package unzipcmd_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// fiveEntries is an archive of three files, a directory and a file in it.
func fiveEntries(t *testing.T) string {
	t.Helper()

	zone := time.Local //nolint:gosmopolitan // the DOS fields are local time
	when := time.Date(2024, time.May, 6, 7, 8, 10, 0, zone)
	file := func(name string) member { return member{name: name, data: name, dosOnly: true, when: when} }

	return build(t, filepath.Join(t.TempDir(), "trio.zip"),
		file("f"), file("g"), file("h"), member{name: "d/", dosOnly: true, when: when}, file("d/i"))
}

// testedCounts are runs of a test given a pattern or an exclude, and how many
// entries each tests: the count is of what was tested, whatever the
// patterns were, all of the archive included.
func testedCounts() map[string]int {
	return map[string]int{
		"f":      1,
		"f g":    2,
		"*":      5,
		"? d/*":  5,
		"d/*":    2,
		"d/":     1,
		"-x g":   4,
		"-x d/*": 3,
		"* -x f": 4,
	}
}

// TestContractTestCountsWhatItWasAskedFor: a test given a pattern or an
// exclude ends on the number of files it tested, "No errors detected in
// ARCHIVE for the N files tested.", as Info-ZIP's does; only a test of the
// whole archive, asked for nothing in particular, ends on "No errors
// detected in compressed data of ARCHIVE.". One -q keeps either line and
// two drop it.
func TestContractTestCountsWhatItWasAskedFor(t *testing.T) {
	t.Parallel()

	archive := fiveEntries(t)
	whole := "No errors detected in compressed data of " + archive + ".\n"

	if stdout := mustRun(t, "-t", archive); !strings.HasSuffix(stdout, whole) {
		t.Errorf("unzip -t ended on %q, want %q", stdout, whole)
	}

	if stdout := mustRun(t, "-tq", archive); stdout != whole {
		t.Errorf("unzip -tq wrote %q, want %q", stdout, whole)
	}

	for asked, count := range testedCounts() {
		args := append([]string{"-t", archive}, strings.Fields(asked)...)

		files := "files"
		if count == 1 {
			files = "file"
		}

		want := fmt.Sprintf("No errors detected in %s for the %d %s tested.\n", archive, count, files)

		stdout := mustRun(t, args...)
		if !strings.HasSuffix(stdout, want) || strings.Count(stdout, "testing: ") != count {
			t.Errorf("unzip %v wrote %q, want %d entries tested and %q", args, stdout, count, want)
		}

		args[0] = "-tq"
		if stdout := mustRun(t, args...); stdout != want {
			t.Errorf("unzip %v wrote %q, want %q", args, stdout, want)
		}

		args[0] = "-tqq"
		if stdout := mustRun(t, args...); stdout != "" {
			t.Errorf("unzip %v wrote %q, want nothing", args, stdout)
		}
	}
}

// TestContractInteropTestCount: Info-ZIP's unzip writes the same, to the
// byte, for each of those runs.
func TestContractInteropTestCount(t *testing.T) {
	t.Parallel()

	archive := fiveEntries(t)
	asked := []string{""}

	for patterns := range testedCounts() {
		asked = append(asked, patterns)
	}

	for _, patterns := range asked {
		for _, mode := range []string{"-t", "-tq", "-tqq"} {
			args := append([]string{mode, archive}, strings.Fields(patterns)...)

			status, stdout, stderr := run(t, args...)
			theirStatus, theirStdout, theirStderr := theirs(t, args...)

			if status != theirStatus || stdout != theirStdout || stderr != theirStderr {
				t.Errorf("unzip %v: exit %d, %q, %q; Info-ZIP's exit %d, %q, %q",
					args, status, stdout, stderr, theirStatus, theirStdout, theirStderr)
			}

			if status != unzipcmd.ExitOK {
				t.Errorf("unzip %v: exit %d", args, status)
			}
		}
	}
}
