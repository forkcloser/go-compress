package zipcmd_test

// A path with ".." in it: what the walk reads there, and what is stored.

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/reference"
	"github.com/forkcloser/go-compress/internal/zipcmd"
)

// behindLink is the fixture: tree's d, with d/link a symbolic link to
// real/inner, so that d/link/.. is real and not d, but on Windows. Both
// hold an a.txt; only real holds "only".
func behindLink(t *testing.T) string {
	t.Helper()

	dir, _ := tree(t)

	writeFile(t, filepath.Join("real", "a.txt"), "in real\n")
	writeFile(t, filepath.Join("real", "only"), "only\n")
	writeFile(t, filepath.Join("real", "inner", "deep.txt"), "deep\n")
	linkOrSkip(t, filepath.Join("..", "real", "inner"), filepath.Join("d", "link"))

	return dir
}

// held is what an archive holds: each name with its content, in name order.
func held(t *testing.T, archive string) []string {
	t.Helper()

	entries := readArchiveFile(t, archive)
	out := make([]string, 0, len(entries))

	for _, e := range entries {
		out = append(out, e.name+"="+strings.TrimSuffix(e.data, "\n"))
	}

	slices.Sort(out)

	return out
}

// dotDotRuns is the inputs with ".." in them, and what each stores: past
// the link, what the system finds there. Windows takes a ".." out of a path
// with the element before it, before it reads a link, so d/link/.. is d
// there; everywhere else it is real, the parent of what the link leads to.
func dotDotRuns(dir string) []struct {
	archive string
	args    []string
	want    []string
} {
	up := "../" + filepath.Base(dir) + "/d/sub/b.txt"

	found := "in real"
	under := []string{
		"d/link/../=",
		"d/link/../a.txt=in real",
		"d/link/../inner/=",
		"d/link/../inner/deep.txt=deep",
		"d/link/../only=only",
	}

	if runtime.GOOS == "windows" {
		found = strings.Repeat("the quick brown fox ", 20)
		under = []string{
			"d/link/../=",
			"d/link/../a.txt=" + found,
			"d/link/../link/=",
			"d/link/../link/deep.txt=deep",
			"d/link/../sub/=",
			"d/link/../sub/b.txt=x",
		}
	}

	return []struct {
		archive string
		args    []string
		want    []string
	}{
		{"file.zip", []string{"d/link/../a.txt"}, []string{"d/link/../a.txt=" + found}},
		{"tree.zip", []string{"-r", "d/link/.."}, under},
		{"plain.zip", []string{"d/sub/../sub/b.txt"}, []string{"d/sub/../sub/b.txt=x"}},
		{"up.zip", []string{up}, []string{up + "=x"}},
		{"dir.zip", []string{"d/sub/.."}, []string{"d/sub/../="}},
		{"junk.zip", []string{"-j", "d/link/../a.txt"}, []string{"a.txt=" + found}},
	}
}

// TestContractDotDotIsTheSystems: a ".." in a path is the system's to
// resolve, and is stored as it is given, with the file the system finds
// there. Every such path was refused as not matched.
func TestContractDotDotIsTheSystems(t *testing.T) {
	dir := behindLink(t)

	for _, tc := range dotDotRuns(dir) {
		status, _, stderr := run(t, "", append([]string{"-q", tc.archive}, tc.args...)...)
		if status != zipcmd.ExitOK || stderr != "" {
			t.Errorf("zip %v: exit %d, stderr %q, want 0 and nothing said", tc.args, status, stderr)

			continue
		}

		if got := held(t, tc.archive); !slices.Equal(got, tc.want) {
			t.Errorf("zip %v holds %q, want %q", tc.args, got, tc.want)
		}
	}
}

// TestContractElementsTheSystemReadsPast: an empty element and a "." are
// no part of the name, wherever they are; a path of nothing else stores
// nothing, and under -r is the directory the command runs in.
func TestContractElementsTheSystemReadsPast(t *testing.T) {
	tree(t)

	for _, input := range []string{"d/a.txt", "./d/a.txt", ".//d/a.txt", "d//a.txt", "d/./a.txt", "d/.//./a.txt"} {
		mustRun(t, "", "-q", "one.zip", input)

		if got := strings.Join(names(readArchiveFile(t, "one.zip")), " "); got != "d/a.txt" {
			t.Errorf("zip %s stores %q, want d/a.txt", input, got)
		}
	}

	for _, input := range []string{".", "./", ".//."} {
		status, _, stderr := run(t, "", "-q", "none.zip", input)
		if status != zipcmd.ExitNothing || !strings.Contains(stderr, "Nothing to do!") {
			t.Errorf("zip %s: exit %d, stderr %q, want %d and nothing to do", input, status, stderr, zipcmd.ExitNothing)
		}

		mustRun(t, "", "-qr", "all.zip", input)

		want := "d/ d/a.txt d/sub/ d/sub/b.txt one.zip"
		if got := strings.Join(names(readArchiveFile(t, "all.zip")), " "); got != want {
			t.Errorf("zip -r %s stores %q, want %q", input, got, want)
		}
	}
}

// TestContractUnderDotIsNamedWithoutIt: what -r finds under "." is named
// in a warning as it is in the archive, with no "./" before it.
func TestContractUnderDotIsNamedWithoutIt(t *testing.T) {
	tree(t)
	linkOrSkip(t, "..", filepath.Join("d", "back"))

	_, _, stderr := run(t, "", "-qr", "all.zip", ".")

	if want := "not followed: " + filepath.Join("d", "back") + "\n"; !strings.Contains(stderr, want) {
		t.Errorf("stderr %q, want it to end a warning with %q", stderr, want)
	}
}

// TestContractInteropDotDot: Info-ZIP's zip stores the same names, with the
// same content, for every input with ".." in it.
func TestContractInteropDotDot(t *testing.T) {
	dir := behindLink(t)
	theirZip := reference.Find(t, "zip", "-v")

	for _, tc := range dotDotRuns(dir) {
		theirs := "their-" + tc.archive
		args := append([]string{"-q", theirs}, tc.args...)

		if out, err := exec.CommandContext(t.Context(), theirZip, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", theirZip, tc.args, err, out)
		}

		mustRun(t, "", append([]string{"-q", tc.archive}, tc.args...)...)

		if got, want := held(t, tc.archive), held(t, theirs); !slices.Equal(got, want) {
			t.Errorf("zip %v holds %q, %s stores %q", tc.args, got, theirZip, want)
		}
	}
}
