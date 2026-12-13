package tarcmd_test

import (
	"archive/tar"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Two directories' times.
const (
	childTime  = 1_000_000_000
	parentTime = 1_500_000_000
)

// eitherOrder are two archives of the directory "priv", which no one may
// search once it has its mode, and of "priv/sub": one lists "priv/sub"
// first, the other "priv".
func eitherOrder(t *testing.T) [][]byte {
	t.Helper()

	child := &tar.Header{Typeflag: tar.TypeDir, Name: "priv/sub/", Mode: 0o750, ModTime: time.Unix(childTime, 0)}
	parent := &tar.Header{Typeflag: tar.TypeDir, Name: "priv/", Mode: 0o600, ModTime: time.Unix(parentTime, 0)}

	return [][]byte{crafted(t, child, parent), crafted(t, parent, child)}
}

// orderedDirs are the mode and time of "priv" under dir, and then, "priv"
// opened again, of "priv/sub".
func orderedDirs(t *testing.T, dir string) (parent, child os.FileInfo) {
	t.Helper()

	parent, err := os.Stat(filepath.Join(dir, "priv"))
	if err != nil {
		t.Fatal(err)
	}

	if err = os.Chmod(filepath.Join(dir, "priv"), 0o755); err != nil {
		t.Fatal(err)
	}

	child, err = os.Stat(filepath.Join(dir, "priv", "sub"))
	if err != nil {
		t.Fatal(err)
	}

	return parent, child
}

// TestContractDirectoryFinishedAfterItsContent: a directory is given its
// mode after the directories in it, whether its entry comes before theirs
// or after: each gets its own mode and time, which one could not once its
// parent lets no one in.
func TestContractDirectoryFinishedAfterItsContent(t *testing.T) {
	t.Parallel()

	left := os.ModePerm
	if runtime.GOOS != "windows" {
		left = umaskLeaves(t)
	}

	for index, option := range []string{"-xf", "-xpf", "-xf", "-xpf"} {
		archive, dir := eitherOrder(t)[index/2], emptied(t)

		if _, stderr := mustRun(t, archive, option, "-", "-C", dir); stderr != "" {
			t.Errorf("%s: stderr %q", option, stderr)
		}

		parent, child := orderedDirs(t, dir)

		if got, want := child.ModTime(), time.Unix(childTime, 0); !got.Equal(want) {
			t.Errorf("%s, priv/sub: time %v, want %v", option, got, want)
		}

		if got, want := parent.ModTime(), time.Unix(parentTime, 0); !got.Equal(want) {
			t.Errorf("%s, priv: time %v, want %v", option, got, want)
		}

		if runtime.GOOS == "windows" {
			continue // a directory has no permission bits there
		}

		wantParent, wantChild := os.FileMode(0o600), os.FileMode(0o750)
		if option == "-xf" {
			wantParent, wantChild = wantParent&left, wantChild&left
		}

		if parent.Mode().Perm() != wantParent || child.Mode().Perm() != wantChild {
			t.Errorf("%s: modes %v and %v, want %v and %v",
				option, parent.Mode().Perm(), child.Mode().Perm(), wantParent, wantChild)
		}
	}
}

// TestContractInteropDirectoryFinishedAfterItsContent: GNU tar leaves the
// same modes and times.
func TestContractInteropDirectoryFinishedAfterItsContent(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	archive := filepath.Join(t.TempDir(), "order.tar")

	for index, option := range []string{"-xf", "-xpf", "-xf", "-xpf"} {
		if err := os.WriteFile(archive, eitherOrder(t)[index/2], 0o644); err != nil {
			t.Fatal(err)
		}

		ours, theirs := emptied(t), emptied(t)

		mustRun(t, nil, option, archive, "-C", ours)
		gnu(t, system, option, archive, "-C", theirs)

		parent, child := orderedDirs(t, ours)
		theirParent, theirChild := orderedDirs(t, theirs)

		for _, pair := range [][2]os.FileInfo{{parent, theirParent}, {child, theirChild}} {
			if pair[0].Mode() != pair[1].Mode() || !pair[0].ModTime().Equal(pair[1].ModTime()) {
				t.Errorf("%s, %s: %v at %v; GNU tar: %v at %v", option, pair[0].Name(),
					pair[0].Mode(), pair[0].ModTime(), pair[1].Mode(), pair[1].ModTime())
			}
		}
	}
}
