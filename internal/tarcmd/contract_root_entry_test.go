package tarcmd_test

import (
	"archive/tar"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// ownRoot is an archive of a tree archived as ".": the entry of the
// directory itself, "./" or "." as named, with a mode and a time, and a
// file in it.
func ownRoot(t *testing.T, named string, when time.Time) []byte {
	t.Helper()

	return crafted(t,
		&tar.Header{Typeflag: tar.TypeDir, Name: named, Mode: 0o750, ModTime: when},
		&tar.Header{Typeflag: tar.TypeReg, Name: "./f", Mode: 0o644, ModTime: when},
	)
}

// private is a directory to extract into that nobody else reads.
func private(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	return dir
}

// TestContractOwnDirectoryEntry: the entry of the archived directory
// itself, "./", is the directory extracted into, and that one gets what
// any directory with an entry gets: its time unless -m, its mode under -p,
// and its mode less the umask without. An entry of that name that is no
// directory is nothing to extract.
func TestContractOwnDirectoryEntry(t *testing.T) {
	t.Parallel()

	when := time.Date(2020, time.January, 2, 3, 4, 5, 0, time.UTC)

	for _, named := range []string{"./", ".", ".//./"} {
		for flag, want := range map[string]os.FileMode{"-p": 0o750, "--no-same-permissions": 0o750 & umaskLeaves(t)} {
			dir := private(t)
			mustRun(t, ownRoot(t, named, when), flag, "-xf", "-", "-C", dir)

			info, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}

			if runtime.GOOS != "windows" && info.Mode().Perm() != want {
				t.Errorf("%q, %s: the directory is left %v; want %v", named, flag, info.Mode().Perm(), want)
			}

			if !info.ModTime().Equal(when) {
				t.Errorf("%q, %s: the directory's time is %v; want %v", named, flag, info.ModTime(), when)
			}
		}

		dir := private(t)
		mustRun(t, ownRoot(t, named, when), "-xmf", "-", "-C", dir)

		if info, err := os.Stat(dir); err != nil || info.ModTime().Equal(when) {
			t.Errorf("%q, -m: the directory's time is the entry's, %v", named, err)
		}
	}

	dir := private(t)
	link := crafted(t, &tar.Header{Typeflag: tar.TypeSymlink, Name: ".", Linkname: "elsewhere", ModTime: when})

	if _, stderr := mustRun(t, link, "-xpf", "-", "-C", dir); stderr != "" {
		t.Errorf("a link named as the directory: %q", stderr)
	}

	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}

	if !info.IsDir() || info.ModTime().Equal(when) {
		t.Errorf("a link named as the directory left it %v, %v", info.Mode(), info.ModTime())
	}

	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Errorf("a link named as the directory left it %v", info.Mode())
	}
}

// topped is an archive of a directory, with a mode and a time, and a file
// in it.
func topped(t *testing.T, top string, when time.Time) []byte {
	t.Helper()

	return crafted(t,
		&tar.Header{Typeflag: tar.TypeDir, Name: top, Mode: 0o750, ModTime: when},
		&tar.Header{Typeflag: tar.TypeReg, Name: top + "f", Mode: 0o644, ModTime: when},
	)
}

// TestContractStrippedToNothing: an entry --strip-components leaves no name
// of is no entry of the directory extracted into, with -P or without. It is
// skipped, the directory keeps its mode and its time, and -v does not name
// it.
func TestContractStrippedToNothing(t *testing.T) {
	t.Parallel()

	when := time.Date(2020, time.January, 2, 3, 4, 5, 0, time.UTC)

	for _, top := range []string{"top/", "./", "top"} {
		for _, flags := range []string{"-xvpf", "-xvpPf"} {
			dir := private(t)
			stdout, _ := mustRun(t, topped(t, top, when), flags, "-", "--strip-components=1", "-C", dir)

			if slices.Contains(strings.Split(stdout, "\n"), top) {
				t.Errorf("%q, %s: -v names the entry: %q", top, flags, stdout)
			}

			info, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}

			if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
				t.Errorf("%q, %s: the directory is left %v", top, flags, info.Mode().Perm())
			}

			if info.ModTime().Equal(when) {
				t.Errorf("%q, %s: the directory has the entry's time", top, flags)
			}
		}
	}
}

// TestContractInteropOwnDirectoryEntry: GNU tar leaves the directory it
// extracts the same archive into with the same mode and the same time.
func TestContractInteropOwnDirectoryEntry(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("a Windows directory has no permission bits to compare")
	}

	system := gnuTar(t)
	when := time.Date(2020, time.January, 2, 3, 4, 5, 0, time.UTC)

	same := func(archive []byte, args ...string) (string, string) {
		t.Helper()

		ours, theirs := private(t), private(t)

		stdout, _ := mustRun(t, archive, append(args, "-C", ours)...)

		status, gnu, stderr := gnuWith(t, system, string(archive), append(args, "-C", theirs)...)
		if status != 0 {
			t.Fatalf("GNU tar %v: exit %d, %q", args, status, stderr)
		}

		mine, err := os.Stat(ours)
		if err != nil {
			t.Fatal(err)
		}

		their, err := os.Stat(theirs)
		if err != nil {
			t.Fatal(err)
		}

		if mine.Mode() != their.Mode() || mine.ModTime().Equal(when) != their.ModTime().Equal(when) {
			t.Errorf("%v: %v, %v; GNU tar's %v, %v", args, mine.Mode(), mine.ModTime(), their.Mode(), their.ModTime())
		}

		return stdout, gnu
	}

	for _, flag := range []string{"-p", "--no-same-permissions", "-m"} {
		same(ownRoot(t, "./", when), flag, "-xf", "-")
	}

	for _, flags := range []string{"-xpf", "-xpPf"} {
		for _, top := range []string{"top/", "./", "top"} {
			same(topped(t, top, when), flags, "-", "--strip-components=1")
		}

		if ours, theirs := same(topped(t, "top/", when), "-v", flags, "-", "--strip-components=1"); ours != theirs {
			t.Errorf("-v %s of a stripped tree prints %q; GNU tar's %q", flags, ours, theirs)
		}
	}
}
