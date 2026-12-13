package tarcmd_test

import (
	"archive/tar"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// dotted is an archive of a tree as `tar -c .` names it, "./" before every
// name, with a hard link in it, and of names with a "." further in.
func dotted(t *testing.T) []byte {
	t.Helper()

	return crafted(t,
		&tar.Header{Typeflag: tar.TypeDir, Name: "./", Mode: 0o755},
		&tar.Header{Typeflag: tar.TypeDir, Name: "./a/", Mode: 0o755},
		&tar.Header{Typeflag: tar.TypeReg, Name: "./a/b", Mode: 0o644},
		&tar.Header{Typeflag: tar.TypeLink, Name: "./a/h", Linkname: "./a/b", Mode: 0o644},
		&tar.Header{Typeflag: tar.TypeReg, Name: "././c", Mode: 0o644},
		&tar.Header{Typeflag: tar.TypeReg, Name: "d/./e", Mode: 0o644},
		&tar.Header{Typeflag: tar.TypeReg, Name: "f/g/i", Mode: 0o644},
	)
}

// under is the slash names of all there is below dir, sorted.
func under(t *testing.T, dir string) []string {
	t.Helper()

	var found []string

	err := filepath.WalkDir(dir, func(name string, _ fs.DirEntry, err error) error {
		if err != nil || name == dir {
			return err
		}

		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}

		found = append(found, filepath.ToSlash(rel))

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	slices.Sort(found)

	return found
}

// TestContractStripComponentsCountsDot: a "." is a component as any other
// to --strip-components, so a tree archived as "." loses one level per
// component after its "./", as it does with GNU tar. An entry with no
// component left is skipped and not named; a hard link's target is
// stripped as the names are.
func TestContractStripComponentsCountsDot(t *testing.T) {
	t.Parallel()

	for strip, want := range map[string]struct{ left, named []string }{
		"1": {
			[]string{"a", "a/b", "a/h", "c", "e", "g", "g/i"},
			[]string{"./a/", "./a/b", "./a/h", "././c", "d/./e", "f/g/i"},
		},
		"2": {
			[]string{"b", "c", "e", "h", "i"},
			[]string{"./a/b", "./a/h", "././c", "d/./e", "f/g/i"},
		},
		"3": {nil, nil},
	} {
		for _, flags := range []string{"-xvf", "-xvPf"} {
			dir := t.TempDir()
			stdout, stderr := mustRun(t, dotted(t), flags, "-", "--strip-components", strip, "-C", dir)

			if got := under(t, dir); !slices.Equal(got, want.left) {
				t.Errorf("%s, %s components: left %q; want %q", flags, strip, got, want.left)
			}

			if got := strings.Fields(stdout); !slices.Equal(got, want.named) || stderr != "" {
				t.Errorf("%s, %s components: named %q, %q; want %q", flags, strip, got, stderr, want.named)
			}
		}
	}

	dir := t.TempDir()
	mustRun(t, dotted(t), "-xf", "-", "--strip-components=1", "-C", dir)

	file, err := os.Stat(filepath.Join(dir, "a", "b"))
	if err != nil {
		t.Fatal(err)
	}

	link, err := os.Stat(filepath.Join(dir, "a", "h"))
	if err != nil {
		t.Fatal(err)
	}

	if !os.SameFile(file, link) {
		t.Error("the hard link is not a link to the file its stripped target names")
	}
}

// rooted is archives whose names start from the root, by the number of
// components to strip from them that leaves "f", and "h" its hard link.
func rooted(t *testing.T) map[string][]byte {
	t.Helper()

	return map[string][]byte{
		"1": crafted(t,
			&tar.Header{Typeflag: tar.TypeReg, Name: "/top/f", Mode: 0o644},
			&tar.Header{Typeflag: tar.TypeLink, Name: "/top/h", Linkname: "/top/f", Mode: 0o644},
		),
		"2": crafted(t,
			&tar.Header{Typeflag: tar.TypeReg, Name: "//top/./f", Mode: 0o644},
			&tar.Header{Typeflag: tar.TypeLink, Name: "/top/sub/h", Linkname: "/top/sub/f", Mode: 0o644},
		),
	}
}

// TestContractStripComponentsLeavesARelativeName: under -P a name from the
// root is extracted from the root, but what --strip-components leaves of
// one is no such name. It is extracted under -C's directory, and a hard
// link's target is found there.
func TestContractStripComponentsLeavesARelativeName(t *testing.T) {
	t.Parallel()

	for strip, archive := range rooted(t) {
		dir := t.TempDir()

		_, stderr := mustRun(t, archive, "-xPf", "-", "--strip-components", strip, "-C", dir)
		if got := under(t, dir); !slices.Equal(got, []string{"f", "h"}) || stderr != "" {
			t.Errorf("%s components: left %q, %q; want f and h", strip, got, stderr)
		}
	}
}

// TestContractInteropStripComponents: GNU tar leaves the same names of the
// same archive, and names the same entries, for each number of components.
func TestContractInteropStripComponents(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)

	for _, strip := range []string{"1", "2", "3"} {
		for _, flags := range []string{"-xvf", "-xvPf"} {
			ours, theirs := t.TempDir(), t.TempDir()
			args := []string{flags, "-", "--strip-components", strip, "-C"}

			stdout, _ := mustRun(t, dotted(t), append(args, ours)...)

			status, gnu, stderr := gnuWith(t, system, string(dotted(t)), append(args, theirs)...)
			if status != 0 {
				t.Fatalf("GNU tar %s, %s components: exit %d, %q", flags, strip, status, stderr)
			}

			if mine, their := under(t, ours), under(t, theirs); !slices.Equal(mine, their) {
				t.Errorf("%s, %s components: left %q; GNU tar's %q", flags, strip, mine, their)
			}

			if stdout != gnu {
				t.Errorf("%s, %s components: named %q; GNU tar's %q", flags, strip, stdout, gnu)
			}
		}
	}

	for strip, archive := range rooted(t) {
		dir := t.TempDir()

		status, _, stderr := gnuWith(t, system, string(archive), "-xPf", "-", "--strip-components", strip, "-C", dir)
		if got := under(t, dir); status != 0 || !slices.Equal(got, []string{"f", "h"}) {
			t.Errorf("GNU tar -P, %s components: exit %d, left %q, %q", strip, status, got, stderr)
		}
	}
}
