package unzipcmd_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// skipping is the warning for a ".." before a slash in that name.
func skipping(name string) string {
	return "warning:  skipped \"../\" path component(s) in " + name + "\n"
}

// TestContractASkippedDotDotIsSaidOnStandardOutput: the warning for a ".."
// that is skipped is written on standard output before the entry's line,
// as Info-ZIP writes it, and the run ends 1. It was written on standard
// error.
func TestContractASkippedDotDotIsSaidOnStandardOutput(t *testing.T) {
	t.Parallel()

	archive, out := one(t, "a/../b")
	lines := "Archive:  " + archive + "\n" + skipping("a/../b") +
		fmt.Sprintf("%11s: %-22s  \n", "extracting", out+"/a/b")

	status, stdout, stderr := run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitWarning || stdout != lines || stderr != "" ||
		!slices.Equal(under(t, out), []string{"a/", "a/b"}) {
		t.Errorf("exit %d\nstdout %q\nstderr %q\ncreated %q\nwant stdout %q",
			status, stdout, stderr, under(t, out), lines)
	}
}

// TestContractASkippedDotDotIsNotSaidWhenQuiet: under -q the warning is
// neither written nor counted, as in Info-ZIP: the entry is created without
// the "..", nothing is said and the run ends 0. It was written, and the run
// ended 1.
func TestContractASkippedDotDotIsNotSaidWhenQuiet(t *testing.T) {
	t.Parallel()

	for _, option := range []string{"-oq", "-oqq"} {
		archive, out := one(t, "a/../b")

		status, stdout, stderr := run(t, option, archive, "-d", out)
		if status != unzipcmd.ExitOK || stdout != "" || stderr != "" ||
			!slices.Equal(under(t, out), []string{"a/", "a/b"}) {
			t.Errorf("unzip %s: exit %d, stdout %q, stderr %q, created %q",
				option, status, stdout, stderr, under(t, out))
		}
	}
}

// TestContractASkippedDotDotInANameThatBeginsWithASlash: the warning names
// the entry without the slashes its name begins with, which the warning
// before it is for: that one is on standard error, and is written and
// counted under -q. The warning named the entry with them.
func TestContractASkippedDotDotInANameThatBeginsWithASlash(t *testing.T) {
	t.Parallel()

	const stripped = "warning:  stripped absolute path spec from /a/../d\n"

	archive, out := one(t, "/a/../d")

	status, stdout, stderr := run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitWarning || !strings.Contains(stdout, "\n"+skipping("a/../d")) || stderr != stripped {
		t.Errorf("exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	status, stdout, stderr = run(t, "-oq", archive, "-d", out)
	if status != unzipcmd.ExitWarning || stdout != "" || stderr != stripped {
		t.Errorf("-q: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// skippeds is the members of an archive for each way a ".." is skipped:
// in the middle of a name, at its start, after a slash, twice, in a
// directory entry's, as a directory entry's whole name, before a last part
// that is one, in more than one member, in a name that then ends with
// nothing, and after a member that is an error, whose status stays.
func skippeds() map[string][]member {
	file := func(name string) member { return member{name: name, data: "data\n", store: true} }

	return map[string][]member{
		"mid":     {file("a/../b")},
		"lead":    {file("../c")},
		"abs":     {file("/a/../d")},
		"two":     {file("../../e"), file("ok")},
		"dir":     {{name: "f/../g/"}},
		"onlydir": {{name: "../"}},
		"last":    {file("h/../..")},
		"many":    {file("../k"), file("l/../m"), file("plain")},
		"deep":    {file("n/../o/p")},
		"version": {file("../;1")},
		"worse":   {file(";1"), file("q/../r")},
	}
}

// TestContractASkippedDotDotAsInfoZIP: Info-ZIP writes the same lines on
// each stream and creates the same files, with the same status, quiet or
// not, and under -j, where no ".." is looked at.
func TestContractASkippedDotDotAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, members := range skippeds() {
		for _, option := range []string{"-o", "-oq", "-oqq", "-oj", "-ojq"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				dir := t.TempDir()
				archive := build(t, filepath.Join(dir, "a.zip"), members...)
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
	}
}
