package unzipcmd_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// quieter are the ways to ask for more quiet than one -q gives: the letter
// twice or more, in one word or several, around the mode's own.
func quieter(mode string) [][]string {
	return [][]string{
		{"-" + mode + "qq"},
		{"-qq" + mode},
		{"-q", "-q" + mode},
		{"-q" + mode, "-q"},
		{"-" + mode + "qqq"},
	}
}

// quieted are archives to test: a pair of files, the same with one of them
// damaged, and the two of unreadable.
func quieted(t *testing.T) []string {
	t.Helper()

	dir := t.TempDir()
	zone := time.Local //nolint:gosmopolitan // the DOS fields are local time
	when := time.Date(2024, time.May, 6, 7, 8, 10, 0, zone)

	damaged := build(t, filepath.Join(dir, "damaged.zip"),
		member{name: "x", data: "1", dosOnly: true, when: when, store: true, badCRC: true},
		member{name: "y", data: "2", dosOnly: true, when: when})
	method, encrypted := unreadable(t, dir)

	return []string{pair(t), damaged, method, encrypted}
}

// tested are the runs of a test over them: each archive whole, and the
// first with patterns that match, that do not, and that an exclude leaves
// nothing of.
func tested(archives []string) [][]string {
	good := archives[0]
	runs := [][]string{{good, "x"}, {good, "x", "nomatch"}, {good, "nomatch"}, {good, "x", "-x", "x"}}

	for _, archive := range archives {
		runs = append(runs, []string{archive})
	}

	return runs
}

// TestContractQuieterTest: a test asked to be quieter says what is wrong
// with an entry or a pattern and nothing else: no line for a sound entry,
// as under one -q, and no summary, which one -q keeps. The status is the
// one -q ends with.
func TestContractQuieterTest(t *testing.T) {
	t.Parallel()

	archives := quieted(t)

	for _, rest := range tested(archives) {
		wantStatus, once, _ := run(t, slices.Concat([]string{"-tq"}, rest)...)

		// One -q ends on the summary: one line, or two when an entry was
		// skipped for its method.
		lines := strings.SplitAfter(once, "\n")
		summary := 2

		if strings.Contains(once, "skipped because of unsupported") {
			summary++
		}

		want := strings.Join(lines[:len(lines)-summary], "")

		for _, options := range quieter("t") {
			status, stdout, stderr := run(t, slices.Concat(options, rest)...)
			if status != wantStatus || stdout != want || stderr != "" {
				t.Errorf("unzip %v %v: exit %d\nstdout %q\nstderr %q\nwant exit %d\nstdout %q",
					options, rest[1:], status, stdout, stderr, wantStatus, want)
			}
		}
	}

	if status, stdout, _ := run(t, "-tqq", archives[0]); status != unzipcmd.ExitOK || stdout != "" {
		t.Errorf("unzip -tqq of a sound archive: exit %d\nstdout %q", status, stdout)
	}
}

// TestContractQuieterListing: a listing asked to be quieter is the
// entries' lines alone, without the heading and the totals that one -q
// keeps. The status is the one -q ends with.
func TestContractQuieterListing(t *testing.T) {
	t.Parallel()

	good := pair(t)

	for _, rest := range [][]string{{good}, {good, "x"}, {good, "nomatch"}} {
		wantStatus, once, _ := run(t, slices.Concat([]string{"-lq"}, rest)...)

		lines := strings.SplitAfter(once, "\n")
		want := strings.Join(lines[2:len(lines)-3], "")

		for _, options := range quieter("l") {
			status, stdout, stderr := run(t, slices.Concat(options, rest)...)
			if status != wantStatus || stdout != want || stderr != "" {
				t.Errorf("unzip %v %v: exit %d\nstdout %q\nstderr %q\nwant exit %d\nstdout %q",
					options, rest[1:], status, stdout, stderr, wantStatus, want)
			}
		}
	}

	if _, stdout, _ := run(t, "-lqq", good); strings.Count(stdout, "\n") != 2 || !strings.HasSuffix(stdout, "   y\n") {
		t.Errorf("unzip -lqq of two entries:\nstdout %q", stdout)
	}
}

// TestContractQuieterAsInfoZIP: Info-ZIP ends a quieter test and a quieter
// listing with the same status and the same two streams.
func TestContractQuieterAsInfoZIP(t *testing.T) {
	t.Parallel()

	archives := quieted(t)
	good := archives[0]
	listings := [][]string{{good}, {good, "x"}, {good, "nomatch"}}

	for mode, runs := range map[string][][]string{"t": tested(archives), "l": listings} {
		for _, rest := range runs {
			for _, options := range quieter(mode) {
				args := slices.Concat(options, rest)

				wantStatus, wantStdout, wantStderr := theirs(t, args...)
				wantStdout = monthFirst(wantStdout)

				status, stdout, stderr := run(t, args...)
				if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
					t.Errorf("unzip %v %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
						options, rest[1:], status, stdout, stderr, wantStatus, wantStdout, wantStderr)
				}
			}
		}
	}
}
