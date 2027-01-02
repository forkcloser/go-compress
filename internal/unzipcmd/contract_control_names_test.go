package unzipcmd_test

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// under is what stands under a directory, in order: each path from it,
// with slashes, a directory's closed by one.
func under(t *testing.T, dir string) []string {
	t.Helper()

	var names []string

	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}

		name := filepath.ToSlash(strings.TrimPrefix(path, dir+string(filepath.Separator)))
		if entry.IsDir() {
			name += "/"
		}

		names = append(names, name)

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return names
}

// unprinting is a member's name with a byte Info-ZIP leaves out of the name
// it creates, and that name.
type unprinting struct {
	name, created string
}

// unprintings is such a name for each kind of byte: under a space, at
// either end of the name or alone in a directory's; 127; and 255, which no
// file system here takes in a name, so that only a name without it tells.
// Info-ZIP's build for Windows keeps the last two, and Apple's keeps 255
// where the locale has it print, which a UTF-8 one does. A space stays,
// and so do the bytes above 127 of a letter.
func unprintings() []unprinting {
	names := []unprinting{
		{"sp ace\x05", "sp ace"},
		{"caf\u00e9\x05", "caf\u00e9"},
		{"a\x05b", "ab"},
		{"n\nl", "nl"},
		{"t\tb", "tb"},
		{"e\x1b[31mred", "e[31mred"},
		{"end\x01", "end"},
		{"\x1fstart", "start"},
		{"di\x05r/f", "dir/f"},
		{"\x05/top", "top"},
	}

	if runtime.GOOS == "windows" {
		return append(names, unprinting{"d\x7fel", "d\x7fel"})
	}

	return append(names, unprinting{"d\x7fel", "del"}, unprinting{"x\xffy", "xy"})
}

// one is an archive of one stored member under that name, and the
// directory to extract it to.
func one(t *testing.T, name string) (archive, out string) {
	t.Helper()

	dir := t.TempDir()
	archive = build(t, filepath.Join(dir, "a.zip"), member{name: name, data: "data\n", store: true})

	return archive, filepath.Join(dir, "out")
}

// TestContractBytesThatDoNotPrintAreLeftOutOfACreatedName: a member is
// created, and named on its line, without the bytes of its name that
// Info-ZIP leaves out: those under a space, 127 and 255. Nothing is said of
// them, and the run ends 0. The file was created under the name as the
// archive has it, a line feed or an escape sequence included.
func TestContractBytesThatDoNotPrintAreLeftOutOfACreatedName(t *testing.T) {
	t.Parallel()

	for _, tc := range unprintings() {
		archive, out := one(t, tc.name)
		line := fmt.Sprintf("Archive:  %s\n%11s: %-22s  \n", archive, "extracting", out+"/"+tc.created)

		status, stdout, stderr := run(t, "-o", archive, "-d", out)
		if status != unzipcmd.ExitOK || stdout != line || stderr != "" {
			t.Errorf("%q: exit %d\nstdout %q\nstderr %q\nwant stdout %q", tc.name, status, stdout, stderr, line)
		}

		if got := readFile(t, filepath.Join(out, filepath.FromSlash(tc.created))); got != "data\n" {
			t.Errorf("%q: %s holds %q", tc.name, tc.created, got)
		}
	}
}

// TestContractBytesThatDoNotPrintAreOutBeforeANameIsLookedAt: the bytes are
// out of a name before its parts are looked at, as in Info-ZIP: a part that
// is ".." but for one of them is skipped with the warning for it, a
// directory entry's name is created without them, and under -j the last
// part is.
func TestContractBytesThatDoNotPrintAreOutBeforeANameIsLookedAt(t *testing.T) {
	t.Parallel()

	archive, out := one(t, ".\x05./x")
	skipped := "warning:  skipped \"../\" path component(s) in .\x05./x\n"

	status, stdout, stderr := run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitWarning || !strings.Contains(stdout, skipped) || stderr != "" ||
		!slices.Equal(under(t, out), []string{"x"}) {
		t.Errorf("a part that is \"..\": exit %d, stdout %q, stderr %q, created %q",
			status, stdout, stderr, under(t, out))
	}

	dir := t.TempDir()
	out = filepath.Join(dir, "out")
	archive = build(t, filepath.Join(dir, "a.zip"),
		member{name: "di\x05r/"}, member{name: "p/a\x05b", data: "data\n", store: true})
	lines := fmt.Sprintf("Archive:  %s\n%11s: %s/\n%11s: %-22s  \n",
		archive, "creating", out+"/dir", "extracting", out+"/p/ab")

	status, stdout, stderr = run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitOK || stdout != lines || stderr != "" ||
		!slices.Equal(under(t, out), []string{"dir/", "p/", "p/ab"}) {
		t.Errorf("a directory: exit %d\nstdout %q\nstderr %q\ncreated %q", status, stdout, stderr, under(t, out))
	}

	out = filepath.Join(dir, "junked")

	status, _, stderr = run(t, "-jo", archive, "-d", out)
	if status != unzipcmd.ExitOK || stderr != "" || !slices.Equal(under(t, out), []string{"ab"}) {
		t.Errorf("-j: exit %d, stderr %q, created %q", status, stderr, under(t, out))
	}
}

