package unzipcmd_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// dotted is a member's name whose last part is "." or "..", the option it
// is extracted with, the name it is created under and what then stands in
// the directory.
type dotted struct {
	name, option, created string
	stands                []string
}

// dotteds is such a name for each way one comes about: alone, after a
// directory, after a part that is no directory, once a byte that does not
// print is out of it, and under -j, which leaves the last part alone.
func dotteds() []dotted {
	return []dotted{
		{".", "-o", "_", []string{"_"}},
		{"..", "-o", "__", []string{"__"}},
		{"a/.", "-o", "a/_", []string{"a/", "a/_"}},
		{"a/..", "-o", "a/__", []string{"a/", "a/__"}},
		{"c/./.", "-o", "c/_", []string{"c/", "c/_"}},
		{".\x05", "-o", "_", []string{"_"}},
		{"e/.\x05.", "-o", "e/__", []string{"e/", "e/__"}},
		{"a/.", "-oj", "_", []string{"_"}},
		{"a/..", "-oj", "__", []string{"__"}},
	}
}

// TestContractALastPartOfDotsIsCreatedUnderAnotherName: a member whose
// name, or the last part of it, is "." or ".." is created as "_" or "__",
// as Info-ZIP creates it, named so on its line, and the run ends 0. A ".."
// was dropped with the warning for one before a slash, so that "a/.." was
// written as the file "a"; a "." was not extracted, without a word or as
// what could not be deleted.
func TestContractALastPartOfDotsIsCreatedUnderAnotherName(t *testing.T) {
	t.Parallel()

	for _, test := range dotteds() {
		t.Run(fmt.Sprintf("%q %s", test.name, test.option), func(t *testing.T) {
			t.Parallel()

			archive, out := one(t, test.name)
			lines := "Archive:  " + archive + "\n" +
				fmt.Sprintf("%11s: %-22s  \n", "extracting", out+"/"+test.created)

			status, stdout, stderr := run(t, test.option, archive, "-d", out)
			if status != unzipcmd.ExitOK || stdout != lines || stderr != "" ||
				!slices.Equal(under(t, out), test.stands) {
				t.Errorf("exit %d\nstdout %q\nstderr %q\ncreated %q\nwant stdout %q\ncreated %q",
					status, stdout, stderr, under(t, out), lines, test.stands)
			}
		})
	}
}

// TestContractADotDotBeforeASlashIsStillSkipped: only the last part is
// created under another name. A ".." a slash follows is skipped with the
// warning, and the run ends 1.
func TestContractADotDotBeforeASlashIsStillSkipped(t *testing.T) {
	t.Parallel()

	archive, out := one(t, "b/../..")

	status, stdout, stderr := run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitWarning || !strings.Contains(stdout, out+"/b/__ ") ||
		!strings.Contains(stdout, "warning:  skipped \"../\" path component(s) in b/../..\n") || stderr != "" ||
		!slices.Equal(under(t, out), []string{"b/", "b/__"}) {
		t.Errorf("exit %d\nstdout %q\nstderr %q\ncreated %q", status, stdout, stderr, under(t, out))
	}
}

// TestContractALastPartOfDotsAsInfoZIP: Info-ZIP writes the same lines and
// creates the same files, with the same status.
func TestContractALastPartOfDotsAsInfoZIP(t *testing.T) {
	t.Parallel()

	for _, test := range dotteds() {
		t.Run(fmt.Sprintf("%q %s", test.name, test.option), func(t *testing.T) {
			t.Parallel()

			archive, out := one(t, test.name)
			theirOut := filepath.Join(filepath.Dir(out), "theirs")

			wantStatus, wantStdout, wantStderr := theirs(t, test.option, archive, "-d", theirOut)

			status, stdout, stderr := run(t, test.option, archive, "-d", out)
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
}
