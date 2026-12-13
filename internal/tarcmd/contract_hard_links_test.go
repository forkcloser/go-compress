package tarcmd_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// twoNames is a directory that holds "hl", where "one" and "two" are one
// file and "solo" has that name alone.
func twoNames(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "hl"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(dir, "hl", "one"), "one\n", 0o644)
	writeFile(t, filepath.Join(dir, "hl", "solo"), "solo\n", 0o644)

	if err := os.Link(filepath.Join(dir, "hl", "one"), filepath.Join(dir, "hl", "two")); err != nil {
		t.Fatal(err)
	}

	return dir
}

// kinds is an archive's entries, each as its name, its type, its size and
// what it links to.
func kinds(t *testing.T, archive []byte) []string {
	t.Helper()

	var out []string

	reader := tar.NewReader(bytes.NewReader(archive))

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return out
		}

		if err != nil {
			t.Fatal(err)
		}

		entry := fmt.Sprintf("%s %c %d %s", header.Name, header.Typeflag, header.Size, header.Linkname)
		out = append(out, strings.TrimSpace(entry))
	}
}

// linked is one way to name a file twice: the arguments after -cf -, the
// entries the archive holds, and what is said.
type linked struct {
	args    func(dir string) []string
	entries func(dir string) []string
	said    func(dir string) string
}

// in is arguments that name files under -C dir, and silent is nothing said.
func in(args ...string) func(string) []string {
	return func(dir string) []string { return append([]string{"-C", dir}, args...) }
}

func always(entries ...string) func(string) []string {
	return func(string) []string { return entries }
}

func silent(string) string { return "" }

// hardLinks is the ways a file comes twice, and the ways it does not.
func hardLinks(t *testing.T) map[string]linked {
	t.Helper()

	rows := map[string]linked{
		"a tree with a file of two names": {
			in("--sort=name", "hl"),
			always("hl/ 5 0", "hl/one 0 4", "hl/solo 0 5", "hl/two 1 0 hl/one"), silent,
		},
		"the two names given":  {in("hl/two", "hl/one"), always("hl/two 0 4", "hl/one 1 0 hl/two"), silent},
		"one of the two names": {in("hl/two"), always("hl/two 0 4"), silent},
		"a name given twice":   {in("hl/solo", "hl/solo"), always("hl/solo 0 5", "hl/solo 1 0 hl/solo"), silent},
		"a name given once":    {in("hl/solo"), always("hl/solo 0 5"), silent},
		"the first name excluded": {
			in("--sort=name", "--exclude", "hl/one", "hl"),
			always("hl/ 5 0", "hl/solo 0 5", "hl/two 0 4"), silent,
		},
		"a directory given twice": {
			in("--no-recursion", "hl", "hl"), always("hl/ 5 0", "hl/ 5 0"), silent,
		},
		"names from above": {
			func(dir string) []string { return []string{"-C", filepath.Join(dir, "hl"), "../hl/one", "../hl/two"} },
			always("hl/one 0 4", "hl/two 1 0 hl/one"),
			func(string) string {
				return "tar: Removing leading `../' from member names\n" +
					"tar: Removing leading `../' from hard link targets\n"
			},
		},
	}

	if runtime.GOOS == "windows" {
		return rows
	}

	// A drive is no prefix a member name loses here.
	full := func(dir, name string) string { return filepath.ToSlash(filepath.Join(dir, "hl", name)) }

	rows["names from the root"] = linked{
		func(dir string) []string { return []string{full(dir, "one"), full(dir, "two")} },
		func(dir string) []string {
			one, two := full(dir, "one")[1:], full(dir, "two")[1:]

			return []string{one + " 0 4", two + " 1 0 " + one}
		},
		func(string) string {
			return "tar: Removing leading `/' from member names\n" +
				"tar: Removing leading `/' from hard link targets\n"
		},
	}
	rows["names from the root, kept"] = linked{
		func(dir string) []string { return []string{"-P", full(dir, "one"), full(dir, "two")} },
		func(dir string) []string {
			return []string{full(dir, "one") + " 0 4", full(dir, "two") + " 1 0 " + full(dir, "one")}
		},
		silent,
	}

	return rows
}

// TestContractHardLinksArchivedAsLinks: a file that comes under a second
// name is archived once, and the second entry is a hard link to the first
// name, without content. A file comes twice as two names of one file, or
// as one name given twice; a file with one name, named once, is never
// looked up. The link's target loses the prefix a member name loses, and
// that is said of hard link targets, once.
func TestContractHardLinksArchivedAsLinks(t *testing.T) {
	t.Parallel()

	dir := twoNames(t)

	for what, row := range hardLinks(t) {
		status, stdout, stderr := run(t, nil, append([]string{"-cf", "-"}, row.args(dir)...)...)
		if entries := kinds(t, []byte(stdout)); status != 0 || !slices.Equal(entries, row.entries(dir)) {
			t.Errorf("%s: exit %d, %q; want %q", what, status, entries, row.entries(dir))
		}

		if stderr != row.said(dir) {
			t.Errorf("%s: said %q; want %q", what, stderr, row.said(dir))
		}
	}

	once, twice := nameLists(t)
	file, link := "hl/solo 0 5", "hl/solo 1 0 hl/solo"

	for _, row := range []struct {
		names []string
		want  []string
	}{
		{[]string{"-T", once}, []string{file}},
		{[]string{"-T", twice}, []string{file, link}},
		{[]string{"-T", once, "hl/solo"}, []string{file, link}},
		{[]string{"-T", once, "-T", once}, []string{file, link}},
	} {
		stdout, _ := mustRun(t, nil, append([]string{"-cf", "-", "-C", dir}, row.names...)...)
		if entries := kinds(t, []byte(stdout)); !slices.Equal(entries, row.want) {
			t.Errorf("%q: %q; want %q", row.names, entries, row.want)
		}
	}
}

