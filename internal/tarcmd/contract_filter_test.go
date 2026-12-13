package tarcmd_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// childFailed is what is said of a compression program that exits with
// that status.
func childFailed(status string) string {
	return "tar: Child returned status " + status + "\ntar: Error is not recoverable: exiting now\n"
}

// filters are programs that pass their input on, each on its own terms:
// "reads" when its one argument is -d, "writes" when it has none, "tuned"
// when it is given --fast and then, to read, -d; any of them exits with
// status 9 otherwise. "late" passes everything on and then exits with
// status 3. Not on Windows: they are shell scripts.
func filters(t *testing.T) map[string]string {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("the filters are shell scripts")
	}

	dir := t.TempDir()
	out := map[string]string{}

	for name, script := range map[string]string{
		"reads":  `[ "$#" = 1 ] && [ "$1" = -d ] || exit 9` + "\nexec cat\n",
		"writes": `[ "$#" = 0 ] || exit 9` + "\nexec cat\n",
		"tuned":  `[ "$1" = --fast ] || exit 9` + "\n" + `[ "$#" = 1 ] || [ "$#$2" = 2-d ] || exit 9` + "\nexec cat\n",
		"late":   "cat\nexit 3\n",
	} {
		out[name] = filepath.Join(dir, name)

		if err := os.WriteFile(out[name], []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	return out
}

// TestContractProgramIsGivenDashDToRead: --use-compress-program is run as
// it is given to write an archive, and with -d after its own arguments to
// read one, as GNU tar runs it.
func TestContractProgramIsGivenDashDToRead(t *testing.T) {
	t.Parallel()

	filter := filters(t)
	src := tree(t)
	plain, _ := mustRun(t, nil, "-cf", "-", "-C", src, "hello.txt", "sub")
	want := names(t, []byte(plain))

	for _, row := range []struct {
		program string
		read    bool
		create  bool
	}{
		{filter["reads"], true, false},
		{filter["writes"], false, true},
		{filter["tuned"] + " --fast", true, true},
		{filter["tuned"], false, false},
	} {
		status, stdout, stderr := run(t, []byte(plain), "-t", "-I", row.program)

		switch {
		case row.read && (status != tarcmd.ExitOK || !slices.Equal(lines([]byte(stdout)), want)):
			t.Errorf("tar -t -I %q: exit %d, listed %q, said %q", row.program, status, stdout, stderr)
		case !row.read && (status != tarcmd.ExitError || stderr != childFailed("9")):
			t.Errorf("tar -t -I %q: exit %d, said %q; want 2 and %q", row.program, status, stderr, childFailed("9"))
		}

		status, stdout, stderr = run(t, nil, "-c", "-I", row.program, "-C", src, "hello.txt", "sub")

		switch {
		case row.create && (status != tarcmd.ExitOK || stdout != plain):
			t.Errorf("tar -c -I %q: exit %d, said %q, wrote %q", row.program, status, stderr, names(t, []byte(stdout)))
		case !row.create && (status != tarcmd.ExitError || stderr != childFailed("9")):
			t.Errorf("tar -c -I %q: exit %d, said %q; want 2 and %q", row.program, status, stderr, childFailed("9"))
		}
	}
}

// TestContractProgramThatFailsAtItsEnd: a compression program that passes
// the whole archive on and then exits with a status other than 0 fails the
// run all the same, after everything it gave was listed, extracted or
// written.
func TestContractProgramThatFailsAtItsEnd(t *testing.T) {
	t.Parallel()

	late := filters(t)["late"]
	src := tree(t)
	plain, _ := mustRun(t, nil, "-cf", "-", "-C", src, "hello.txt", "sub")

	status, stdout, stderr := run(t, []byte(plain), "-t", "-I", late)
	if status != tarcmd.ExitError || stderr != childFailed("3") ||
		!slices.Equal(lines([]byte(stdout)), names(t, []byte(plain))) {
		t.Errorf("tar -t: exit %d, listed %q, said %q", status, stdout, stderr)
	}

	dst := t.TempDir()

	status, _, stderr = run(t, []byte(plain), "-x", "-I", late, "-C", dst)
	if status != tarcmd.ExitError || stderr != childFailed("3") {
		t.Errorf("tar -x: exit %d, said %q", status, stderr)
	}

	if got := readFile(t, filepath.Join(dst, "sub", "deep", "data.bin")); len(got) != 70000 {
		t.Errorf("tar -x left %d bytes of the last member", len(got))
	}

	status, stdout, stderr = run(t, nil, "-c", "-I", late, "-C", src, "hello.txt", "sub")
	if status != tarcmd.ExitError || stderr != childFailed("3") || stdout != plain {
		t.Errorf("tar -c: exit %d, said %q, wrote %q", status, stderr, names(t, []byte(stdout)))
	}
}

// TestContractInteropProgram: GNU tar runs the same programs the same way
// and ends the same runs with the same status and words. The archive is
// read from a file, which GNU tar gives the program as its input: from a
// pipe GNU tar feeds the program itself, and what it says of one that
// exits before it reads depends on whether its write or the program's end
// comes first. Writing through such a program is left out on that ground.
func TestContractInteropProgram(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	filter := filters(t)
	src := tree(t)
	archive := filepath.Join(t.TempDir(), "plain.tar")

	mustRun(t, nil, "-cf", archive, "-C", src, "hello.txt", "sub")

	runs := [][]string{}

	for _, program := range []string{
		filter["reads"], filter["writes"], filter["tuned"] + " --fast", filter["tuned"], filter["late"],
	} {
		runs = append(runs, []string{"-tf", archive, "-I", program})
	}

	for _, program := range []string{filter["writes"], filter["tuned"] + " --fast", filter["late"]} {
		runs = append(runs, []string{"-c", "-I", program, "-C", src, "hello.txt", "sub"})
	}

	for _, args := range runs {
		status, stdout, stderr := run(t, nil, args...)
		theirStatus, theirStdout, theirStderr := gnuWith(t, system, "", args...)

		if status != theirStatus || stderr != theirStderr {
			t.Errorf("tar %v: exit %d, %q; GNU tar exit %d, %q", args, status, stderr, theirStatus, theirStderr)
		}

		if args[0] == "-tf" && stdout != theirStdout {
			t.Errorf("tar %v listed %q, GNU tar %q", args, stdout, theirStdout)
		}
	}
}
