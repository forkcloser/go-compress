package unzipcmd_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// versioned is a member's name with a semicolon in it, the options it is
// extracted with, the name it is created under and what then stands in the
// directory.
type versioned struct {
	name, option, created string
	stands                []string
}

// versioneds is such a name for each case of the rule: digits after the
// last semicolon of the last part, or nothing, are a version number and
// cut; anything else after it is not; one in a directory's name stays; the
// bytes that do not print are out before it is looked for, and "." or ".."
// is looked for after it; -j leaves the last part alone; -V keeps it.
func versioneds() []versioned {
	return []versioned{
		{"f;1", "-o", "f", []string{"f"}},
		{"g;0123456789", "-o", "g", []string{"g"}},
		{"i;", "-o", "i", []string{"i"}},
		{"h;x", "-o", "h;x", []string{"h;x"}},
		{"m;1x", "-o", "m;1x", []string{"m;1x"}},
		{"k;1;2", "-o", "k;1", []string{"k;1"}},
		{"dir;1/k", "-o", "dir;1/k", []string{"dir;1/", "dir;1/k"}},
		{"n;\x051", "-o", "n", []string{"n"}},
		{".;1", "-o", "_", []string{"_"}},
		{"a/..;", "-o", "a/__", []string{"a/", "a/__"}},
		{"a/f;1", "-oj", "f", []string{"f"}},
		{"f;1", "-oV", "f;1", []string{"f;1"}},
		{"i;", "-oV", "i;", []string{"i;"}},
		{".;1", "-oV", ".;1", []string{".;1"}},
	}
}

// TestContractAVersionNumberIsCutFromACreatedName: a semicolon that digits
// alone follow, or nothing, at the end of a file's name is a VMS version
// number, which is not part of the name the member is created under, and
// named on its line, as in Info-ZIP; -V keeps it. The run ends 0. The
// member was created under the name as the archive has it, and -V was no
// option.
func TestContractAVersionNumberIsCutFromACreatedName(t *testing.T) {
	t.Parallel()

	for _, test := range versioneds() {
		t.Run(fmt.Sprintf("%q %s", test.name, test.option), func(t *testing.T) {
			t.Parallel()

			archive, out := one(t, test.name)
			lines := "Archive:  " + archive + "\n" +
				fmt.Sprintf("%11s: %-22s  \n", "extracting", out+"/"+test.created)

			status, stdout, stderr := run(t, test.option, archive, "-d", out)
			if status != unzipcmd.ExitOK || stdout != lines || stderr != "" ||
				!slices.Equal(under(t, out), test.stands) {
				t.Errorf("exit %d\nstdout %q\nstderr %q\ncreated %q\nwant stdout %q\ncreated %q",
					status, stdout, stderr, under(t, out), lines, test.stands)
			}
		})
	}
}

// numbers is an archive with two members whose names are a version number
// and nothing else, one of them in a directory, and a member that is
// sound; and the directory to extract to.
func numbers(t *testing.T) (archive, out string) {
	t.Helper()

	dir := t.TempDir()
	archive = build(t, filepath.Join(dir, "a.zip"),
		member{name: ";1", data: "none\n", store: true},
		member{name: "sub/;", data: "none\n", store: true},
		member{name: "after.txt", data: "after\n", store: true},
	)

	return archive, filepath.Join(dir, "out")
}

// TestContractANameThatIsAVersionNumberAlone: a member whose name is
// nothing once the version number is cut is not extracted, which is said
// in Info-ZIP's words and is status 2; its directories are made first, and
// the members after it are extracted. Under -V it is created.
func TestContractANameThatIsAVersionNumberAlone(t *testing.T) {
	t.Parallel()

	archive, out := numbers(t)

	status, _, stderr := run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitError ||
		stderr != "mapname:  conversion of ;1 failed\nmapname:  conversion of sub/; failed\n" ||
		!slices.Equal(under(t, out), []string{"after.txt", "sub/"}) {
		t.Errorf("exit %d, stderr %q, created %q", status, stderr, under(t, out))
	}

	archive, out = numbers(t)

	status, _, stderr = run(t, "-oV", archive, "-d", out)
	if status != unzipcmd.ExitOK || stderr != "" ||
		!slices.Equal(under(t, out), []string{";1", "after.txt", "sub/", "sub/;"}) {
		t.Errorf("-V: exit %d, stderr %q, created %q", status, stderr, under(t, out))
	}
}

// TestContractAVersionNumberAsInfoZIP: Info-ZIP writes the same lines and
// creates the same files, with the same status, for each of those names
// and for the archive of names that are a version number alone.
func TestContractAVersionNumberAsInfoZIP(t *testing.T) {
	t.Parallel()

	agrees := func(t *testing.T, option, archive, out string) {
		t.Helper()

		theirOut := filepath.Join(filepath.Dir(out), "theirs")

		wantStatus, wantStdout, wantStderr := theirs(t, option, archive, "-d", theirOut)
		wantStdout = asTheSource(t, wantStdout)

		status, stdout, stderr := run(t, option, archive, "-d", out)
		if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout ||
			stderr != wantStderr || !slices.Equal(under(t, out), under(t, theirOut)) {
			t.Errorf("exit %d\nstdout %q\nstderr %q\ncreated %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q\ncreated %q",
				status, stdout, stderr, under(t, out), wantStatus, wantStdout, wantStderr, under(t, theirOut))
		}
	}

	for _, test := range versioneds() {
		t.Run(fmt.Sprintf("%q %s", test.name, test.option), func(t *testing.T) {
			t.Parallel()

			archive, out := one(t, test.name)
			agrees(t, test.option, archive, out)
		})
	}

	for _, option := range []string{"-o", "-oV", "-oj", "-oq"} {
		t.Run("alone "+option, func(t *testing.T) {
			t.Parallel()

			archive, out := numbers(t)
			agrees(t, option, archive, out)
		})
	}
}
