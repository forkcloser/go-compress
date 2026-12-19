package unzipcmd_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// terminated is the members of an archive for each place a NUL byte stands
// in a name: in its middle, at its end, before a slash, after one in a
// directory entry's, in two names that are one without what follows it,
// after dots that are then a part of their own, and among names that have
// none.
func terminated() map[string][]member {
	file := func(name string) member { return member{name: name, data: name[:1] + "\n", store: true} }

	return map[string][]member{
		"middle":    {file("a\x00b")},
		"end":       {file("d\x00")},
		"slash":     {file("g\x00/h")},
		"directory": {{name: "j/\x00k/"}},
		"twins":     {file("m\x00x"), {name: "m\x00y", data: "second\n", store: true}},
		"dots":      {file("..\x00/p")},
		"dot":       {file(".\x00q")},
		"among":     {file("ok"), file("n\x00o"), file("tail")},
	}
}

// TestContractANameEndsAtItsFirstNUL: a member's name ends at its first NUL
// byte, as it does to Info-ZIP: the member is listed, tested, matched by a
// pattern and created under what stands before it. The name was taken
// whole: listed and tested with the byte, and created without it alone, or
// under -^ not created, no system taking such a name.
func TestContractANameEndsAtItsFirstNUL(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	archive := build(t, filepath.Join(dir, "a.zip"), terminated()["middle"]...)
	out := filepath.Join(dir, "out")

	status, stdout, stderr := run(t, "-l", archive)
	if status != unzipcmd.ExitOK || !strings.Contains(stdout, "   a\n") || strings.Contains(stdout, "\x00") ||
		stderr != "" {
		t.Errorf("-l: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	status, stdout, stderr = run(t, "-t", archive)
	if status != unzipcmd.ExitOK || stderr != "" ||
		!strings.Contains(stdout, fmt.Sprintf("%11s: %-22s   OK\n", "testing", "a")) {
		t.Errorf("-t: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	lines := "Archive:  " + archive + "\n" + fmt.Sprintf("%11s: %-22s  \n", "extracting", out+"/a")

	for _, option := range []string{"-o", "-o^"} {
		if option == "-o^" && filepath.Separator != '/' {
			continue
		}

		status, stdout, stderr = run(t, option, archive, "a", "-d", out)
		if status != unzipcmd.ExitOK || stdout != lines || stderr != "" || !slices.Equal(under(t, out), []string{"a"}) {
			t.Errorf(
				"unzip %s: exit %d\nstdout %q\nstderr %q\ncreated %q",
				option,
				status,
				stdout,
				stderr,
				under(t, out),
			)
		}
	}

	if status, _, stderr = run(t, "-o", archive, "a?b", "-d", out); status != unzipcmd.ExitNoMatch {
		t.Errorf("a pattern for the name with the byte: exit %d, stderr %q", status, stderr)
	}
}

// TestContractTwoNamesThatAreOneUpToANUL: two members whose names differ
// after a NUL byte are one file, the second's.
func TestContractTwoNamesThatAreOneUpToANUL(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	archive := build(t, filepath.Join(dir, "a.zip"), terminated()["twins"]...)
	out := filepath.Join(dir, "out")

	status, _, stderr := run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitOK || stderr != "" || !slices.Equal(under(t, out), []string{"m"}) ||
		readFile(t, filepath.Join(out, "m")) != "second\n" {
		t.Errorf("exit %d, stderr %q, created %q", status, stderr, under(t, out))
	}
}

// TestContractANameWithANULAsInfoZIP: Info-ZIP lists and tests the same
// names, and writes the same lines and creates the same files, with the
// same status.
func TestContractANameWithANULAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, members := range terminated() {
		for _, option := range []string{"-l", "-t", "-o", "-oj", "-oq"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				dir := t.TempDir()
				archive := build(t, filepath.Join(dir, "a.zip"), members...)

				if !strings.Contains(option, "o") {
					wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

					status, stdout, stderr := run(t, option, archive)
					if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
						t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
							status, stdout, stderr, wantStatus, wantStdout, wantStderr)
					}

					return
				}

				out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

				wantStatus, wantStdout, wantStderr := theirs(t, option, archive, "-d", theirOut)
				wantStdout = asTheSource(t, wantStdout)

				status, stdout, stderr := run(t, option, archive, "-d", out)
				if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout ||
					stderr != wantStderr || !slices.Equal(under(t, out), under(t, theirOut)) {
					t.Errorf(
						"exit %d\nstdout %q\nstderr %q\ncreated %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q\ncreated %q",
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
			})
		}
	}
}
