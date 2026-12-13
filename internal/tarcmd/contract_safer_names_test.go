package tarcmd_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// above is a tree whose members are named through "..": sub/inner/f,
// sub/other/g and top, and two files whose names begin with two dots and
// are not "..".
func above(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	for _, sub := range []string{"sub/inner", "sub/other"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(sub)), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	for _, file := range []string{"sub/inner/f", "sub/inner/..f", "sub/other/g", "sub/..g", "top"} {
		writeFile(t, filepath.Join(dir, filepath.FromSlash(file)), file, 0o644)
	}

	return dir
}

// safer is members named from a directory of the tree above, the names
// their entries get, the prefixes said to be removed, in the order they are
// met, and the names -v prints: the ones given, which are the entries' own
// under -P.
type safer struct {
	from     string
	members  []string
	entries  []string
	prefixes []string
	shown    []string
}

func (s safer) args(dir string) []string {
	return append([]string{"--sort=name", "-C", filepath.Join(dir, filepath.FromSlash(s.from))}, s.members...)
}

func saferNames() []safer {
	other := []string{"other/", "other/g"}
	sub := []string{"./", "..g", "inner/", "inner/..f", "inner/f", "other/", "other/g"}

	// in is the names of sub's entries when sub is given as name.
	in := func(name string) []string {
		shown := []string{name + "/"}
		for _, entry := range sub[1:] {
			shown = append(shown, name+"/"+entry)
		}

		return shown
	}

	return []safer{
		{"sub/inner", []string{"../other"}, other, []string{"../"}, []string{"../other/", "../other/g"}},
		{"sub/inner", []string{"..//other/"}, other, []string{"..//"}, []string{"..//other/", "..//other/g"}},
		{
			"sub",
			[]string{"inner/../other"},
			other,
			[]string{"inner/../"},
			[]string{"inner/../other/", "inner/../other/g"},
		},
		{
			"sub",
			[]string{"./inner/.././other"},
			[]string{"./other/", "./other/g"},
			[]string{"./inner/../"},
			[]string{"./inner/.././other/", "./inner/.././other/g"},
		},
		// Each prefix is said once.
		{
			"sub",
			[]string{"../top", "../sub/other/g", "inner/../../sub/..g"},
			[]string{"top", "sub/other/g", "sub/..g"},
			[]string{"../", "inner/../../"},
			[]string{"../top", "../sub/other/g", "inner/../../sub/..g"},
		},
		// The directory named loses "..", and what is in it "../".
		{"sub/inner", []string{".."}, sub, []string{"..", "../"}, in("..")},
		{"sub", []string{"inner/.."}, sub, []string{"inner/..", "inner/../"}, in("inner/..")},
		// A name that begins with two dots is no "..".
		{"sub", []string{"inner/..f", "..g"}, []string{"inner/..f", "..g"}, nil, []string{"inner/..f", "..g"}},
	}
}

// removing is what is said of prefixes removed from member names.
func removing(prefixes ...string) string {
	var said strings.Builder

	for _, prefix := range prefixes {
		said.WriteString("tar: Removing leading `" + prefix + "' from member names\n")
	}

	return said.String()
}

// printed is names as -v prints them.
func printed(names ...string) string {
	return strings.Join(names, "\n") + "\n"
}

// archived runs tar -cf - with args: its status, the names of the entries
// and what it said.
func archived(t *testing.T, args ...string) (status int, entries []string, said string) {
	t.Helper()

	status, stdout, said := run(t, nil, append([]string{"-cf", "-"}, args...)...)

	return status, names(t, []byte(stdout)), said
}

// TestContractSaferMemberNames: a member named through ".." is archived
// under what follows the last "..", as GNU tar names it, each prefix
// removed said once; this tar extracts what it archived so. -v prints the
// names given. Under -P those are the entries' names, and nothing is said.
func TestContractSaferMemberNames(t *testing.T) {
	t.Parallel()

	dir := above(t)

	for _, row := range saferNames() {
		want := removing(row.prefixes...)

		status, entries, said := archived(t, row.args(dir)...)
		if status != tarcmd.ExitOK || said != want || !slices.Equal(entries, row.entries) {
			t.Errorf("%s: exit %d, %q, %q; want %q, %q", row.members, status, entries, said, row.entries, want)

			continue
		}

		archive, _ := mustRun(t, nil, append([]string{"-cf", "-"}, row.args(dir)...)...)
		if code, _, diag := run(t, []byte(archive), "-xf", "-", "-C", t.TempDir()); code != tarcmd.ExitOK {
			t.Errorf("%s: extracting it: exit %d, %q", row.members, code, diag)
		}

		verbose := append([]string{"-cvf", filepath.Join(t.TempDir(), "a.tar")}, row.args(dir)...)
		if shown, _ := mustRun(t, nil, verbose...); shown != printed(row.shown...) {
			t.Errorf("-v %s prints %q; want %q", row.members, shown, printed(row.shown...))
		}

		status, entries, said = archived(t, append([]string{"-P"}, row.args(dir)...)...)
		if status != tarcmd.ExitOK || said != "" || !slices.Equal(entries, row.shown) {
			t.Errorf("-P %s: exit %d, %q, %q; want %q, nothing said", row.members, status, entries, said, row.shown)
		}
	}
}