// same is an archive of two members whose names are one once a byte is out
// of the first, and the directory to extract them to.
func same(t *testing.T) (archive, out string) {
	t.Helper()

	dir := t.TempDir()
	archive = build(t, filepath.Join(dir, "a.zip"),
		member{name: "a\x05b", data: "first\n", store: true}, member{name: "ab", data: "second\n", store: true})

	return archive, filepath.Join(dir, "out")
}

// TestContractTwoNamesThatComeToOne: two members whose names are one once
// the bytes are out are one file, as they are to Info-ZIP: under -o the
// second replaces the first, each on its line, and under -n the first
// stays.
func TestContractTwoNamesThatComeToOne(t *testing.T) {
	t.Parallel()

	line := func(out string) string { return fmt.Sprintf("%11s: %-22s  \n", "extracting", out+"/ab") }
	archive, out := same(t)

	status, stdout, stderr := run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitOK || stdout != "Archive:  "+archive+"\n"+line(out)+line(out) || stderr != "" {
		t.Errorf("-o: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	if got := readFile(t, filepath.Join(out, "ab")); got != "second\n" || len(under(t, out)) != 1 {
		t.Errorf("-o: ab holds %q, of %q", got, under(t, out))
	}

	archive, out = same(t)

	status, stdout, stderr = run(t, "-n", archive, "-d", out)
	if status != unzipcmd.ExitOK || stdout != "Archive:  "+archive+"\n"+line(out) || stderr != "" {
		t.Errorf("-n: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	if got := readFile(t, filepath.Join(out, "ab")); got != "first\n" {
		t.Errorf("-n: ab holds %q", got)
	}
}

// ending is an archive with two members whose names end with nothing once
// the bytes are out, one of them in a directory, a directory entry whose
// name does, and two members that are sound; and the directory to extract
// to.
func ending(t *testing.T) (archive, out string) {
	t.Helper()

	dir := t.TempDir()
	archive = build(t, filepath.Join(dir, "a.zip"),
		member{name: "kept.txt", data: "kept\n", store: true},
		member{name: "\x05", data: "none\n", store: true},
		member{name: "sub/\x06\x07", data: "none\n", store: true},
		member{name: "made/\x05/"},
		member{name: "after.txt", data: "after\n", store: true},
	)

	return archive, filepath.Join(dir, "out")
}

// noConversion is what Info-ZIP says of each name of that archive that
// ends with nothing.
const noConversion = "mapname:  conversion of \x05 failed\nmapname:  conversion of sub/\x06\x07 failed\n"

// TestContractANameThatEndsWithNothingOnceTheBytesAreOut: a member whose
// name ends with nothing once the bytes are out is not extracted, which is
// said in Info-ZIP's words, quiet or not, and is status 2; its directories
// are made first, as Info-ZIP makes them, but under -j, and the members
// after it are extracted. A directory entry's name that ends so is the
// directory before it, with nothing said. A run that does not extract says
// nothing and ends 0.
func TestContractANameThatEndsWithNothingOnceTheBytesAreOut(t *testing.T) {
	t.Parallel()

	for flags, want := range map[string][]string{
		"-o":  {"after.txt", "kept.txt", "made/", "sub/"},
		"-qo": {"after.txt", "kept.txt", "made/", "sub/"},
		"-jo": {"after.txt", "kept.txt"},
	} {
		archive, out := ending(t)

		status, _, stderr := run(t, flags, archive, "-d", out)
		if status != unzipcmd.ExitError || stderr != noConversion || !slices.Equal(under(t, out), want) {
			t.Errorf("unzip %s: exit %d, stderr %q, created %q; want %q",
				flags, status, stderr, under(t, out), want)
		}
	}

	archive, _ := ending(t)

	for _, flag := range []string{"-t", "-qp", "-l"} {
		if status, _, stderr := run(t, flag, archive); status != unzipcmd.ExitOK || stderr != "" {
			t.Errorf("unzip %s: exit %d, stderr %q; want 0 and nothing", flag, status, stderr)
		}
	}
}

// TestContractBytesThatDoNotPrintAreKeptWhenAsked: under -^ a name is
// created as the archive has it, and two names that differ by such a byte
// are two files. Info-ZIP's build for Windows has no -^: there it is the
// option that is not one.
func TestContractBytesThatDoNotPrintAreKeptWhenAsked(t *testing.T) {
	t.Parallel()

	archive, out := same(t)

	if runtime.GOOS == "windows" {
		status, stdout, stderr := run(t, "-o^", archive, "-d", out)
		if first, _, _ := strings.Cut(stderr, "\n"); status != unzipcmd.ExitUsage || stdout != "" ||
			first != "unzip:  invalid option -- '^'" {
			t.Errorf("unzip -o^: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
		}

		return
	}

	for _, flags := range [][]string{{"-o^"}, {"-^", "-o"}} {
		archive, out = same(t)

		status, _, stderr := run(t, append(flags, archive, "-d", out)...)
		if status != unzipcmd.ExitOK || stderr != "" || !slices.Equal(under(t, out), []string{"a\x05b", "ab"}) {
			t.Errorf("unzip %v: exit %d, stderr %q, created %q", flags, status, stderr, under(t, out))
		}
	}

	archive, out = ending(t)

	want := []string{"\x05", "after.txt", "kept.txt", "made/", "made/\x05/", "sub/", "sub/\x06\x07"}

	status, _, stderr := run(t, "-^o", archive, "-d", out)
	if status != unzipcmd.ExitOK || stderr != "" || !slices.Equal(under(t, out), want) {
		t.Errorf("unzip -^o: exit %d, stderr %q, created %q", status, stderr, under(t, out))
	}
}

// TestContractBytesThatDoNotPrintAsInfoZIP: Info-ZIP creates the same files
// with the same status, and for the names it creates without the bytes
// writes the same lines. A name with 255 is left out of this: Apple's build
// keeps the byte under a UTF-8 locale. Where a name is printed with such a
// byte in it, in the words for a name that ends with nothing and on a line
// under -^, Info-ZIP writes it another way, and the lines are not compared.
func TestContractBytesThatDoNotPrintAsInfoZIP(t *testing.T) {
	t.Parallel()

	for _, tc := range unprintings() {
		if strings.Contains(tc.name, "\xff") {
			continue
		}

		archive, out := one(t, tc.name)
		theirOut := filepath.Join(filepath.Dir(out), "theirs")

		wantStatus, wantStdout, wantStderr := theirs(t, "-o", archive, "-d", theirOut)

		status, stdout, stderr := run(t, "-o", archive, "-d", out)
		if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout || stderr != wantStderr ||
			!slices.Equal(under(t, out), under(t, theirOut)) {
			t.Errorf(
				"%q: exit %d\nstdout %q\nstderr %q\ncreated %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q\ncreated %q",
				tc.name,
				status,
				stdout,
				stderr,
				under(t, out),
				wantStatus,
				wantStdout,
				wantStderr,
				under(t, theirOut),
			)
		}
	}

	for _, tc := range []struct {
		archive func(*testing.T) (string, string)
		flags   string
	}{
		{same, "-o"},
		{same, "-n"},
		{same, "-o^"},
		{ending, "-o"},
		{ending, "-qo"},
		{ending, "-jo"},
		{ending, "-^o"},
	} {
		archive, out := tc.archive(t)
		theirOut := filepath.Join(filepath.Dir(out), "theirs")

		wantStatus, _, _ := theirs(t, tc.flags, archive, "-d", theirOut)

		status, _, _ := run(t, tc.flags, archive, "-d", out)
		if status != wantStatus || !slices.Equal(under(t, out), under(t, theirOut)) {
			t.Errorf("unzip %s: exit %d, created %q; Info-ZIP: exit %d, created %q",
				tc.flags, status, under(t, out), wantStatus, under(t, theirOut))
		}
	}
}
