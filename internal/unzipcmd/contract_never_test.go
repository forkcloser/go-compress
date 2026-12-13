package unzipcmd_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// caution is what Info-ZIP says of -n and -o together.
const caution = "caution:  both -n and -o specified; ignoring -o\n"

// neverRuns is -n and -o together, in each order, in one cluster and in
// two, quiet and not, over the archive and the directory given.
func neverRuns(archive, out string) [][]string {
	return [][]string{
		{"-on", archive, "-d", out},
		{"-no", archive, "-d", out},
		{"-o", "-n", archive, "-d", out},
		{"-qon", archive, "-d", out},
	}
}

// inTheWay is an archive of two members and a directory where a file of
// the caller's stands in the first one's place.
func inTheWay(t *testing.T) (archive, out, mine string) {
	t.Helper()

	dir := t.TempDir()
	archive = buildRaw(t, filepath.Join(dir, "a.zip"),
		raw{stored("taken", "theirs\n"), "theirs\n"}, raw{stored("free", "free\n"), "free\n"})
	out = filepath.Join(dir, "out")
	mine = filepath.Join(out, "taken")

	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(mine, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	return archive, out, mine
}

// TestContractNeverWinsOverOverwrite: of -n and -o together -n is the one,
// in either order and in one cluster or two: a file in a member's place is
// kept, the other members are extracted, the run ends 0, and standard
// error says in Info-ZIP's words that -o is ignored, under -q too. Listing
// and piping say it as well.
func TestContractNeverWinsOverOverwrite(t *testing.T) {
	t.Parallel()

	archive, out, mine := inTheWay(t)

	for _, args := range neverRuns(archive, out) {
		status, _, stderr := run(t, args...)
		if status != unzipcmd.ExitOK || stderr != caution {
			t.Errorf("unzip %v: exit %d, stderr %q", args, status, stderr)
		}

		if got := readFile(t, mine); got != "mine" {
			t.Fatalf("unzip %v: the file in the way is now %q", args, got)
		}

		if got := readFile(t, filepath.Join(out, "free")); got != "free\n" {
			t.Errorf("unzip %v: the other member is %q", args, got)
		}

		if err := os.Remove(filepath.Join(out, "free")); err != nil {
			t.Fatal(err)
		}
	}

	for _, args := range [][]string{{"-lon", archive}, {"-pon", archive}} {
		if status, _, stderr := run(t, args...); status != unzipcmd.ExitOK || stderr != caution {
			t.Errorf("unzip %v: exit %d, stderr %q", args, status, stderr)
		}
	}

	// One of the two alone says nothing of the other.
	for _, args := range [][]string{{"-n", archive, "-d", out}, {"-o", archive, "-d", out}} {
		if status, _, stderr := run(t, args...); status != unzipcmd.ExitOK || stderr != "" {
			t.Errorf("unzip %v: exit %d, stderr %q", args, status, stderr)
		}
	}

	if got := readFile(t, mine); got != "theirs\n" {
		t.Errorf("-o alone left %q", got)
	}
}

// TestContractNeverWinsOverOverwriteAsInfoZIP: the same runs give Info-ZIP's
// status and standard error, and leave what it leaves.
func TestContractNeverWinsOverOverwriteAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive, out, mine := inTheWay(t)
	theirArchive, theirOut, theirMine := inTheWay(t)

	for i, args := range neverRuns(archive, out) {
		wantStatus, _, wantStderr := theirs(t, neverRuns(theirArchive, theirOut)[i]...)

		status, _, stderr := run(t, args...)
		if status != wantStatus || stderr != wantStderr {
			t.Errorf("unzip %v: exit %d, stderr %q; Info-ZIP: exit %d, stderr %q",
				args, status, stderr, wantStatus, wantStderr)
		}

		if got, want := readFile(t, mine), readFile(t, theirMine); got != want {
			t.Errorf("unzip %v: the file in the way is %q; Info-ZIP leaves %q", args, got, want)
		}

		for _, free := range []string{filepath.Join(out, "free"), filepath.Join(theirOut, "free")} {
			if err := os.Remove(free); err != nil {
				t.Fatal(err)
			}
		}
	}

	for _, mode := range []string{"-lon", "-pon"} {
		wantStatus, _, wantStderr := theirs(t, mode, theirArchive)

		if status, _, stderr := run(t, mode, archive); status != wantStatus || stderr != wantStderr {
			t.Errorf("unzip %s: exit %d, stderr %q; Info-ZIP: exit %d, stderr %q",
				mode, status, stderr, wantStatus, wantStderr)
		}
	}
}
