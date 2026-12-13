package tarcmd_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// TestContractEmptyMember: an empty member names no file, whatever -C is in
// force. It is never the directory it would be relative to.
func TestContractEmptyMember(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(dir, "inner", "f"), "found", 0o644)

	for name, args := range map[string][]string{
		"-C":           {"-cf", "-", "-C", dir, ""},
		"-C, then -C":  {"-cf", "-", "-C", dir, "-C", "inner", ""},
		"-P and -C":    {"-cPf", "-", "-C", dir, ""},
		"after a file": {"-cf", "-", "-C", dir, "inner", ""},
	} {
		status, stdout, stderr := run(t, nil, args...)
		if status != tarcmd.ExitError || !strings.Contains(stderr, "tar: : Cannot stat: ") {
			t.Errorf("%s: exit %d, %q; want the empty member not found", name, status, stderr)
		}

		want := []string(nil)
		if name == "after a file" {
			want = []string{"inner/", "inner/f"}
		}

		if got := names(t, []byte(stdout)); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s: entries %q; want %q", name, got, want)
		}
	}
}

// TestContractEmptyDirectory: an empty -C is a usage error in every mode,
// before anything is read or written. It is never the directory before it.
func TestContractEmptyDirectory(t *testing.T) {
	source := t.TempDir()
	writeFile(t, filepath.Join(source, "x"), "extracted", 0o644)

	archive, _ := mustRun(t, nil, "-cf", "-", "-C", source, "x")

	dir := t.TempDir()
	t.Chdir(dir)

	for name, args := range map[string][]string{
		"extraction":             {"-xf", "-", "-C", ""},
		"extraction, -C before":  {"-xf", "-", "-C", dir, "-C", ""},
		"extraction, -P":         {"-xPf", "-", "-C", ""},
		"extraction, long":       {"-xf", "-", "--directory", ""},
		"extraction, long and =": {"-xf", "-", "--directory="},
		"extraction, old style":  {"xfC", "-", ""},
		"creation":               {"-cf", "out.tar", "-C", "", "x"},
		"listing":                {"-tf", "-", "-C", ""},
	} {
		status, stdout, stderr := run(t, []byte(archive), args...)
		if status != tarcmd.ExitUsage || !strings.Contains(stderr, "option -C requires a directory") {
			t.Errorf("%s: exit %d, %q; want a usage error", name, status, stderr)
		}

		if stdout != "" {
			t.Errorf("%s: wrote %q", name, stdout)
		}
	}

	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 0 {
		t.Errorf("the working directory holds %v, %v; want nothing written", left, err)
	}
}
