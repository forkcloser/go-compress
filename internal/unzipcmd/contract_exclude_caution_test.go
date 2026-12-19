package unzipcmd_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// notExcluded is Info-ZIP's line for an exclude that took no member.
func notExcluded(pattern string) string {
	return "caution: excluded filename not matched:  " + pattern + "\n"
}

// taken is what a run with excludes comes to: the excludes it is cautioned
// of, in order, and its status.
type taken struct {
	cautioned []string
	status    int
}

// excludeRuns are runs over an archive of the files x and y, with excludes
// that take nothing: one no member bears; one a member bears that was not
// asked for; one that comes after another that took its member already;
// and the same one given twice. The status is 11 when a member pattern
// matched nothing or nothing was left to work on, whatever the excludes.
func excludeRuns() map[string]taken {
	const none, nothing = unzipcmd.ExitOK, unzipcmd.ExitNoMatch

	return map[string]taken{
		"-x none":            {[]string{"none"}, none},
		"-x none more":       {[]string{"none", "more"}, none},
		"-x none none":       {[]string{"none", "none"}, none},
		"x -x y":             {[]string{"y"}, none},
		"-x x x*":            {[]string{"x*"}, none},
		"-x x* x":            {[]string{"x"}, none},
		"-x x none":          {[]string{"none"}, none},
		"x -x x none":        {[]string{"none"}, nothing},
		"nomatch -x none":    {[]string{"none"}, nothing},
		"-x x":               {nil, none},
		"-x ?":               {nil, nothing},
		"x y -x y x":         {nil, nothing},
		"nomatch x -x x":     {nil, nothing},
		"nomatch -x nomatch": {[]string{"nomatch"}, nothing},
	}
}

// TestContractExcludeThatTakesNothing: an exclude that took no member is
// cautioned of in Info-ZIP's line, after the cautions for the member
// patterns and before a test's summary: on standard output under -t, on
// standard error when extracting or piping, however quiet the run was asked
// to be. It changes no status. A listing says nothing of it.
func TestContractExcludeThatTakesNothing(t *testing.T) {
	t.Parallel()

	archive := pair(t)

	for asked, comes := range excludeRuns() {
		var want strings.Builder
		for _, pattern := range comes.cautioned {
			want.WriteString(notExcluded(pattern))
		}

		for _, mode := range []string{"-t", "-tq", "-tqq", "-p", "-l", "-o", "-oq", "-oqq"} {
			args := append([]string{mode, archive}, strings.Fields(asked)...)
			if mode[1] == 'o' {
				args = append(args, "-d", t.TempDir())
			}

			status, stdout, stderr := run(t, args...)
			if status != comes.status {
				t.Errorf("unzip %v: exit %d, want %d", args, status, comes.status)
			}

			said, count := stderr, len(comes.cautioned)

			switch mode[1] {
			case 't':
				said = stdout
			case 'l':
				said, count = stdout+stderr, 0
			}

			if strings.Count(said, "excluded filename") != count ||
				count > 0 && !strings.Contains(said, want.String()) {
				t.Errorf("unzip %v wrote %q, %q; want %d cautions, %q", args, stdout, stderr, count, want.String())
			}
		}
	}

	status, stdout, stderr := run(t, "-t", archive, "nomatch", "-x", "none")

	want := "Archive:  " + archive + "\ncaution: filename not matched:  nomatch\n" + notExcluded("none") +
		"At least one error was detected in " + archive + ".\n"
	if status != unzipcmd.ExitNoMatch || stdout != want || stderr != "" {
		t.Errorf("unzip -t nomatch -x none: exit %d, %q, %q; want 11 and %q", status, stdout, stderr, want)
	}
}

// TestContractInteropExcludeThatTakesNothing: Info-ZIP's unzip ends each
// run with the same status and writes the same bytes: both streams of a
// test, a pipe and a listing, and the standard error of an extraction.
func TestContractInteropExcludeThatTakesNothing(t *testing.T) {
	t.Parallel()

	archive := pair(t)

	for asked := range excludeRuns() {
		for _, mode := range []string{"-t", "-tq", "-tqq", "-p", "-l", "-o", "-oq", "-oqq"} {
			args := append([]string{mode, archive}, strings.Fields(asked)...)
			ours, reference := args, args

			if mode[1] == 'o' {
				ours = append(slices.Clip(args), "-d", t.TempDir())
				reference = append(slices.Clip(args), "-d", t.TempDir())
			}

			status, stdout, stderr := run(t, ours...)
			theirStatus, theirStdout, theirStderr := theirs(t, reference...)

			if mode[1] == 'o' {
				stdout, theirStdout = "", ""
			}

			if status != theirStatus || stdout != theirStdout || stderr != theirStderr {
				t.Errorf("unzip %v: exit %d, %q, %q; Info-ZIP's exit %d, %q, %q",
					args, status, stdout, stderr, theirStatus, theirStdout, theirStderr)
			}
		}
	}
}
