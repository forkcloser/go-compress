package tarcmd_test

import (
	"archive/tar"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// inTheWay are what a run may find at the name of a directory entry: a
// symbolic link to a directory beside it, one to a directory elsewhere, one
// to nothing, and a file.
func inTheWay() []string {
	return []string{"link inside", "link outside", "link to nothing", "file"}
}

// overDir is an archive of the directory "l" and a file in it.
func overDir(t *testing.T) []byte {
	t.Helper()

	return crafted(t,
		&tar.Header{Typeflag: tar.TypeDir, Name: "l/", Mode: 0o755},
		&tar.Header{Typeflag: tar.TypeReg, Name: "l/f", Mode: 0o644})
}

// planted is a directory to extract into with what, one of inTheWay, at the
// name "l", and the directory a link there points to, if it points to one.
func planted(t *testing.T, what string) (dir, target string) {
	t.Helper()

	dir = t.TempDir()
	name := filepath.Join(dir, "l")

	var err error

	switch what {
	case "link inside":
		target = filepath.Join(dir, "real")
		if err = os.Mkdir(target, 0o755); err == nil {
			err = os.Symlink("real", name)
		}
	case "link outside":
		target = t.TempDir()
		err = os.Symlink(target, name)
	case "link to nothing":
		err = os.Symlink("nowhere", name)
	default:
		err = os.WriteFile(name, []byte("old"), 0o644)
	}

	if err != nil {
		t.Fatal(err)
	}

	return dir, target
}

// leftAt is what a run left: whether "l" is a directory of its own, whether
// the file is in it, and the names in the directory a link pointed to.
func leftAt(t *testing.T, dir, target string) (isDir, hasFile bool, inTarget []string) {
	t.Helper()

	info, err := os.Lstat(filepath.Join(dir, "l"))
	if err != nil {
		t.Fatal(err)
	}

	_, err = os.Lstat(filepath.Join(dir, "l", "f"))
	hasFile = err == nil

	if target != "" {
		entries, err := os.ReadDir(target)
		if err != nil {
			t.Fatal(err)
		}

		for _, entry := range entries {
			inTarget = append(inTarget, entry.Name())
		}
	}

	return info.IsDir(), hasFile, inTarget
}

// TestContractDirectoryOverWhatIsNotOne: what stands at a directory entry's
// name and is not a directory is replaced by the directory, a symbolic link
// to a directory too: the entry is not extracted through the link, into
// what it points to, inside the directory extracted into or outside it.
func TestContractDirectoryOverWhatIsNotOne(t *testing.T) {
	t.Parallel()

	archive := overDir(t)

	for _, what := range inTheWay() {
		dir, target := planted(t, what)

		if _, stderr := mustRun(t, archive, "-xf", "-", "-C", dir); stderr != "" {
			t.Errorf("%s: stderr %q", what, stderr)
		}

		isDir, hasFile, inTarget := leftAt(t, dir, target)
		if !isDir || !hasFile || len(inTarget) != 0 {
			t.Errorf("%s: a directory: %t, with its file: %t, in the link's target: %v", what, isDir, hasFile, inTarget)
		}
	}
}

// TestContractDirectoryOverWhatCannotGo: when what stands at the name
// cannot be removed, the entry fails for that reason and the run goes on.
func TestContractDirectoryOverWhatCannotGo(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("nothing here keeps this user from removing a file")
	}

	dir := t.TempDir()
	parent := filepath.Join(dir, "sub")

	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(parent, "l"), "old", 0o644)

	if err := os.Chmod(parent, 0o555); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })

	archive := crafted(t,
		&tar.Header{Typeflag: tar.TypeDir, Name: "sub/l/", Mode: 0o755},
		&tar.Header{Typeflag: tar.TypeReg, Name: "after", Mode: 0o644})

	status, _, stderr := run(t, archive, "-xf", "-", "-C", dir)

	want := "tar: sub/l/: Cannot mkdir: Permission denied\n" +
		"tar: Exiting with failure status due to previous errors\n"
	if status != tarcmd.ExitError || stderr != want {
		t.Errorf("exit %d, stderr %q; want exit %d, %q", status, stderr, tarcmd.ExitError, want)
	}

	if got := readFile(t, filepath.Join(parent, "l")); got != "old" {
		t.Errorf("the file in the way is %q", got)
	}

	if got := readFile(t, filepath.Join(dir, "after")); got != "after" {
		t.Errorf("the member after it is %q", got)
	}
}

// TestContractInteropDirectoryOverWhatIsNotOne: GNU tar leaves the same.
func TestContractInteropDirectoryOverWhatIsNotOne(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	archive := filepath.Join(t.TempDir(), "over.tar")

	if err := os.WriteFile(archive, overDir(t), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, what := range inTheWay() {
		ours, ourTarget := planted(t, what)
		theirs, theirTarget := planted(t, what)

		mustRun(t, nil, "-xf", archive, "-C", ours)
		gnu(t, system, "-xf", archive, "-C", theirs)

		isDir, hasFile, inTarget := leftAt(t, ours, ourTarget)
		wantDir, wantFile, wantInTarget := leftAt(t, theirs, theirTarget)

		if isDir != wantDir || hasFile != wantFile || !slices.Equal(inTarget, wantInTarget) {
			t.Errorf("%s: a directory: %t, with its file: %t, in the link's target: %v; GNU tar: %t, %t, %v",
				what, isDir, hasFile, inTarget, wantDir, wantFile, wantInTarget)
		}
	}
}
