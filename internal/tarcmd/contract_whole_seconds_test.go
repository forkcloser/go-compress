package tarcmd_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// second is the second the files of these tests are dated in.
const second = 1700000000

// fractions are the files and what part of that second each is dated at.
func fractions() map[string]time.Duration {
	return map[string]time.Duration{
		"whole": 0,
		"early": 300 * time.Millisecond,
		"half":  500 * time.Millisecond,
		"late":  700 * time.Millisecond,
	}
}

// dated is a directory of those files. The test is skipped on a file system
// that keeps no fraction of a second.
func dated(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	for name, fraction := range fractions() {
		path, when := filepath.Join(dir, name), time.Unix(second, 0).Add(fraction)

		writeFile(t, path, name, 0o644)

		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}

		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}

		if !info.ModTime().Equal(when) {
			t.Skipf("%s is dated %v here, not %v", name, info.ModTime(), when)
		}
	}

	return dir
}

// times are the members' times in an archive.
func times(t *testing.T, archive []byte) map[string]time.Time {
	t.Helper()

	out := map[string]time.Time{}
	reader := tar.NewReader(bytes.NewReader(archive))

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return out
		}

		if err != nil {
			t.Fatal(err)
		}

		out[header.Name] = header.ModTime
	}
}

// wholeSeconds are the formats that carry whole seconds: none chosen, and
// the two that have no room for more.
func wholeSeconds() [][]string {
	return [][]string{nil, {"--format=gnu"}, {"--format=ustar"}}
}

// TestContractTimeIsTheSecondItIsIn: an archive that carries whole seconds
// dates a file in the second its time is in, as GNU tar does, and never in
// the next one: a copy made through tar is then never newer than what it
// copies. --format=posix carries the fraction.
func TestContractTimeIsTheSecondItIsIn(t *testing.T) {
	t.Parallel()

	dir := dated(t)

	for _, format := range wholeSeconds() {
		args := append([]string{"-cf", "-", "-C", dir}, format...)
		stdout, _ := mustRun(t, nil, append(args, "whole", "early", "half", "late")...)

		for name, got := range times(t, []byte(stdout)) {
			if !got.Equal(time.Unix(second, 0)) {
				t.Errorf("tar -c %v: %s is dated %v, want %v", format, name, got.UTC(), time.Unix(second, 0).UTC())
			}
		}
	}

	stdout, _ := mustRun(t, nil, "-cf", "-", "-C", dir, "--format=posix", "whole", "early", "half", "late")

	for name, got := range times(t, []byte(stdout)) {
		if want := time.Unix(second, 0).Add(fractions()[name]); !got.Equal(want) {
			t.Errorf("tar -c --format=posix: %s is dated %v, want %v", name, got.UTC(), want.UTC())
		}
	}
}

// TestContractForcedTimeIsTheSecondItIsIn: the same of a time --mtime gives.
func TestContractForcedTimeIsTheSecondItIsIn(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "f"), "f", 0o644)

	for _, format := range wholeSeconds() {
		args := append([]string{"-cf", "-", "-C", dir, "--mtime=2023-11-14T22:13:20.7Z"}, format...)
		stdout, _ := mustRun(t, nil, append(args, "f")...)

		if got := times(t, []byte(stdout))["f"]; !got.Equal(time.Unix(second, 0)) {
			t.Errorf("tar -c %v: f is dated %v, want %v", format, got.UTC(), time.Unix(second, 0).UTC())
		}
	}

	stdout, _ := mustRun(t, nil, "-cf", "-", "-C", dir, "--mtime=2023-11-14T22:13:20.7Z", "--format=posix", "f")

	want := time.Unix(second, 0).Add(700 * time.Millisecond)
	if got := times(t, []byte(stdout))["f"]; !got.Equal(want) {
		t.Errorf("tar -c --format=posix: f is dated %v, want %v", got.UTC(), want.UTC())
	}
}

// TestContractInteropTimeIsTheSecondItIsIn: GNU tar dates the same files,
// and a file under the same --mtime, the same in every format.
func TestContractInteropTimeIsTheSecondItIsIn(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	dir := dated(t)

	for _, format := range append(wholeSeconds(), []string{"--format=posix"}) {
		for _, forced := range [][]string{nil, {"--mtime=2023-11-14 22:13:20.7"}} {
			args := append([]string{"-cf", "-", "-C", dir}, format...)
			args = append(append(args, forced...), "whole", "early", "half", "late")

			stdout, _ := mustRun(t, nil, args...)
			ours, theirs := times(t, []byte(stdout)), times(t, gnu(t, system, args...))

			for name, want := range theirs {
				if got := ours[name]; !got.Equal(want) {
					t.Errorf("tar %v: %s is dated %v, GNU tar dates it %v", args, name, got.UTC(), want.UTC())
				}
			}
		}
	}
}
