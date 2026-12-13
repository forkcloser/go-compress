package tarcmd_test

import (
	"archive/tar"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// dirModes are the directories of the archive modedDirs builds, with the mode
// each is archived with.
func dirModes() map[string]os.FileMode {
	return map[string]os.FileMode{"ro": 0o555, "priv": 0o500, "open": 0o777, "plain": 0o755}
}

// modedDirs is an archive of those directories, the read-only one with a file
// in it.
func modedDirs(t *testing.T) []byte {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("a Windows directory has no permission bits to compare")
	}

	// The read-only directory last, its file right after it: GNU tar gives
	// a directory its mode at the first member that is not under it, and
	// cannot write into this one after that.
	headers := []*tar.Header{}
	for _, name := range []string{"open", "plain", "priv", "ro"} {
		headers = append(headers, &tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: int64(dirModes()[name])})
	}

	return crafted(t, append(headers, &tar.Header{Typeflag: tar.TypeReg, Name: "ro/f", Mode: 0o444})...)
}

// emptied is a directory to extract into, its content removable when the test
// ends whatever the modes it was left with.
func emptied(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	t.Cleanup(func() {
		for name := range dirModes() {
			_ = os.Chmod(filepath.Join(dir, name), 0o755)
		}
	})

	return dir
}

// extractedModes are the permissions of the archive's directories under dir.
func extractedModes(t *testing.T, dir string) map[string]os.FileMode {
	t.Helper()

	got := map[string]os.FileMode{}

	for name := range dirModes() {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}

		got[name] = info.Mode().Perm()
	}

	return got
}

// TestContractDirectoryModeWithoutSamePermissions: without -p a directory
// the run creates ends with the mode its entry has, less the umask, as a
// file does: the owner's access it needs while it is filled is not left on
// it. The file in the read-only one is extracted all the same.
func TestContractDirectoryModeWithoutSamePermissions(t *testing.T) {
	t.Parallel()

	archive, dir := modedDirs(t), emptied(t)

	// What the umask leaves of a mode: that of a directory made with all
	// of its bits.
	probe := filepath.Join(t.TempDir(), "probe")
	if err := os.Mkdir(probe, 0o777); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(probe)
	if err != nil {
		t.Fatal(err)
	}

	mustRun(t, archive, "-xf", "-", "-C", dir)

	for name, got := range extractedModes(t, dir) {
		if want := dirModes()[name] & info.Mode().Perm(); got != want {
			t.Errorf("%s: mode %v, want %v", name, got, want)
		}
	}

	if got := readFile(t, filepath.Join(dir, "ro", "f")); got != "ro/f" {
		t.Errorf("ro/f is %q", got)
	}
}

// TestContractInteropDirectoryModeWithoutSamePermissions: GNU tar leaves
// the same modes.
func TestContractInteropDirectoryModeWithoutSamePermissions(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	archive := filepath.Join(t.TempDir(), "modes.tar")

	if err := os.WriteFile(archive, modedDirs(t), 0o644); err != nil {
		t.Fatal(err)
	}

	ours, theirs := emptied(t), emptied(t)

	mustRun(t, nil, "-xf", archive, "-C", ours)
	gnu(t, system, "-xf", archive, "-C", theirs)

	want := extractedModes(t, theirs)
	for name, got := range extractedModes(t, ours) {
		if got != want[name] {
			t.Errorf("%s: mode %v, GNU tar's %v", name, got, want[name])
		}
	}
}

// TestContractDirectoryKeepsInheritedSetgid: taking the owner's access back
// does not take the setgid bit a directory got from its parent, where the
// system hands it down.
func TestContractDirectoryKeepsInheritedSetgid(t *testing.T) {
	t.Parallel()

	archive, dir := modedDirs(t), emptied(t)

	if err := os.Chmod(dir, 0o755|os.ModeSetgid); err != nil {
		t.Skipf("no setgid directory here: %v", err)
	}

	probe := filepath.Join(dir, "probe")
	if err := os.Mkdir(probe, 0o777); err != nil {
		t.Fatal(err)
	}

	mustRun(t, archive, "-xf", "-", "-C", dir)

	want, err := os.Stat(probe)
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.Stat(filepath.Join(dir, "ro"))
	if err != nil {
		t.Fatal(err)
	}

	if got.Mode()&os.ModeSetgid != want.Mode()&os.ModeSetgid {
		t.Errorf("ro: mode %v; a directory made here has %v", got.Mode(), want.Mode())
	}
}

// TestContractDirectoryStaysWritableOnWindows: a directory has no mode
// there, and one archived without the owner's write bit is not marked
// read-only for it, which would say nothing of who may write in it.
func TestContractDirectoryStaysWritableOnWindows(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "windows" {
		t.Skip("elsewhere the directory gets its entry's mode")
	}

	dir := t.TempDir()
	archive := crafted(t, &tar.Header{Typeflag: tar.TypeDir, Name: "ro/", Mode: 0o555})

	mustRun(t, archive, "-xf", "-", "-C", dir)

	info, err := os.Stat(filepath.Join(dir, "ro"))
	if err != nil {
		t.Fatal(err)
	}

	if info.Mode().Perm()&0o200 == 0 {
		t.Errorf("ro: mode %v, marked read-only", info.Mode())
	}
}
