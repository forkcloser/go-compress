package tarcmd_test

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// dashedNames are files named as options are, the last one as an option
// that wants a value and has none.
func dashedNames() []string {
	return []string{"-v", "--exclude=-v", "-C"}
}

// dashed is a directory of those files.
func dashed(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	for _, name := range dashedNames() {
		writeFile(t, filepath.Join(dir, name), name, 0o644)
	}

	return dir
}

// TestContractDoubleDashEndsTheOptions: every word after "--" is a member's
// name, whatever it begins with: files named as options are archived, listed
// and extracted by those names, and none of them is taken as the option.
func TestContractDoubleDashEndsTheOptions(t *testing.T) {
	t.Parallel()

	src := dashed(t)
	archive := filepath.Join(t.TempDir(), "a.tar")

	_, stderr := mustRun(t, nil, append([]string{"-cf", archive, "-C", src, "--"}, dashedNames()...)...)
	if stderr != "" {
		t.Errorf("tar -c -- %q said %q", dashedNames(), stderr)
	}

	if got := names(t, []byte(readFile(t, archive))); !slices.Equal(got, dashedNames()) {
		t.Errorf("tar -c -- %q archived %q", dashedNames(), got)
	}

	for _, name := range dashedNames() {
		if stdout, _ := mustRun(t, nil, "-tf", archive, "--", name); stdout != name+"\n" {
			t.Errorf("tar -t -- %s listed %q", name, stdout)
		}

		dst := t.TempDir()
		mustRun(t, nil, "-xf", archive, "-C", dst, "--", name)

		if got := found(t, dst); !slices.Equal(got, []string{name}) {
			t.Errorf("tar -x -- %s extracted %q", name, got)
		}
	}
}

// TestContractInteropDoubleDash: GNU tar archives and lists the same names
// after "--".
func TestContractInteropDoubleDash(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	src := dashed(t)
	args := append([]string{"-cf", "-", "-C", src, "--"}, dashedNames()...)

	archive := gnu(t, system, args...)
	stdout, _ := mustRun(t, nil, args...)

	if ours, theirs := names(t, []byte(stdout)), names(t, archive); !slices.Equal(ours, theirs) {
		t.Errorf("tar -c -- %q archived %q, GNU tar %q", dashedNames(), ours, theirs)
	}

	file := filepath.Join(t.TempDir(), "a.tar")
	writeFile(t, file, string(archive), 0o644)

	for _, name := range dashedNames() {
		ours, _ := mustRun(t, nil, "-tf", file, "--", name)

		if theirs := string(gnu(t, system, "-tf", file, "--", name)); ours != theirs {
			t.Errorf("tar -t -- %s listed %q, GNU tar %q", name, ours, theirs)
		}
	}
}

// TestContractValueAttachedToACluster: a short option takes its value from
// the rest of its word as it does from the next one: -fARCHIVE, -CDIR and
// -TFILE, each alone and at the end of a cluster.
func TestContractValueAttachedToACluster(t *testing.T) {
	t.Parallel()

	src := tree(t)
	archive := filepath.Join(t.TempDir(), "a.tar")
	list := filepath.Join(t.TempDir(), "names")

	writeFile(t, list, "hello.txt\nsub\n", 0o644)

	mustRun(t, nil, "-cf"+archive, "-C"+src, ".")

	want, _ := mustRun(t, nil, "-tf", archive)
	if got, _ := mustRun(t, nil, "-tf"+archive); got != want || !strings.Contains(got, "./hello.txt\n") {
		t.Errorf("tar -tfARCHIVE listed %q, tar -tf ARCHIVE %q", got, want)
	}

	dst := t.TempDir()
	mustRun(t, nil, "-xpf"+archive, "-C"+dst)
	assertTree(t, dst)

	mustRun(t, nil, "-cf"+archive, "-C"+src, "-T"+list)

	want, _ = mustRun(t, nil, "-cf", "-", "-C", src, "-T", list)
	if got := readFile(t, archive); got != want {
		attached, apart := names(t, []byte(got)), names(t, []byte(want))
		t.Errorf("tar -cfARCHIVE -CDIR -TFILE wrote %q, the options apart %q", attached, apart)
	}
}

// TestContractForceLocal: "there are no remote archives": an archive whose
// name has a colon is the file of that name, with --force-local and
// without it. Not on Windows, where a file's name has no colon.
func TestContractForceLocal(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("no colon in a file's name on Windows")
	}

	src := tree(t)

	for _, option := range [][]string{nil, {"--force-local"}} {
		archive := filepath.Join(t.TempDir(), "host:a.tar")

		mustRun(t, nil, append([]string{"-cf", archive, "-C", src, "."}, option...)...)

		if _, err := os.Stat(archive); err != nil {
			t.Fatalf("tar -c %v: %v", option, err)
		}

		stdout, _ := mustRun(t, nil, append([]string{"-tf", archive}, option...)...)
		if !strings.Contains(stdout, "./hello.txt\n") {
			t.Errorf("tar -t %v listed %q", option, stdout)
		}

		dst := t.TempDir()
		mustRun(t, nil, append([]string{"-xpf", archive, "-C", dst}, option...)...)
		assertTree(t, dst)
	}
}

// stamps are the forms --mtime takes and the time each one is: a date
// without a zone is in the local one, as GNU tar reads it.
func stamps() map[string]time.Time {
	local := time.Local //nolint:gosmopolitan // --mtime is a local date
	utc := time.Date(2024, time.March, 4, 5, 6, 7, 0, time.UTC)

	return map[string]time.Time{
		"2024-03-04 05:06:07":       time.Date(2024, time.March, 4, 5, 6, 7, 0, local),
		"2024-03-04T05:06:07":       time.Date(2024, time.March, 4, 5, 6, 7, 0, local),
		"2024-03-04 05:06":          time.Date(2024, time.March, 4, 5, 6, 0, 0, local),
		"2024-03-04":                time.Date(2024, time.March, 4, 0, 0, 0, 0, local),
		"2024-03-04T05:06:07Z":      utc,
		"2024-03-04T07:06:07+02:00": utc,
		"2024-03-03T21:36:07-07:30": utc,
		"@1709528767":               utc,
	}
}

// stamped is the time of the one member of an archive.
func stamped(t *testing.T, archive []byte) time.Time {
	t.Helper()

	header, err := tar.NewReader(bytes.NewReader(archive)).Next()
	if err != nil {
		t.Fatal(err)
	}

	return header.ModTime
}

// TestContractMtimeForms: each form --mtime takes dates the member at the
// time it says.
func TestContractMtimeForms(t *testing.T) {
	t.Parallel()

	src := tree(t)

	for form, want := range stamps() {
		stdout, _ := mustRun(t, nil, "-cf", "-", "-C", src, "--mtime="+form, "hello.txt")

		if got := stamped(t, []byte(stdout)); !got.Equal(want) {
			t.Errorf("tar -c --mtime=%q dates the member %v, want %v", form, got.UTC(), want.UTC())
		}
	}
}

// TestContractInteropMtimeForms: GNU tar reads each form as the same time.
func TestContractInteropMtimeForms(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	src := tree(t)

	for form := range stamps() {
		args := []string{"-cf", "-", "-C", src, "--mtime=" + form, "hello.txt"}

		stdout, _ := mustRun(t, nil, args...)

		ours, theirs := stamped(t, []byte(stdout)), stamped(t, gnu(t, system, args...))
		if !ours.Equal(theirs) {
			t.Errorf("tar -c --mtime=%q dates the member %v, GNU tar %v", form, ours.UTC(), theirs.UTC())
		}
	}
}
