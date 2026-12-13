package unzipcmd_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// endingEarly are command lines that end before a member is read, given the
// archive and a file that is no archive: each says why on standard error
// under -l.
func endingEarly(archive, noArchive string) map[string][]string {
	return map[string][]string{
		"no archive named":       {},
		"an archive not there":   {filepath.Join(filepath.Dir(archive), "no-such-archive")},
		"a file that is none":    {noArchive},
		"an option not known":    {"-Y", archive},
		"one not known, then -d": {"-Yd", "into", archive},
		longOption:               {"--no-such", archive},
		"-d without a directory": {archive, "-d"},
	}
}

// longOption is the one line Info-ZIP does not refuse: it takes any long
// option for a call for help.
const longOption = "a long option not known"

func notAnArchive(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "none")
	if err := os.WriteFile(path, []byte("not an archive\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// TestContractATestSaysEverythingOnStandardOutput: under -t nothing goes to
// standard error. What -l writes there of a command line or an archive it
// cannot use, -t writes on standard output, in its place, wherever -t
// stands among the options; so with the caution about -n and -o.
func TestContractATestSaysEverythingOnStandardOutput(t *testing.T) {
	t.Parallel()

	archive, noArchive := pair(t), notAnArchive(t)

	for name, rest := range endingEarly(archive, noArchive) {
		wantStatus, listed, said := run(t, slices.Concat([]string{"-l"}, rest)...)
		if wantStatus == unzipcmd.ExitOK || said == "" {
			t.Fatalf("%s: unzip -l %v: exit %d, stderr %q", name, rest, wantStatus, said)
		}

		for _, args := range [][]string{
			slices.Concat([]string{"-t"}, rest),
			slices.Concat(rest, []string{"-t"}),
			slices.Concat([]string{"-lt"}, rest),
		} {
			// A -d that ends the line has to stay the last word.
			if name == "-d without a directory" && args[len(args)-1] == "-t" {
				continue
			}

			status, stdout, stderr := run(t, args...)
			if status != wantStatus || stderr != "" || stdout != listed+said {
				t.Errorf("%s: unzip %v: exit %d\nstdout %q\nstderr %q\nwant exit %d and on stdout %q",
					name, args, status, stdout, stderr, wantStatus, listed+said)
			}
		}
	}

	// A letter refused in the cluster that asks for the test.
	_, _, said := run(t, "-Yl", archive)

	for _, cluster := range []string{"-Yt", "-tY"} {
		status, stdout, stderr := run(t, cluster, archive)
		if status != unzipcmd.ExitUsage || stderr != "" || stdout != said || said == "" {
			t.Errorf("unzip %s: exit %d\nstdout %q\nstderr %q\nwant on stdout %q",
				cluster, status, stdout, stderr, said)
		}
	}

	// Of several things refused, the first is the one named, as before.
	for _, args := range [][]string{{"-l", "-Yd"}, {"-l", "-Y", "--no-such"}, {"-l", "-YZ"}, {"-t", "-Y", "-Z", archive}} {
		_, stdout, stderr := run(t, args...)
		if first, _, _ := strings.Cut(stdout+stderr, "\n"); first != "unzip:  invalid option -- 'Y'" {
			t.Errorf("unzip %v: first line %q", args, first)
		}
	}

	const caution = "caution:  both -n and -o specified; ignoring -o\n"

	_, report, _ := run(t, "-t", archive)

	if status, stdout, stderr := run(t, "-tno", archive); status != unzipcmd.ExitOK || stderr != "" ||
		stdout != caution+report {
		t.Errorf("unzip -tno: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	// Not a test, not on standard output.
	if _, stdout, stderr := run(t, "-lno", archive); stderr != caution || stdout == "" {
		t.Errorf("unzip -lno: stdout %q\nstderr %q", stdout, stderr)
	}
}

// TestContractATestSaysEverythingOnStandardOutputAsInfoZIP: Info-ZIP writes
// nothing on standard error under -t either, for the same command lines, and
// ends with the same status. Its words for a command line it refuses and
// for a file that is no archive are not this command's, and are not held
// here.
func TestContractATestSaysEverythingOnStandardOutputAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive, noArchive := pair(t), notAnArchive(t)

	for name, rest := range endingEarly(archive, noArchive) {
		if name == longOption {
			continue
		}

		args := slices.Concat([]string{"-t"}, rest)

		wantStatus, wantStdout, wantStderr := theirs(t, args...)
		if wantStderr != "" || wantStdout == "" {
			t.Errorf("%s: Info-ZIP's unzip %v: stdout %q\nstderr %q", name, args, wantStdout, wantStderr)
		}

		status, stdout, _ := run(t, args...)
		if status != wantStatus {
			t.Errorf("%s: unzip %v: exit %d; Info-ZIP: exit %d", name, args, status, wantStatus)
		}

		if name == "an archive not there" && stdout != wantStdout {
			t.Errorf("%s: unzip %v: stdout %q; Info-ZIP: %q", name, args, stdout, wantStdout)
		}
	}

	wantStatus, wantStdout, wantStderr := theirs(t, "-tno", archive)

	if status, stdout, stderr := run(t, "-tno", archive); status != wantStatus || stdout != wantStdout ||
		stderr != wantStderr {
		t.Errorf("unzip -tno: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
			status, stdout, stderr, wantStatus, wantStdout, wantStderr)
	}
}
