//go:build unix

package tarcmd_test

// Unix alone: Windows has no umask to make a directory through.

import (
	"archive/tar"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// modes is the permissions of everything under root, by its slash name.
func modes(t *testing.T, root string) map[string]fs.FileMode {
	t.Helper()

	found := map[string]fs.FileMode{}

	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == root {
			return err
		}

		info, err := entry.Info()
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}

		found[filepath.ToSlash(rel)] = info.Mode().Perm()

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return found
}

// TestContractDirectoriesNoEntryDescribes: a directory the archive has no
// entry for, made because an entry lies under it, is made as any directory
// is: with everything the umask lets through. It does not take the mode of
// the entry it was made for, a directory's included, and -p, which is about
// what the archive says, changes nothing of it. Under two umasks, one of
// them none at all, and held to GNU tar where there is one. Not in
// parallel: the umask is the whole program's.
//
//nolint:paralleltest // the umask it sets is the whole program's
func TestContractDirectoriesNoEntryDescribes(t *testing.T) {
	when := time.Unix(1_700_000_000, 0)
	archive := filepath.Join(t.TempDir(), "implied.tar")

	writeFile(t, archive, string(crafted(t,
		&tar.Header{Name: "a/b/c.txt", Typeflag: tar.TypeReg, Mode: 0o644, ModTime: when},
		&tar.Header{Name: "d/e/", Typeflag: tar.TypeDir, Mode: 0o700, ModTime: when},
	)), 0o600)

	for _, mask := range []int{0, 0o027} {
		t.Run(fmt.Sprintf("umask %03o", mask), func(t *testing.T) {
			old := syscall.Umask(mask)
			defer syscall.Umask(old)

			left := ^fs.FileMode(mask)

			for _, flags := range []string{"-xf", "-xpf"} {
				file := fs.FileMode(0o644)
				if flags == "-xf" {
					file &= left
				}

				want := map[string]fs.FileMode{
					"a":         0o777 & left,
					"a/b":       0o777 & left,
					"a/b/c.txt": file,
					"d":         0o777 & left,
					"d/e":       0o700,
				}

				out := t.TempDir()
				mustRun(t, nil, flags, archive, "-C", out)

				got := modes(t, out)
				if !maps.Equal(got, want) {
					t.Errorf("tar %s made %v, want %v", flags, got, want)
				}

				t.Run("as GNU tar "+flags, func(t *testing.T) {
					system := gnuTar(t)

					reference := t.TempDir()
					gnu(t, system, flags, archive, "-C", reference)

					if theirs := modes(t, reference); !maps.Equal(got, theirs) {
						t.Errorf("made %v, GNU tar %v", got, theirs)
					}
				})
			}
		})
	}
}
