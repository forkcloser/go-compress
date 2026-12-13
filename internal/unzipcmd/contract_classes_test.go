package unzipcmd_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// classNames are names with the characters a pattern gives a meaning to.
func classNames() []string {
	return []string{
		`a.c`,
		`b.h`,
		`d.f`,
		`makefile`,
		`a[x`,
		`a]x`,
		`a-x`,
		`ax`,
		`a*x`,
		`a?x`,
		`a\x`,
		`ab`,
		`abc`,
		`a!c`,
		`a^c`,
		`azc`,
		`a.c\`,
		`x\.c`,
		`[`,
		`]`,
		`-`,
		`a\`,
		`\`,
		`dir/e.c`,
	}
}

// classPatterns are patterns with a bracket list or a backslash, and the
// names of classNames each selects, sorted. They are what Info-ZIP's unzip
// selects: a list is characters and ranges, "!" or "^" first takes what the
// list does not name, a dash first is a dash, a backslash makes the next
// character one, in a list or out of it. A character before a dash starts
// a range and is nothing by itself, so a dash that ends a list leaves it
// and the dash naming nothing. A bracket nothing closes and a backslash
// that ends the pattern match no name.
func classPatterns() map[string]string {
	return map[string]string{
		`*.[fch]`:   `a.c b.h d.f dir/e.c x\.c`,
		`[ab]*`:     `a!c a*x a-x a.c a.c\ a?x a[x a\ a\x a]x a^c ab abc ax azc b.h`,
		`a[a-c]c`:   `abc`,
		`a[!a-c]c`:  `a!c a.c a^c azc`,
		`a[^a-c]c`:  `a!c a.c a^c azc`,
		`a[]x`:      ``,
		`a[]]x`:     ``,
		`a[\]]x`:    `a]x`,
		`a[[]x`:     `a[x`,
		`a\[x`:      `a[x`,
		`a\*x`:      `a*x`,
		`a\?x`:      `a?x`,
		`a\\x`:      `a\x`,
		`a[-]x`:     `a-x`,
		`a[a-]x`:    ``,
		`a[-a]x`:    `a-x`,
		`a[b-a]c`:   ``,
		`a[`:        ``,
		`*[`:        ``,
		`a\`:        ``,
		`a[*]x`:     `a*x`,
		`a[?]x`:     `a?x`,
		`a[!]c`:     `a!c a.c a^c abc azc`,
		`a[^]c`:     `a!c a.c a^c abc azc`,
		`[[]`:       `[`,
		`[]]`:       ``,
		`[\]]`:      `]`,
		`[-]`:       `-`,
		`?[.]c`:     `a.c`,
		`a[.-b]*`:   `a.c a.c\ a?x a[x a\ a\x a]x a^c ab abc`,
		`a[x-]x`:    ``,
		`a[\--z]x`:  `a-x a?x a[x a\x a]x`,
		`a[a\-z]x`:  `a-x`,
		`*[ch]`:     `a!c a.c a^c abc azc b.h dir/e.c x\.c`,
		`*.[!c]`:    `b.h d.f`,
		`a[a-b^]c`:  `a^c abc`,
		`a[\!b]c`:   `a!c abc`,
		`a[\^b]c`:   `a^c abc`,
		`a[!\!-b]c`: `azc`,
	}
}

// afterStar are patterns with a backslash after a "*", and what each
// selects: the backslash makes the next character one there as anywhere.
// Info-ZIP's unzip compares what follows the last "*" of a pattern with
// the end of the name as it is written, backslash included, when no "*",
// "?" or "[" is left in it: against the rule its own match.c states.
func afterStar() map[string]string {
	return map[string]string{
		`*\.c`:  `a.c dir/e.c x\.c`,
		`*\[x`:  `a[x`,
		`*a\[x`: `a[x`,
		`*\`:    ``,
	}
}

func classArchive(t *testing.T) string {
	t.Helper()

	members := []member{}
	for _, name := range classNames() {
		members = append(members, member{name: name, data: "1"})
	}

	return build(t, filepath.Join(t.TempDir(), "classes.zip"), members...)
}

// sortedNames is the names a short listing shows, sorted.
func sortedNames(stdout string) string {
	names := strings.Fields(listed(stdout))
	slices.Sort(names)

	return strings.Join(names, " ")
}

// TestContractPatternClasses: a member pattern takes a bracket list and a
// backslash, each as classPatterns and afterStar say, and one that selects
// nothing is status 11.
func TestContractPatternClasses(t *testing.T) {
	t.Parallel()

	archive := classArchive(t)

	for _, table := range []map[string]string{classPatterns(), afterStar()} {
		for pattern, want := range table {
			status, stdout, _ := run(t, "-l", archive, pattern)

			wantStatus := unzipcmd.ExitOK
			if want == "" {
				wantStatus = unzipcmd.ExitNoMatch
			}

			if got := sortedNames(stdout); got != want || status != wantStatus {
				t.Errorf("%s selects %q, exit %d; want %q, exit %d", pattern, got, status, want, wantStatus)
			}
		}
	}

	// An exclude is a pattern too.
	status, stdout, _ := run(t, "-l", archive, "*.[fch]", "-x", `*[!c]`)
	if got, want := sortedNames(stdout), `a.c dir/e.c x\.c`; got != want || status != unzipcmd.ExitOK {
		t.Errorf("*.[fch] less *[!c] selects %q, exit %d; want %q", got, status, want)
	}
}

// TestContractPatternClassesAsInfoZIP: each pattern of classPatterns
// selects what it selects for the Info-ZIP unzip, with the same status.
func TestContractPatternClassesAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive := classArchive(t)

	for pattern := range classPatterns() {
		theirStatus, theirStdout, _ := theirs(t, "-l", archive, pattern)
		status, stdout, _ := run(t, "-l", archive, pattern)

		if got, want := sortedNames(stdout), sortedNames(theirStdout); got != want || status != theirStatus {
			t.Errorf("%s selects %q, exit %d; Info-ZIP's %q, exit %d", pattern, got, status, want, theirStatus)
		}
	}
}
