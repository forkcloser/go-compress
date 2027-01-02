package unzipcmd_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// noName is what Info-ZIP says of an entry it has no name for.
const noName = "mapname:  conversion of  failed\n"

// withoutNames is an archive of two entries that have no name once the
// leading slashes are gone, and one that has; with it, what an extraction
// says and the directory to extract to.
func withoutNames(t *testing.T) (archive, said, out string) {
	t.Helper()

	dir := t.TempDir()
	archive = build(t, filepath.Join(dir, "a.zip"),
		member{name: "/"},
		member{name: "//"},
		member{name: "kept.txt", data: "kept\n"},
	)

	said = "warning:  stripped absolute path spec from /\n" + noName +
		"warning:  stripped absolute path spec from //\n" + noName

	return archive, said, filepath.Join(dir, "out")
}

// withEmptyName is an archive of one entry whose name is empty. Alone:
// before another entry, Info-ZIP reads that one's name for it.
func withEmptyName(t *testing.T) (archive, out string) {
	t.Helper()

	dir := t.TempDir()

	return build(t, filepath.Join(dir, "a.zip"), member{name: "", data: "none\n"}), filepath.Join(dir, "out")
}

// namelessRuns are the runs that extract, and those that do not.
func namelessRuns(archive, out string) (extracting, others [][]string) {
	return [][]string{
		{"-o", archive, "-d", out},
		{"-qo", archive, "-d", out},
		{"-jo", archive, "-d", out},
	}, [][]string{
		{"-t", archive},
		{"-qp", archive},
		{"-l", archive},
		{"-o", archive, "kept.txt", "-d", out},
	}
}

// TestContractAnEntryWithNoNameIsAnError: an entry with no name, or with
// none once its leading slashes are gone, is Info-ZIP's error and status
// 2, and the rest is extracted. It was passed over with nothing said: the
// run ended 0, or 1 for the slashes.
func TestContractAnEntryWithNoNameIsAnError(t *testing.T) {
	t.Parallel()

	archive, said, out := withoutNames(t)
	extracting, others := namelessRuns(archive, out)

	for _, args := range extracting {
		status, _, stderr := run(t, args...)
		if status != unzipcmd.ExitError || stderr != said {
			t.Errorf("unzip %v: exit %d, stderr %q; want %d, %q", args, status, stderr, unzipcmd.ExitError, said)
		}

		if got := readFile(t, filepath.Join(out, "kept.txt")); got != "kept\n" {
			t.Errorf("unzip %v: kept.txt holds %q", args, got)
		}
	}

	for _, args := range others {
		if status, _, stderr := run(t, args...); status != unzipcmd.ExitOK || stderr != "" {
			t.Errorf("unzip %v: exit %d, stderr %q; want 0 and nothing", args, status, stderr)
		}
	}

	archive, out = withEmptyName(t)

	if status, _, stderr := run(t, "-o", archive, "-d", out); status != unzipcmd.ExitError || stderr != noName {
		t.Errorf("an empty name: exit %d, stderr %q; want %d, %q", status, stderr, unzipcmd.ExitError, noName)
	}
}

// TestContractAnEntryWithNoNameAsInfoZIP: the same runs give Info-ZIP's
// status and standard error.
func TestContractAnEntryWithNoNameAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive, _, out := withoutNames(t)
	extracting, others := namelessRuns(archive, out)

	theirArchive, _, theirOut := withoutNames(t)
	theirExtracting, theirOthers := namelessRuns(theirArchive, theirOut)

	for i, args := range append(extracting, others...) {
		wantStatus, _, wantStderr := theirs(t, append(theirExtracting, theirOthers...)[i]...)

		status, _, stderr := run(t, args...)
		if status != wantStatus || stderr != wantStderr {
			t.Errorf("unzip %v: exit %d, stderr %q; Info-ZIP: exit %d, stderr %q",
				args, status, stderr, wantStatus, wantStderr)
		}
	}

	archive, out = withEmptyName(t)
	wantStatus, _, wantStderr := theirs(t, "-o", archive, "-d", out)

	if status, _, stderr := run(t, "-o", archive, "-d", out); status != wantStatus || stderr != wantStderr {
		t.Errorf("an empty name: exit %d, stderr %q; Info-ZIP: exit %d, stderr %q",
			status, stderr, wantStatus, wantStderr)
	}
}

// TestContractADirectoryThatIsNoneIsNoEntryWithNoName: a directory's name
// that is nothing once "./" is out of it, and one that -j leaves nothing
// of, are nothing to extract and nothing to say.
func TestContractADirectoryThatIsNoneIsNoEntryWithNoName(t *testing.T) {
	t.Parallel()

	for name, flags := range map[string]string{"./": "-o", "/./": "-qo", "dir/": "-jo", "/dir/": "-qjo"} {
		dir := t.TempDir()
		out := filepath.Join(dir, "out")
		archive := build(
			t,
			filepath.Join(dir, "a.zip"),
			member{name: name},
			member{name: "after.txt", data: "after\n", store: true},
		)

		status, _, stderr := run(t, flags, archive, "-d", out)
		if stderr == noName || status == unzipcmd.ExitError || !slices.Equal(under(t, out), []string{"after.txt"}) {
			t.Errorf("%q: unzip %s: exit %d, stderr %q, created %q", name, flags, status, stderr, under(t, out))
		}
	}
}
