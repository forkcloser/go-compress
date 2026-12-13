package tarcmd_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// TestContractAProgramThatFails: a compression program that exits with a
// status other than 0, or dies of a signal, is said in GNU tar's line and
// nothing else: "Child returned status N", "Child died with signal N". No
// name stands before it, the program's or the archive's, and no word of
// what tar was doing with the archive; the run is fatal, status 2.
func TestContractAProgramThatFails(t *testing.T) {
	t.Parallel()

	const fatal = "tar: Error is not recoverable: exiting now\n"

	programs := map[string]string{}

	if _, err := exec.LookPath("false"); err == nil {
		programs["false"] = "tar: Child returned status 1\n" + fatal
	}

	if runtime.GOOS != "windows" { // the filters are shell scripts
		programs[exitingFilter] = "tar: Child returned status 3\n" + fatal
		programs[dyingFilter] = "tar: Child died with signal 15\n" + fatal
	}

	if len(programs) == 0 {
		t.Skip("no program to run that fails")
	}

	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "f"), bytes.Repeat([]byte("content "), 100000), 0o600); err != nil {
		t.Fatal(err)
	}

	for program, want := range programs {
		for _, args := range [][]string{
			{"-t", "-I", program},
			{"-tf", "-", "-I", program},
			{"-tv", "--use-compress-program=" + program},
			{"-x", "-I", program, "-C", t.TempDir()},
			{"-c", "-I", program, "-C", src, "f"},
			{"-cf", filepath.Join(t.TempDir(), "out.tar"), "-I", program, "-C", src, "f"},
			{"-cf", filepath.Join(t.TempDir(), "none.tar"), "-I", program, "-T", os.DevNull},
		} {
			var out, diag bytes.Buffer

			status := tarcmd.Run(args, bytes.NewReader(twoMembers(t)), &out, &diag, "test")
			if status != tarcmd.ExitError || diag.String() != want {
				t.Errorf("tar %v: exit %d, stderr %q; want 2 and %q", args, status, diag.String(), want)
			}
		}
	}
}
