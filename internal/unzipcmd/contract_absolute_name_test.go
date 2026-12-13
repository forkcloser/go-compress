package unzipcmd_test

import (
	"path/filepath"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// stripped is what Info-ZIP says of a member named from the root.
const stripped = "warning:  stripped absolute path spec from /abs.txt\n"

// rooted is an archive of a member named from the root and one that is
// not, and the directory to extract them to.
func rooted(t *testing.T) (archive, out string) {
	t.Helper()

	dir := t.TempDir()
	archive = buildRaw(t, filepath.Join(dir, "a.zip"),
		raw{stored("/abs.txt", "rooted\n"), "rooted\n"}, raw{stored("plain.txt", "plain\n"), "plain\n"})

	return archive, filepath.Join(dir, "out")
}

// rootedRuns are the runs that extract the member named from the root, and
// those that do not: it is tested, piped, listed, or not selected.
func rootedRuns(archive, out string) (extracting, others [][]string) {
	return [][]string{
		{"-o", archive, "-d", out},
		{"-qo", archive, "-d", out},
		{"-qqo", archive, "-d", out},
		{"-jo", archive, "-d", out},
	}, [][]string{
		{"-t", archive},
		{"-p", archive},
		{"-l", archive},
		{"-o", archive, "plain.txt", "-d", out},
	}
}

// TestContractAnAbsoluteNameIsStrippedWithAWarning: a member named from the
// root is extracted under the directory, its leading slash dropped, and
// standard error says so in Info-ZIP's words, quiet or not; the run ends 1.
// A run that does not extract the member says nothing and ends 0.
func TestContractAnAbsoluteNameIsStrippedWithAWarning(t *testing.T) {
	t.Parallel()

	archive, out := rooted(t)
	extracting, others := rootedRuns(archive, out)

	for _, args := range extracting {
		status, _, stderr := run(t, args...)
		if status != unzipcmd.ExitWarning || stderr != stripped {
			t.Errorf("unzip %v: exit %d, stderr %q; want 1, %q", args, status, stderr, stripped)
		}

		for name, want := range map[string]string{"abs.txt": "rooted\n", "plain.txt": "plain\n"} {
			if got := readFile(t, filepath.Join(out, name)); got != want {
				t.Errorf("unzip %v: %s holds %q", args, name, got)
			}
		}
	}

	for _, args := range others {
		if status, _, stderr := run(t, args...); status != unzipcmd.ExitOK || stderr != "" {
			t.Errorf("unzip %v: exit %d, stderr %q; want 0 and nothing", args, status, stderr)
		}
	}
}

// TestContractAnAbsoluteNameAsInfoZIP: the same runs give Info-ZIP's status
// and standard error.
func TestContractAnAbsoluteNameAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive, out := rooted(t)
	extracting, others := rootedRuns(archive, out)

	theirArchive, theirOut := rooted(t)
	theirExtracting, theirOthers := rootedRuns(theirArchive, theirOut)

	for i, args := range append(extracting, others...) {
		wantStatus, _, wantStderr := theirs(t, append(theirExtracting, theirOthers...)[i]...)

		status, _, stderr := run(t, args...)
		if status != wantStatus || stderr != wantStderr {
			t.Errorf("unzip %v: exit %d, stderr %q; Info-ZIP: exit %d, stderr %q",
				args, status, stderr, wantStatus, wantStderr)
		}
	}
}