// nameLists is two lists of names: the file of one name once, and twice.
func nameLists(t *testing.T) (once, twice string) {
	t.Helper()

	once, twice = filepath.Join(t.TempDir(), "once"), filepath.Join(t.TempDir(), "twice")
	writeFile(t, once, "hl/solo\n", 0o644)
	writeFile(t, twice, "hl/solo\nhl/solo\n", 0o644)

	return once, twice
}

// TestContractHardLinkToAnEntryNotDumped: a first name the format cannot
// carry has no entry, so the second name is the file, not a link to a name
// the archive lacks.
func TestContractHardLinkToAnEntryNotDumped(t *testing.T) {
	t.Parallel()

	dir, accented := t.TempDir(), "a\u00e9"
	writeFile(t, filepath.Join(dir, accented), "one\n", 0o644)

	if err := os.Link(filepath.Join(dir, accented), filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}

	status, stdout, stderr := run(t, nil, "-cf", "-", "--format=ustar", "--sort=name", "-C", dir, ".")
	if entries := kinds(t, []byte(stdout)); !slices.Equal(entries, []string{"./ 5 0", "./b 0 4"}) {
		t.Errorf("exit %d, %q, %q; want the second name as a file", status, entries, stderr)
	}
}

// TestContractHardLinksRoundTrip: the archive of a tree with a file of two
// names extracts to a tree where they are one file again, and -v names the
// link as any entry.
func TestContractHardLinksRoundTrip(t *testing.T) {
	t.Parallel()

	dir, out := twoNames(t), t.TempDir()
	archive := filepath.Join(t.TempDir(), "a.tar")

	stdout, _ := mustRun(t, nil, "-cvf", archive, "--sort=name", "-C", dir, "hl")
	if stdout != "hl/\nhl/one\nhl/solo\nhl/two\n" {
		t.Errorf("-v prints %q", stdout)
	}

	mustRun(t, nil, "-xf", archive, "-C", out)

	one, err := os.Stat(filepath.Join(out, "hl", "one"))
	if err != nil {
		t.Fatal(err)
	}

	two, err := os.Stat(filepath.Join(out, "hl", "two"))
	if err != nil {
		t.Fatal(err)
	}

	solo, err := os.Stat(filepath.Join(out, "hl", "solo"))
	if err != nil {
		t.Fatal(err)
	}

	if !os.SameFile(one, two) || os.SameFile(one, solo) {
		t.Error("the two names are not one file again, or the third is")
	}

	if got := readFile(t, filepath.Join(out, "hl", "two")); got != "one\n" {
		t.Errorf("the second name holds %q", got)
	}
}

// TestContractLinkTargetsAreSpokenOfWithALink: what a hard link's target
// loses is said when a hard link is archived, and not of a file that comes
// once, though it has another name or other names are given: GNU tar says
// it of those too.
func TestContractLinkTargetsAreSpokenOfWithALink(t *testing.T) {
	t.Parallel()

	dir := twoNames(t)

	for _, row := range []struct {
		members []string
		entries []string
	}{
		{[]string{"../hl/one", "../hl/solo"}, []string{"hl/one 0 4", "hl/solo 0 5"}},
		{[]string{"../hl/two"}, []string{"hl/two 0 4"}},
	} {
		args := append([]string{"-cf", "-", "-C", filepath.Join(dir, "hl")}, row.members...)

		status, stdout, stderr := run(t, nil, args...)
		if entries := kinds(t, []byte(stdout)); status != 0 || !slices.Equal(entries, row.entries) ||
			stderr != removing("../") {
			t.Errorf(
				"%s: exit %d, %q, said %q; want %q, %q",
				row.members,
				status,
				entries,
				stderr,
				row.entries,
				removing("../"),
			)
		}
	}
}

// TestContractInteropHardLinks: GNU tar archives the same names as the
// same entries, and says the same.
func TestContractInteropHardLinks(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	dir := twoNames(t)

	for what, row := range hardLinks(t) {
		status, stdout, stderr := gnuWith(t, system, "", append([]string{"-cf", "-"}, row.args(dir)...)...)
		if entries := kinds(t, []byte(stdout)); status != 0 || !slices.Equal(entries, row.entries(dir)) {
			t.Errorf("GNU tar, %s: exit %d, %q; want %q", what, status, entries, row.entries(dir))
		}

		if stderr != row.said(dir) {
			t.Errorf("GNU tar, %s: said %q; want %q", what, stderr, row.said(dir))
		}
	}

	once, twice := nameLists(t)

	for _, names := range [][]string{{"-T", once}, {"-T", twice}, {"-T", once, "hl/solo"}} {
		args := append([]string{"-cf", "-", "-C", dir}, names...)

		ours, _ := mustRun(t, nil, args...)

		_, theirs, _ := gnuWith(t, system, "", args...)
		if mine, their := kinds(t, []byte(ours)), kinds(t, []byte(theirs)); !slices.Equal(mine, their) {
			t.Errorf("%q: %q; GNU tar's %q", names, mine, their)
		}
	}
}
