package unzipcmd_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// optionNames are the members of the archive optionNamed builds: names that
// are option words among them, and one that begins as -d does.
func optionNames() []string {
	return []string{"-d", "-data", "-o", "-q", "-t", "-x", "out", "x", "y"}
}

// optionNamed is an archive of those members, each holding its name, with
// only the DOS times, which read the same wherever they are listed.
func optionNamed(t *testing.T) string {
	t.Helper()

	zone := time.Local //nolint:gosmopolitan // the DOS fields are local time
	when := time.Date(2024, time.May, 6, 7, 8, 10, 0, zone)

	var members []member
	for _, name := range optionNames() {
		members = append(members, member{name: name, data: name, dosOnly: true, when: when})
	}

	return build(t, filepath.Join(t.TempDir(), "names.zip"), members...)
}

// but is optionNames without those given.
func but(dropped ...string) []string {
	return slices.DeleteFunc(optionNames(), func(name string) bool { return slices.Contains(dropped, name) })
}

// operandLine is a command line around an archive's name, the members a
// listing then shows, and the status.
type operandLine struct {
	before, after []string
	listed        []string
	status        int
}

// operandLines are command lines whose words after the archive's name are
// names, option words among them, with "-x" and "-d" where Info-ZIP reads
// them.
func operandLines() []operandLine {
	all, none, into := optionNames(), []string(nil), []string{"-d", "out"}

	return []operandLine{
		{after: nil, listed: all},
		{after: []string{"x"}, listed: []string{"x"}},
		{after: []string{"-q"}, listed: []string{"-q"}},
		{after: []string{"-o"}, listed: []string{"-o"}},
		{after: []string{"-t"}, listed: []string{"-t"}},
		{after: []string{"x", "-q"}, listed: []string{"-q", "x"}},
		{after: []string{"-l"}, listed: none, status: unzipcmd.ExitNoMatch},
		// -x opens the excludes, where it stands after the archive alone.
		{after: []string{"-x", "x"}, listed: but("x")},
		{after: []string{"-x", "-q"}, listed: but("-q")},
		{after: []string{"x", "y", "-x", "x"}, listed: []string{"y"}},
		{after: []string{"-x", "x", "-x"}, listed: but("x", "-x")},
		{after: []string{"x", "-x"}, listed: []string{"x"}},
		{after: []string{"-x"}, listed: all},
		{before: []string{"-x"}, after: []string{"x"}, listed: []string{"x"}},
		{before: []string{"-x"}, listed: all},
		// The first word that begins with -d is the directory, its rest or
		// the next word; one after it is a name.
		{after: []string{"-data"}, listed: all},
		{after: []string{"-dout"}, listed: all},
		{after: []string{"-d", "out", "x"}, listed: []string{"x"}},
		{after: into, listed: all},
		{after: []string{"-d", "out", "-x", "x"}, listed: but("x")},
		{after: []string{"-d", "out", "-d"}, listed: []string{"-d"}},
		{after: []string{"-dout", "-data"}, listed: []string{"-data"}},
		{after: []string{"-x", "x", "-d", "out"}, listed: but("x")},
		{after: []string{"x", "-d", "out"}, listed: []string{"x"}},
		{before: into, after: []string{"-d"}, listed: []string{"-d"}},
		{before: into, after: []string{"-data"}, listed: []string{"-data"}},
		{before: []string{"-dout"}, after: []string{"x", "-x", "x"}, listed: none, status: unzipcmd.ExitNoMatch},
	}
}

// arguments are a line's words for a listing of archive.
func (l operandLine) arguments(archive string) []string {
	return slices.Concat([]string{"-l"}, l.before, []string{archive}, l.after)
}

// listedNames are the members a listing shows, sorted.
func listedNames(listing string) []string {
	var names []string

	for line := range strings.Lines(listing) {
		if fields := strings.Fields(line); len(fields) == 4 && strings.Contains(fields[2], ":") {
			names = append(names, fields[3])
		}
	}

	slices.Sort(names)

	return names
}

// TestContractWordsAfterTheArchiveAreNames: options end at the archive's
// name. A word after it is a member's name, or an exclude after -x, an
// option's letter or not, and -d there gives the directory once.
func TestContractWordsAfterTheArchiveAreNames(t *testing.T) {
	t.Parallel()

	archive := optionNamed(t)

	for _, line := range operandLines() {
		args := line.arguments(archive)

		status, stdout, _ := run(t, args...)
		if got := listedNames(stdout); status != line.status || !slices.Equal(got, line.listed) {
			t.Errorf("unzip %v: exit %d, lists %v; want exit %d, %v", args[1:], status, got, line.status, line.listed)
		}
	}
}

// TestContractWordsAfterTheArchiveAsInfoZIP: the same lines give Info-ZIP's
// status and both its streams.
func TestContractWordsAfterTheArchiveAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive := optionNamed(t)

	for _, line := range operandLines() {
		args := line.arguments(archive)

		wantStatus, wantStdout, wantStderr := theirs(t, args...)

		// A listing's dates are in the order this command writes them.
		wantStdout = monthFirst(wantStdout)

		if status, stdout, stderr := run(
			t,
			args...,
		); status != wantStatus || stdout != wantStdout ||
			stderr != wantStderr {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				args[1:], status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}
	}
}

// TestContractAnOptionAfterTheArchiveReplacesNothing: "unzip archive -o x"
// extracts the members "-o" and "x" and is not told to replace: the file
// that stands at x stays.
func TestContractAnOptionAfterTheArchiveReplacesNothing(t *testing.T) {
	t.Parallel()

	archive, dir := optionNamed(t), t.TempDir()

	if err := os.WriteFile(filepath.Join(dir, "x"), []byte("standing"), 0o600); err != nil {
		t.Fatal(err)
	}

	run(t, "-q", "-d", dir, archive, "-o", "x")

	if got := readFile(t, filepath.Join(dir, "x")); got != "standing" {
		t.Errorf("the file at x is %q", got)
	}

	if got := readFile(t, filepath.Join(dir, "-o")); got != "-o" {
		t.Errorf("the member -o is %q", got)
	}
}

// TestContractNamesAfterTheDirectoryStayInTheirList: a name after the
// directory -d gives belongs to the list -d stands in, members or excludes.
// Info-ZIP ends the list at -d and reads nothing of what follows, without a
// word: this command does not drop what it was given.
func TestContractNamesAfterTheDirectoryStayInTheirList(t *testing.T) {
	t.Parallel()

	archive := optionNamed(t)

	for _, line := range []operandLine{
		{after: []string{"x", "-d", "out", "y"}, listed: []string{"x", "y"}},
		{after: []string{"x", "-dout", "y"}, listed: []string{"x", "y"}},
		{after: []string{"-x", "x", "-d", "out", "y"}, listed: but("x", "y")},
	} {
		args := line.arguments(archive)

		status, stdout, _ := run(t, args...)
		if got := listedNames(stdout); status != line.status || !slices.Equal(got, line.listed) {
			t.Errorf("unzip %v: exit %d, lists %v; want exit %d, %v", args[1:], status, got, line.status, line.listed)
		}
	}
}
