package tarcmd_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// three is a directory of three files, a, b and c.
func three(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	for _, name := range []string{"a", "b", "c"} {
		writeFile(t, filepath.Join(dir, name), name+"\n", 0o644)
	}

	return dir
}

// TestContractFilesFromStdin: -T - takes the names from standard input, to
// create, to list and to extract.
func TestContractFilesFromStdin(t *testing.T) {
	t.Parallel()

	dir, out := three(t), t.TempDir()
	archive := filepath.Join(t.TempDir(), "a.tar")

	mustRun(t, []byte("a\nc\n"), "-c", "-f", archive, "-C", dir, "-T", "-")

	if got := names(t, []byte(readFile(t, archive))); !slices.Equal(got, []string{"a", "c"}) {
		t.Errorf("-c -T -: the archive has %q, want a and c", got)
	}

	// The archive on standard output, the names on standard input.
	piped, _ := mustRun(t, []byte("b\n"), "-c", "-C", dir, "--files-from=-")
	if got := names(t, []byte(piped)); !slices.Equal(got, []string{"b"}) {
		t.Errorf("-c --files-from=- to standard output: the archive has %q, want b", got)
	}

	if listed, _ := mustRun(t, []byte("c\n"), "-t", "-f", archive, "-T", "-"); listed != "c\n" {
		t.Errorf("-t -T -: listed %q, want c", listed)
	}

	mustRun(t, []byte("a\n"), "-x", "-f", archive, "-C", out, "-T", "-")

	if got := readFile(t, filepath.Join(out, "a")); got != "a\n" {
		t.Errorf("-x -T -: a is %q", got)
	}

	if _, err := os.Stat(filepath.Join(out, "c")); err == nil {
		t.Error("-x -T - extracted c, which standard input did not name")
	}
}

// twoReaders is a run in which two options read standard input, and the
// first line of what GNU tar says of it.
type twoReaders struct {
	args []string
	want string
}

func stdinTwice(archive, dir string) []twoReaders {
	const withArchive = "tar: Options '-f' and '-T' both want standard input"

	return []twoReaders{
		{[]string{"-t", "-f", "-", "-T", "-"}, withArchive},
		{[]string{"-x", "-f", "-", "-C", dir, "-T", "-"}, withArchive},
		{
			[]string{"-c", "-f", archive, "-C", dir, "-T", "-", "-T", "-"},
			"tar: Options '-T' and '-T' both want standard input",
		},
	}
}

// TestContractOneReaderOfStdin: standard input is one stream; a run that
// asks it for two things, names twice or names and the archive, is a usage
// error, in GNU tar's words.
func TestContractOneReaderOfStdin(t *testing.T) {
	t.Parallel()

	dir := three(t)

	// With no archive named, the archive is standard input.
	rows := append(stdinTwice(filepath.Join(t.TempDir(), "a.tar"), dir),
		twoReaders{[]string{"-t", "-T", "-"}, "tar: Options '-f' and '-T' both want standard input"})

	for _, row := range rows {
		status, stdout, stderr := run(t, []byte("a\n"), row.args...)
		if first, _, _ := strings.Cut(stderr, "\n"); status != tarcmd.ExitUsage || stdout != "" || first != row.want {
			t.Errorf("tar %s: exit %d, stdout %q, stderr %q; want a usage error, %q",
				strings.Join(row.args, " "), status, stdout, stderr, row.want)
		}
	}
}

// gnuWith runs GNU tar with that standard input, under the name "tar": it
// starts its diagnostics with the name it is run as.
func gnuWith(t *testing.T, tar, stdin string, args ...string) (status int, stdout, stderr string) {
	t.Helper()

	var out, diag bytes.Buffer

	cmd := exec.CommandContext(t.Context(), tar, args...)
	cmd.Args[0] = "tar"
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(stdin), &out, &diag

	if err := cmd.Run(); err != nil {
		exit, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			t.Fatalf("GNU tar %s: %v", strings.Join(args, " "), err)
		}

		status = exit.ExitCode()
	}

	return status, out.String(), diag.String()
}

// TestContractInteropFilesFromStdin: GNU tar takes the names from standard
// input the same, and refuses the same runs in the same words.
func TestContractInteropFilesFromStdin(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	dir := three(t)
	ours, theirs := filepath.Join(t.TempDir(), "ours.tar"), filepath.Join(t.TempDir(), "theirs.tar")

	mustRun(t, []byte("a\nc\n"), "-c", "-f", ours, "-C", dir, "-T", "-")

	if status, _, stderr := gnuWith(t, system, "a\nc\n", "-c", "-f", theirs, "-C", dir, "-T", "-"); status != 0 {
		t.Fatalf("GNU tar -c -T -: exit %d\n%s", status, stderr)
	}

	got, want := names(t, []byte(readFile(t, ours))), names(t, []byte(readFile(t, theirs)))
	if !slices.Equal(got, want) {
		t.Errorf("-c -T -: the archive has %q, GNU tar's %q", got, want)
	}

	listed, _ := mustRun(t, []byte("c\n"), "-t", "-f", theirs, "-T", "-")
	if _, wantListed, _ := gnuWith(t, system, "c\n", "-t", "-f", theirs, "-T", "-"); listed != wantListed {
		t.Errorf("-t -T -: listed %q, GNU tar %q", listed, wantListed)
	}

	for _, row := range stdinTwice(ours, dir) {
		_, _, stderr := run(t, []byte("a\n"), row.args...)
		first, _, _ := strings.Cut(stderr, "\n")

		wantStatus, _, wantStderr := gnuWith(t, system, "a\n", row.args...)
		if wantFirst, _, _ := strings.Cut(wantStderr, "\n"); wantStatus == 0 || first != wantFirst {
			t.Errorf("tar %s: stderr %q; GNU tar: exit %d, stderr %q",
				strings.Join(row.args, " "), stderr, wantStatus, wantStderr)
		}
	}
}
