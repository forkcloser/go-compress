//go:build unix

package tarcmd_test

// Unix alone: a symbolic link's time is not set elsewhere.

import (
	"archive/tar"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// linkTimes are the entries of an archive of symbolic links and the time
// each is dated: a link after the file it points to, one that points to
// nothing, one in a directory, and one that points out of where it is.
func linkTimes() map[string]time.Time {
	return map[string]time.Time{
		"target":       time.Unix(1_600_000_000, 0),
		"link":         time.Unix(1_500_000_000, 0),
		"dangling":     time.Unix(1_400_000_000, 0),
		"sub/deep":     time.Unix(1_300_000_000, 0),
		"sub/outwards": time.Unix(1_200_000_000, 0),
	}
}

// linksDated is that archive.
func linksDated(t *testing.T) []byte {
	t.Helper()

	when := linkTimes()
	link := func(name, target string) *tar.Header {
		return &tar.Header{Name: name, Typeflag: tar.TypeSymlink, Linkname: target, Mode: 0o777, ModTime: when[name]}
	}

	return crafted(t,
		&tar.Header{Name: "target", Typeflag: tar.TypeReg, Mode: 0o644, ModTime: when["target"]},
		link("link", "target"),
		link("dangling", "nothing"),
		link("sub/deep", "../target"),
		link("sub/outwards", "../../../../../../../../../../nowhere"),
	)
}

// dates are the times of the entries of linkTimes under dir, each its own:
// a link's, not the time of what it points to.
func dates(t *testing.T, dir string) map[string]time.Time {
	t.Helper()

	out := map[string]time.Time{}

	for name := range linkTimes() {
		info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}

		out[name] = info.ModTime()
	}

	return out
}

// TestContractSymlinkTimeIsRestored: a symbolic link is extracted with the
// time its entry states, as a file is, and the file it points to keeps its
// own; under -m it is left the time it was made at.
func TestContractSymlinkTimeIsRestored(t *testing.T) {
	t.Parallel()

	same := func(a, b time.Time) bool { return a.Equal(b) }

	for _, flags := range []string{"-xf", "-xpf"} {
		dst := t.TempDir()
		mustRun(t, linksDated(t), flags, "-", "-C", dst)

		if got := dates(t, dst); !maps.EqualFunc(got, linkTimes(), same) {
			t.Errorf("tar %s dated %v, want %v", flags, got, linkTimes())
		}
	}

	start := time.Now().Add(-time.Minute)
	dst := t.TempDir()

	mustRun(t, linksDated(t), "-xmf", "-", "-C", dst)

	for name, got := range dates(t, dst) {
		if got.Before(start) {
			t.Errorf("tar -xm dated %s %v, the time its entry states", name, got)
		}
	}
}

// TestContractInteropSymlinkTime: GNU tar dates the same links the same.
func TestContractInteropSymlinkTime(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	archive := filepath.Join(t.TempDir(), "links.tar")

	writeFile(t, archive, string(linksDated(t)), 0o600)

	ours, theirs := t.TempDir(), t.TempDir()

	mustRun(t, nil, "-xf", archive, "-C", ours)
	gnu(t, system, "-xf", archive, "-C", theirs)

	same := func(a, b time.Time) bool { return a.Equal(b) }
	if got, want := dates(t, ours), dates(t, theirs); !maps.EqualFunc(got, want, same) {
		t.Errorf("dated %v, GNU tar %v", got, want)
	}
}