// TestContractSaferMemberNamesOfSlashes: every leading slash is removed
// and said, the slashes a name ends with are not in it, and the root
// directory is "./", or "/" under -P.
func TestContractSaferMemberNamesOfSlashes(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("a name that begins with two slashes is a share there, and one with one is on the current drive")
	}

	dir := above(t)
	member := strings.TrimLeft(dir, "/")

	for _, row := range []struct {
		args    []string
		entries []string
		said    string
	}{
		{
			[]string{"/" + dir + "/top", dir + "/sub/..g"},
			[]string{member + "/top", member + "/sub/..g"},
			removing("//", "/"),
		},
		{[]string{"-C", dir, "sub/other//"}, []string{"sub/other/", "sub/other/g"}, ""},
		{[]string{"--no-recursion", "/"}, []string{"./"}, removing("/")},
		{[]string{"--no-recursion", "//"}, []string{"./"}, removing("/")},
		{[]string{"--no-recursion", "-P", "/"}, []string{"/"}, ""},
		{[]string{"--no-recursion", "-P", dir + "//"}, []string{dir + "/"}, ""},
	} {
		status, entries, said := archived(t, row.args...)
		if status != tarcmd.ExitOK || said != row.said || !slices.Equal(entries, row.entries) {
			t.Errorf("%s: exit %d, %q, %q; want %q, %q", row.args, status, entries, said, row.entries, row.said)
		}
	}

	// -v prints the names given, slashes first and all, and a directory's
	// with one slash last.
	file := filepath.Join(t.TempDir(), "a.tar")
	want := printed("/"+dir+"/top", dir+"/sub/other/", dir+"/sub/other/g")

	if shown, _ := mustRun(t, nil, "-cvf", file, "/"+dir+"/top", dir+"/sub/other//"); shown != want {
		t.Errorf("-v prints %q; want %q", shown, want)
	}
}

// ofMembers is what GNU tar said, less its lines on hard link targets. It
// says one for every file it notes as one that may come again under
// another name, which is any file when several names are given, whether or
// not the archive comes to hold a hard link.
func ofMembers(said string) string {
	var kept strings.Builder

	for line := range strings.SplitAfterSeq(said, "\n") {
		if !strings.HasSuffix(line, "from hard link targets\n") {
			kept.WriteString(line)
		}
	}

	return kept.String()
}

// TestContractInteropSaferMemberNames: GNU tar gives the same members the
// same names, and says the same of them.
func TestContractInteropSaferMemberNames(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	dir := above(t)

	for _, row := range saferNames() {
		want := removing(row.prefixes...)

		status, stdout, said := gnuWith(t, system, "", append([]string{"-cf", "-"}, row.args(dir)...)...)
		if entries := names(t, []byte(stdout)); status != 0 || ofMembers(said) != want ||
			!slices.Equal(entries, row.entries) {
			t.Errorf("GNU tar %s: exit %d, %q, %q; want %q, %q", row.members, status, entries, said, row.entries, want)
		}

		verbose := append([]string{"-cvf", filepath.Join(t.TempDir(), "a.tar")}, row.args(dir)...)
		if _, shown, _ := gnuWith(t, system, "", verbose...); shown != printed(row.shown...) {
			t.Errorf("GNU tar -v %s prints %q; want %q", row.members, shown, printed(row.shown...))
		}
	}

	file := filepath.Join(t.TempDir(), "a.tar")
	want := printed("/"+dir+"/top", dir+"/sub/other/", dir+"/sub/other/g")

	if _, shown, _ := gnuWith(t, system, "", "-cvf", file, "/"+dir+"/top", dir+"/sub/other//"); shown != want {
		t.Errorf("GNU tar -v prints %q; want %q", shown, want)
	}

	for _, args := range [][]string{
		{"/" + dir + "/top", dir + "/sub/..g"},
		{"--no-recursion", "/"},
		{"--no-recursion", "//"},
		{"--no-recursion", "-P", "/"},
	} {
		_, ours, want := archived(t, args...)

		_, stdout, said := gnuWith(t, system, "", append([]string{"-cf", "-"}, args...)...)
		if entries := names(t, []byte(stdout)); ofMembers(said) != want || !slices.Equal(entries, ours) {
			t.Errorf("GNU tar %s: %q, %q; want %q, %q", args, entries, said, ours, want)
		}
	}
}
