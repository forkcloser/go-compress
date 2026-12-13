package tarcmd_test

import (
	"archive/tar"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// described is the options that archive a directory, a file in it and,
// where one can be made, a symbolic link, the same on every run: by name,
// with one owner and one time.
func described(t *testing.T) []string {
	t.Helper()

	src := t.TempDir()

	if err := os.Mkdir(filepath.Join(src, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(src, "dir", "file"), "content\n", 0o640)

	options := []string{
		"--sort=name", "--mtime=2025-01-01 00:00:00", "--owner=0", "--group=0", "--numeric-owner", "-C", src, "dir",
	}

	if runtime.GOOS == "windows" { // a symbolic link needs a privilege there
		return options
	}

	if err := os.Symlink("dir/file", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}

	return append(options, "link")
}

// TestContractVerboseTwice: a second -v prints, of each entry archived or
// extracted, the line -tv lists it by, where one -v prints its name; on
// standard output, or on standard error when the archive is written there.
// A third changes nothing, and -tvv lists what -tv does. The line is the
// entry's: under --mtime its time is the one the entry is given, where GNU
// tar prints the file's own.
func TestContractVerboseTwice(t *testing.T) {
	t.Parallel()

	options := described(t)
	archive := filepath.Join(t.TempDir(), "a.tar")

	names, _ := mustRun(t, nil, append([]string{"-cvf", archive}, options...)...)
	if want := "dir/\ndir/file\n"; !strings.HasPrefix(names, want) {
		t.Fatalf("-cv prints %q; want it to begin with %q", names, want)
	}

	long, _ := mustRun(t, nil, "-tvf", archive)
	if want := " 0/0               8 2025-01-01 00:00 dir/file\n"; !strings.Contains(long, want) {
		t.Fatalf("-tv lists %q; want %q in it", long, want)
	}

	for _, flags := range []string{"-cvvf", "-cvvvf"} {
		stdout, stderr := mustRun(t, nil, append([]string{flags, archive}, options...)...)
		if stdout != long || stderr != "" {
			t.Errorf("%s prints %q, %q; want the lines of -tv, %q", flags, stdout, stderr, long)
		}
	}

	stdout, stderr := mustRun(t, nil, append([]string{"-c", "-v", "--verbose"}, options...)...)
	if stderr != long || stdout != readFile(t, archive) {
		t.Errorf("-c -v --verbose prints %q on standard error; want %q, and the archive", stderr, long)
	}

	for flags, want := range map[string]string{"-xvf": names, "-xvvf": long, "-xvvvf": long, "-tvvf": long} {
		stdout, stderr := mustRun(t, nil, flags, archive, "-C", t.TempDir())
		if stdout != want || stderr != "" {
			t.Errorf("%s prints %q, %q; want %q", flags, stdout, stderr, want)
		}
	}
}

// throughAbove is the options that archive a file and a directory of the
// tree above, each named through "..", and the names the two are given by,
// in the order of their entries: "top", "sub/other/" and "sub/other/g".
func throughAbove(t *testing.T) (options, given []string) {
	t.Helper()

	return []string{
			"--sort=name", "--mtime=2025-01-01 00:00:00", "--owner=0", "--group=0", "--numeric-owner",
			"-C", filepath.Join(above(t), "sub"), "../top", "../sub/other",
		},
		[]string{"../top", "../sub/other/", "../sub/other/g"}
}

// TestContractVerboseTwiceNamesAFileAsGiven: the line a second -v prints
// of a file archived names it as one -v does, by the name it was given by,
// where the archive holds that name's safer suffix; the rest of the line
// is the one -tv lists the entry by.
func TestContractVerboseTwiceNamesAFileAsGiven(t *testing.T) {
	t.Parallel()

	options, given := throughAbove(t)
	archive := filepath.Join(t.TempDir(), "a.tar")

	stdout, stderr := mustRun(t, nil, append([]string{"-cvvf", archive}, options...)...)

	listed, _ := mustRun(t, nil, "-tvf", archive)
	lines := strings.SplitAfter(listed, "\n")

	var want strings.Builder

	for index, entry := range []string{"top", "sub/other/", "sub/other/g"} {
		if !strings.HasSuffix(lines[index], " "+entry+"\n") {
			t.Fatalf("-tv lists %q; want %s on line %d", listed, entry, index+1)
		}

		want.WriteString(strings.TrimSuffix(lines[index], entry+"\n") + given[index] + "\n")
	}

	if stdout != want.String() || stderr != removing("../") {
		t.Errorf("-cvv prints %q, %q; want %q, %q", stdout, stderr, want.String(), removing("../"))
	}
}

// TestContractVerboseTwiceNamesOwners: the lines -xvv prints name the owner
// as those of -tv do: by the names the entry carries, and by its numbers
// under --numeric-owner.
func TestContractVerboseTwiceNamesOwners(t *testing.T) {
	t.Parallel()

	archive := crafted(t, &tar.Header{
		Typeflag: tar.TypeReg, Name: "file", Mode: 0o644, Uid: 1234, Gid: 5678, Uname: "nobody", Gname: "nogroup",
	})

	for _, owners := range [][]string{nil, {"--numeric-owner"}} {
		listed, _ := mustRun(t, archive, append([]string{"-tvf", "-"}, owners...)...)

		want := " nobody/nogroup "
		if owners != nil {
			want = " 1234/5678 "
		}

		if !strings.Contains(listed, want) {
			t.Fatalf("-tv %v lists %q; want %q in it", owners, listed, want)
		}

		args := append([]string{"-xvvf", "-", "--no-same-owner", "-C", t.TempDir()}, owners...)
		if stdout, _ := mustRun(t, archive, args...); stdout != listed {
			t.Errorf("-xvv %v prints %q; want %q", owners, stdout, listed)
		}
	}
}

// ownTimes is options less --mtime: archiving under it, GNU tar's line of
// a file gives the file's own time, and the two are compared where they
// print the same one.
func ownTimes(options []string) []string {
	return slices.DeleteFunc(slices.Clone(options), func(option string) bool {
		return strings.HasPrefix(option, "--mtime=")
	})
}

// TestContractInteropVerboseTwice: GNU tar prints the same lines for the
// same tree, archiving it and extracting it, and for files named through
// "..", archiving them.
func TestContractInteropVerboseTwice(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	options := ownTimes(described(t))

	ours, theirs := filepath.Join(t.TempDir(), "ours.tar"), filepath.Join(t.TempDir(), "theirs.tar")

	created, _ := mustRun(t, nil, append([]string{"-cvvf", ours}, options...)...)

	_, stdout, stderr := gnuWith(t, system, "", append([]string{"-cvvf", theirs}, options...)...)
	if stdout != created {
		t.Errorf("GNU tar -cvv prints\n%s%s\nwant\n%s", stdout, stderr, created)
	}

	extracted, _ := mustRun(t, nil, "-xvvf", ours, "-C", t.TempDir())

	_, stdout, stderr = gnuWith(t, system, "", "-xvvf", ours, "-C", t.TempDir())
	if stdout != extracted {
		t.Errorf("GNU tar -xvv prints\n%s%s\nwant\n%s", stdout, stderr, extracted)
	}

	options, _ = throughAbove(t)
	options = ownTimes(options)

	created, said := mustRun(t, nil, append([]string{"-cvvf", ours}, options...)...)

	_, stdout, stderr = gnuWith(t, system, "", append([]string{"-cvvf", theirs}, options...)...)
	if stdout != created || ofMembers(stderr) != said {
		t.Errorf("GNU tar -cvv prints\n%s%s\nwant\n%s%s", stdout, stderr, created, said)
	}
}
