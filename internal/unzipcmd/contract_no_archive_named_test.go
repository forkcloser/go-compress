package unzipcmd_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// announced and unannounced are the options of runs that name the archive
// before working on it, and of runs that do not: quiet ones, and a pipe.
func announced() [][]string {
	return [][]string{{}, {"-l"}, {"-t"}, {"-n"}, {"-lt"}}
}

func unannounced() [][]string {
	return [][]string{{"-q"}, {"-qq"}, {"-lq"}, {"-tq"}, {"-tqq"}, {"-p"}, {"-pq"}, {"-lp"}, {"-qo"}}
}

// firstLines is the first line of each stream.
func firstLines(stdout, stderr string) (out, diag string) {
	out, _, _ = strings.Cut(stdout, "\n")
	diag, _, _ = strings.Cut(stderr, "\n")

	return out, diag
}

// TestContractAFileThatIsNoArchiveIsNamed: a file that cannot be read as an
// archive is status 9 and is named first. A run that announces its archive
// has done so, on standard output. One that does not, quiet or piping,
// names it in brackets where it says what is wrong with it: on standard
// error, and under -t on standard output; a pipe's standard output stays
// empty.
func TestContractAFileThatIsNoArchiveIsNamed(t *testing.T) {
	t.Parallel()

	file := notAnArchive(t)
	into := filepath.Join(t.TempDir(), "into")

	for _, options := range announced() {
		status, stdout, stderr := run(t, slices.Concat(options, []string{file, "-d", into})...)

		out, diag := firstLines(strings.TrimPrefix(stdout, ignored), strings.TrimPrefix(stderr, ignored))
		if status != unzipcmd.ExitArchive || out != "Archive:  "+file || strings.HasPrefix(diag, "[") ||
			strings.Contains(stdout+stderr, "["+file+"]") {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q", options, status, stdout, stderr)
		}
	}

	for _, options := range unannounced() {
		status, stdout, stderr := run(t, slices.Concat(options, []string{file})...)

		said, other := stderr, stdout
		if strings.Contains(options[0], "t") {
			said, other = stdout, stderr
		}

		if first, rest, _ := strings.Cut(said, "\n"); status != unzipcmd.ExitArchive || first != "["+file+"]" ||
			rest == "" || other != "" || strings.Contains(stdout+stderr, "Archive:") {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q", options, status, stdout, stderr)
		}
	}
}

// TestContractAFileThatIsNoArchiveIsNamedAsInfoZIP: Info-ZIP ends with the
// same status and opens each stream with the same line. The lines after are
// not held here.
func TestContractAFileThatIsNoArchiveIsNamedAsInfoZIP(t *testing.T) {
	t.Parallel()

	file := notAnArchive(t)

	for _, options := range slices.Concat(announced(), unannounced()) {
		args := slices.Concat(options, []string{file})

		wantStatus, wantStdout, wantStderr := theirs(t, args...)
		wantOut, wantDiag := firstLines(wantStdout, wantStderr)

		status, stdout, stderr := run(t, args...)

		if out, diag := firstLines(stdout, stderr); status != wantStatus || out != wantOut || diag != wantDiag {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				options, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}
	}
}
