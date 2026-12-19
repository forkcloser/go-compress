package tarcmd_test

import (
	"archive/tar"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// unquotedName is a name as tar is given it, the member it names, and that
// member as the listing prints it in the C locale.
type unquotedName struct{ given, member, listed string }

// unquoted are names with every escape GNU tar reads, octal digits one to
// three, and the backslashes that stand for themselves.
func unquoted() []unquotedName {
	return []unquotedName{
		{"plain", "plain", "plain"},
		{`new\nline`, "new\nline", `new\nline`},
		{`a\ab\bc\fd\r`, "a\ab\bc\fd\r", `a\ab\bc\fd\r`},
		{`e\tf\vg`, "e\tf\vg", `e\tf\vg`},
		{`back\\slash`, `back\slash`, `back\\slash`},
		{`\\n`, `\n`, `\\n`},
		{`del\?`, "del\x7f", `del\177`},
		{`del\177`, "del\x7f", `del\177`},
		{`one\1`, "one\x01", `one\001`},
		{`one\01`, "one\x01", `one\001`},
		{`one\001`, "one\x01", `one\001`},
		{`\1417`, "a7", "a7"},
		{`eight\18`, "eight\x018", `eight\0018`},
		{`caf\303\251`, "café", `caf\303\251`},
		{"café", "café", `caf\303\251`},
		{`kept\q`, `kept\q`, `kept\\q`},
		{`last\`, `last\`, `last\\`},
	}
}

// unquotedArchive holds one file for each member of unquoted, in a file.
func unquotedArchive(t *testing.T) string {
	t.Helper()

	var (
		headers []*tar.Header
		held    []string
	)

	for _, name := range unquoted() {
		if !slices.Contains(held, name.member) {
			held = append(held, name.member)
			headers = append(headers, &tar.Header{Typeflag: tar.TypeReg, Name: name.member, Mode: 0o644})
		}
	}

	path := filepath.Join(t.TempDir(), "a.tar")
	writeFile(t, path, string(crafted(t, headers...)), 0o644)

	return path
}

// TestContractNamesGivenAreUnquoted: a member named for --list or
// --extract, on the command line or in a -T file, is read as GNU tar reads
// it: a backslash before a letter C gives a character, before "?" or before
// one to three octal digits is that character, two are one, and a backslash
// before anything else is itself. So the name the listing prints for a
// member is a name that selects it.
//
//nolint:paralleltest // the environment it sets is the whole program's
func TestContractNamesGivenAreUnquoted(t *testing.T) {
	archive := unquotedArchive(t)

	for _, name := range unquoted() {
		list := filepath.Join(t.TempDir(), "list")
		writeFile(t, list, name.given+"\n", 0o644)

		for how, args := range map[string][]string{"named": {name.given}, "-T": {"-T", list}} {
			if got := inLocale(t, "C", nil, append([]string{"-tf", archive}, args...)...); got != name.listed+"\n" {
				t.Errorf("%s %q takes %q, want %q", how, name.given, got, name.listed)
			}
		}
	}

	dir := t.TempDir()
	mustRun(t, nil, "-xf", archive, "-C", dir, `\1417`)

	if got := readFile(t, filepath.Join(dir, "a7")); got != "a7" {
		t.Errorf(`-x \1417 extracts %q to a7`, got)
	}
}

// TestContractListingSelectsItsMembers: what --list prints, given back as a
// -T file, names every member of the archive, whatever its name holds.
//
//nolint:paralleltest // the environment it sets is the whole program's
func TestContractListingSelectsItsMembers(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "a.tar")
	writeFile(t, archive, string(quotedArchive(t)), 0o644)

	for locale := range locales() {
		listing := inLocale(t, locale, nil, "-tf", archive)

		status, again, stderr := run(t, []byte(listing), "-tf", archive, "-T", "-")
		if status != tarcmd.ExitOK || again != listing {
			t.Errorf("in %s the listing selects, exit %d\n%s%s\nof\n%s", locale, status, again, stderr, listing)
		}
	}
}

// TestContractNoNameHoldsANul: a \0 makes a name no member and no file has,
// where GNU tar ends the name at it and takes the member named by what
// comes before.
func TestContractNoNameHoldsANul(t *testing.T) {
	t.Parallel()

	archive := crafted(t, &tar.Header{Typeflag: tar.TypeReg, Name: "a", Mode: 0o644})

	status, stdout, stderr := run(t, archive, "-t", `a\0b`)
	if status != tarcmd.ExitError || stdout != "" || !strings.Contains(stderr, "Not found in archive") {
		t.Errorf(`-t a\0b: exit %d, lists %q, says %q`, status, stdout, stderr)
	}

	status, _, stderr = run(t, nil, "-cf", filepath.Join(t.TempDir(), "a.tar"), "-C", t.TempDir(), `a\0b`)
	if status != tarcmd.ExitError || !strings.Contains(stderr, "Cannot stat") {
		t.Errorf(`-c a\0b: exit %d, says %q`, status, stderr)
	}
}

// TestContractFilesGivenAreUnquoted: the files --create is given, on the
// command line and in a -T file, are unquoted the same, and archived under
// the names they have.
func TestContractFilesGivenAreUnquoted(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("a file's name on Windows holds no control character, and a backslash there separates")
	}

	src := t.TempDir()
	given := []string{`new\nline`, `back\\slash`, `caf\303\251`, `kept\q`}
	want := []string{"new\nline", `back\slash`, "café", `kept\q`}

	for _, name := range want {
		writeFile(t, filepath.Join(src, name), "x", 0o644)
	}

	list := filepath.Join(t.TempDir(), "list")
	writeFile(t, list, strings.Join(given, "\n")+"\n", 0o644)

	for how, args := range map[string][]string{"named": given, "-T": {"-T", list}} {
		archive, _ := mustRun(t, nil, append([]string{"-c", "-C", src}, args...)...)
		if got := names(t, []byte(archive)); !slices.Equal(got, want) {
			t.Errorf("%s: archived %q, want %q", how, got, want)
		}
	}
}

// TestContractWindowsFilesAreNotUnquoted: on Windows a backslash in the
// name of a file --create is given separates the elements of its path, and
// is the start of no escape.
func TestContractWindowsFilesAreNotUnquoted(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "windows" {
		t.Skip("a backslash separates the elements of a path on Windows alone")
	}

	src := t.TempDir()
	if err := os.Mkdir(filepath.Join(src, "new"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(src, "new", "table"), "x", 0o644)

	list := filepath.Join(t.TempDir(), "list")
	writeFile(t, list, `new\table`+"\n", 0o644)

	for how, args := range map[string][]string{"named": {`new\table`}, "-T": {"-T", list}} {
		archive, _ := mustRun(t, nil, append([]string{"-c", "-C", src}, args...)...)
		if got := names(t, []byte(archive)); !slices.Equal(got, []string{"new/table"}) {
			t.Errorf("%s: archived %q, want new/table", how, got)
		}
	}
}

// TestContractInteropUnquotedNames: GNU tar takes the same members for the
// same names given, and its listing of the archive names every member of
// it to this command, as this command's does to GNU tar.
//
//nolint:paralleltest // the environment it sets is the whole program's
func TestContractInteropUnquotedNames(t *testing.T) {
	system := gnuTar(t)
	archive := unquotedArchive(t)

	theirs := func(stdin string, args ...string) string {
		cmd := exec.CommandContext(t.Context(), system, args...)

		cmd.Env = append(os.Environ(), "LC_ALL=C")
		cmd.Stdin = strings.NewReader(stdin)

		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("GNU tar %s: %v", strings.Join(args, " "), err)
		}

		return string(out)
	}

	for _, name := range unquoted() {
		if got := theirs("", "-tf", archive, name.given); got != name.listed+"\n" {
			t.Errorf("GNU tar takes %q for %q, and this command %q", got, name.given, name.listed)
		}
	}

	names := filepath.Join(t.TempDir(), "names.tar")
	writeFile(t, names, string(quotedArchive(t)), 0o644)

	listing := inLocale(t, "C", nil, "-tf", names)
	if got := theirs(listing, "-tf", names, "-T", "-"); got != listing {
		t.Errorf("GNU tar takes of this command's listing\n%s\nof\n%s", got, listing)
	}

	if _, got, stderr := run(t, []byte(theirs("", "-tf", names)), "-tf", names, "-T", "-"); got != listing {
		t.Errorf("this command takes of GNU tar's listing\n%s%s\nof\n%s", got, stderr, listing)
	}
}
