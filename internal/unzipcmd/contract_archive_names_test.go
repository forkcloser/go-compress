package unzipcmd_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// noArchiveIn is what is said of a file that holds no archive.
const noArchiveIn = "  End-of-central-directory signature not found.  Either this file is not\n" +
	"  a zipfile, or it constitutes one disk of a multi-part archive.  In the\n" +
	"  latter case the central directory and zipfile comment will be found on\n" +
	"  the last disk(s) of this archive.\n"

// lookup is a path to look for an archive under, and what a listing of it
// ends with: the status, the names announced, and standard error.
type lookup struct {
	path      string
	status    int
	announced []string
	stderr    string
}

// noneUnder is the closing line when a name tried holds no archive, and
// nothingUnder the one when none of them is a file that opens.
func noneUnder(name string) string {
	return "unzip:  cannot find zipfile directory in one of " + name + " or\n" +
		"        " + name + ".zip, and cannot find " + name + ".ZIP, period.\n"
}

func nothingUnder(name string) string {
	return "unzip:  cannot find or open " + name + ", " + name + ".zip or " + name + ".ZIP.\n"
}

// plant writes a file that holds no archive.
func plant(t *testing.T, path string) {
	t.Helper()

	if err := os.WriteFile(path, []byte("not an archive\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// oneCase is whether the directory holds a name in either case as one
// file: ".ZIP" then finds what ".zip" found.
func oneCase(t *testing.T, dir string) bool {
	t.Helper()

	plant(t, filepath.Join(dir, "case.zip"))

	_, err := os.Stat(filepath.Join(dir, "case.ZIP"))

	return err == nil
}

// lookups is a directory of names and what looking under each ends with.
// The archive every one of them finds, when it finds one, lists as listing.
func lookups(t *testing.T) (cases []lookup, listing string) {
	t.Helper()

	dir := t.TempDir()
	under := func(name string) string { return filepath.Join(dir, name) }
	held := readFile(t, pair(t))
	archive := func(name string) {
		if err := os.WriteFile(under(name), []byte(held), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// A directory, and an archive beside it under its name with ".zip".
	if err := os.Mkdir(under("held"), 0o700); err != nil {
		t.Fatal(err)
	}

	archive("held.zip")

	// A file that holds none, and an archive beside it.
	plant(t, under("wrong"))
	archive("wrong.zip")

	// An archive under the upper-case suffix alone.
	archive("upper.ZIP")

	// A file that holds none, alone.
	plant(t, under("none"))

	// A directory, alone.
	if err := os.Mkdir(under("empty"), 0o700); err != nil {
		t.Fatal(err)
	}

	// A file that holds none under the name with ".zip", alone.
	plant(t, under("late.zip"))

	_, listing, _ = strings.Cut(mustRun(t, "-l", under("held.zip")), "\n")

	upper := lookup{under("upper"), unzipcmd.ExitOK, []string{under("upper.ZIP")}, ""}
	late := lookup{
		under("late"),
		unzipcmd.ExitArchive,
		[]string{under("late.zip")},
		noArchiveIn + noneUnder(under("late")),
	}

	if oneCase(t, dir) {
		upper.announced = []string{under("upper.zip")}
		late = lookup{
			under(
				"late",
			),
			unzipcmd.ExitError,
			[]string{under("late.zip"), under("late.ZIP")},
			noArchiveIn + noArchiveIn,
		}
	}

	return []lookup{
		{under("held"), unzipcmd.ExitOK, []string{under("held.zip")}, ""},
		{under("wrong"), unzipcmd.ExitOK, []string{under("wrong"), under("wrong.zip")}, noArchiveIn},
		upper,
		{under("none"), unzipcmd.ExitArchive, []string{under("none")}, noArchiveIn + noneUnder(under("none"))},
		{under("empty"), unzipcmd.ExitArchive, nil, nothingUnder(under("empty"))},
		{under("missing"), unzipcmd.ExitArchive, nil, nothingUnder(under("missing"))},
		late,
	}, listing
}

// stdout is what the lookup writes on standard output: each name it
// announces, and the listing when it ends on an archive.
func (l lookup) stdout(listing string) string {
	var out strings.Builder

	for _, name := range l.announced {
		out.WriteString("Archive:  " + name + "\n")
	}

	if l.status == unzipcmd.ExitOK {
		out.WriteString(listing)
	}

	return out.String()
}

// TestContractTheArchiveIsLookedForUnderThreeNames: the archive is the
// first of the name, the name with ".zip" and the name with ".ZIP" that is
// a file holding one. A directory is passed over in silence. A file that
// holds none is announced and said to hold none, and the next name is
// tried. With no archive under any of them the status is 9 and one line
// closes, which says whether a file was found that holds none; unless that
// file is the last name tried, which is status 2 and no closing line.
func TestContractTheArchiveIsLookedForUnderThreeNames(t *testing.T) {
	t.Parallel()

	cases, listing := lookups(t)

	for _, tc := range cases {
		status, stdout, stderr := run(t, "-l", tc.path)
		if status != tc.status || stdout != tc.stdout(listing) || stderr != tc.stderr {
			t.Errorf("unzip -l %s: exit %d\nstdout %q\nstderr %q\nwant exit %d\nstdout %q\nstderr %q",
				filepath.Base(tc.path), status, stdout, stderr, tc.status, tc.stdout(listing), tc.stderr)
		}
	}
}

// TestContractTheArchiveIsLookedForAsInfoZIP: Info-ZIP ends each lookup
// with the same status and the same two streams.
func TestContractTheArchiveIsLookedForAsInfoZIP(t *testing.T) {
	t.Parallel()

	cases, _ := lookups(t)

	for _, tc := range cases {
		wantStatus, wantStdout, wantStderr := theirs(t, "-l", tc.path)
		wantStdout = monthFirst(wantStdout)

		status, stdout, stderr := run(t, "-l", tc.path)
		if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
			t.Errorf("unzip -l %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				filepath.Base(tc.path), status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}
	}
}

// TestContractAFileThatCannotBeOpenedIsPassedOver: a name that is a file
// the user may not read is said so, with the reason, and the next name is
// tried. The reason's letters are compared whatever their case: how the
// system's reason is spelled is not held here.
func TestContractAFileThatCannotBeOpenedIsPassedOver(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a file its owner cannot read, which is no file of root's nor one on Windows")
	}

	dir := t.TempDir()
	shut, alone := filepath.Join(dir, "shut"), filepath.Join(dir, "alone")

	for _, path := range []string{shut, alone} {
		if err := os.WriteFile(path, []byte("x"), 0o000); err != nil {
			t.Fatal(err)
		}
	}

	build(t, shut+".zip", member{name: "inner.txt", data: "hello\n"})

	refused := func(path string) string {
		return "error:  cannot open zipfile [ " + path + " ]\n        permission denied\n"
	}

	status, stdout, stderr := run(t, "-l", shut)
	if first, _, _ := strings.Cut(stdout, "\n"); status != unzipcmd.ExitOK || first != "Archive:  "+shut+".zip" ||
		!strings.EqualFold(stderr, refused(shut)) {
		t.Errorf("exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	// Alone, it closes as a name nothing opens under does.
	status, stdout, stderr = run(t, "-l", alone)
	if status != unzipcmd.ExitArchive || stdout != "" ||
		!strings.EqualFold(stderr, refused(alone)+nothingUnder(alone)) {
		t.Errorf("exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}
