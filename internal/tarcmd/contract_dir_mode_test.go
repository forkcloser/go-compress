package tarcmd_test

import (
	"archive/tar"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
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

// standing makes the archive's directories under dir before any run, each
// with permissions its entry does not have, one of them with the sticky bit,
// which no entry has.
func standing(t *testing.T, dir string) {
	t.Helper()

	for name, mode := range map[string]os.FileMode{
		"open": 0o700, "plain": 0o700, "priv": 0o755 | os.ModeSticky, "ro": 0o755,
	} {
		path := filepath.Join(dir, name)
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
}

// lateDir is an archive whose directory comes after the file in it, with a
// mode the umask alone would not leave.
func lateDir(t *testing.T) []byte {
	t.Helper()

	return crafted(t,
		&tar.Header{Typeflag: tar.TypeReg, Name: "priv/f", Mode: 0o644},
		&tar.Header{Typeflag: tar.TypeDir, Name: "priv/", Mode: 0o700})
}

// umaskLeaves is what the umask leaves of a mode: the permissions of a
// directory made with all of its bits.
func umaskLeaves(t *testing.T) os.FileMode {
	t.Helper()

	probe := filepath.Join(t.TempDir(), "probe")
	if err := os.Mkdir(probe, 0o777); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(probe)
	if err != nil {
		t.Fatal(err)
	}

	return info.Mode().Perm()
}

// extractedModes are the permissions of the archive's directories under dir,
// and their sticky bit.
func extractedModes(t *testing.T, dir string) map[string]os.FileMode {
	t.Helper()

	got := map[string]os.FileMode{}

	for name := range dirModes() {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}

		got[name] = info.Mode() & (os.ModePerm | os.ModeSticky)
	}

	return got
}

// presentModes are extractedModes of those of the archive's directories that
// are under dir.
func presentModes(t *testing.T, dir string) map[string]os.FileMode {
	t.Helper()

	got := map[string]os.FileMode{}

	for name := range dirModes() {
		info, err := os.Stat(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil {
			t.Fatal(err)
		}

		got[name] = info.Mode() & (os.ModePerm | os.ModeSticky)
	}

	return got
}

// TestContractDirectoryModeWithoutSamePermissions: without -p a directory
// the run creates ends with the mode its entry has, less the umask, as a
// file does: the owner's access it needs while it is filled is not left on
// it. The file in the read-only one is extracted all the same.
func TestContractDirectoryModeWithoutSamePermissions(t *testing.T) {
	t.Parallel()

	archive, dir, left := modedDirs(t), emptied(t), umaskLeaves(t)

	mustRun(t, archive, "-xf", "-", "-C", dir)

	for name, got := range extractedModes(t, dir) {
		if want := dirModes()[name] & left; got != want {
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

// TestContractExistingDirectoryMode: without -p a directory that is there
// before its entry is extracted gets the entry's permissions less the
// umask, as one the run creates does, and keeps what else its mode has;
// so does a directory made for a file that comes before its entry. Under
// -p it gets the entry's mode, all of it.
func TestContractExistingDirectoryMode(t *testing.T) {
	t.Parallel()

	archive, dir, left := modedDirs(t), emptied(t), umaskLeaves(t)

	standing(t, dir)
	mustRun(t, archive, "-xf", "-", "-C", dir)

	for name, got := range extractedModes(t, dir) {
		want := dirModes()[name] & left
		if name == "priv" {
			want |= os.ModeSticky
		}

		if got != want {
			t.Errorf("%s: mode %v, want %v", name, got, want)
		}
	}

	late := emptied(t)

	mustRun(t, lateDir(t), "-xf", "-", "-C", late)

	info, err := os.Stat(filepath.Join(late, "priv"))
	if err != nil {
		t.Fatal(err)
	}

	if got, want := info.Mode().Perm(), 0o700&left; got != want {
		t.Errorf("a directory after its file: mode %v, want %v", got, want)
	}

	same := emptied(t)

	standing(t, same)
	mustRun(t, archive, "-xpf", "-", "-C", same)

	for name, got := range extractedModes(t, same) {
		if want := dirModes()[name]; got != want {
			t.Errorf("-p, %s: mode %v, want %v", name, got, want)
		}
	}
}

// TestContractInteropExistingDirectoryMode: GNU tar leaves the same modes
// on directories that were there, with -p and without, and on one that
// comes after its file.
func TestContractInteropExistingDirectoryMode(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	archive := filepath.Join(t.TempDir(), "modes.tar")
	late := filepath.Join(t.TempDir(), "late.tar")

	if err := os.WriteFile(archive, modedDirs(t), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(late, lateDir(t), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{"-xf", archive}, {"-xpf", archive}, {"-xf", late}} {
		ours, theirs := emptied(t), emptied(t)

		if args[1] == archive {
			standing(t, ours)
			standing(t, theirs)
		}

		mustRun(t, nil, append(args, "-C", ours)...)
		gnu(t, system, append(args, "-C", theirs)...)

		if got, want := presentModes(t, ours), presentModes(t, theirs); !maps.Equal(got, want) {
			t.Errorf("%v: modes %v, GNU tar's %v", args, got, want)
		}
	}
}

// Two entries' times, the later one last.
const (
	firstListed = 1_000_000_000
	lastListed  = 1_500_000_000
)

// listedTwice is an archive that lists two directories twice, one with a
// file of its own between its entries and one with nothing: the second
// entry of each has another mode and a later time.
func listedTwice(t *testing.T) []byte {
	t.Helper()

	first, last := time.Unix(firstListed, 0), time.Unix(lastListed, 0)

	return crafted(t,
		&tar.Header{Typeflag: tar.TypeDir, Name: "priv/", Mode: 0o700, ModTime: first},
		&tar.Header{Typeflag: tar.TypeReg, Name: "priv/f", Mode: 0o644, ModTime: first},
		&tar.Header{Typeflag: tar.TypeDir, Name: "priv/", Mode: 0o750, ModTime: last},
		&tar.Header{Typeflag: tar.TypeDir, Name: "open/", Mode: 0o700, ModTime: first},
		&tar.Header{Typeflag: tar.TypeDir, Name: "open/", Mode: 0o777, ModTime: last})
}

// TestContractDirectoryListedTwice: a directory an archive lists twice ends
// with the mode and the time of its last entry, with -p and without.
func TestContractDirectoryListedTwice(t *testing.T) {
	t.Parallel()

	archive := listedTwice(t)

	for _, option := range []string{"-xf", "-xpf"} {
		dir := emptied(t)

		mustRun(t, archive, option, "-", "-C", dir)

		for name, mode := range map[string]os.FileMode{"priv": 0o750, "open": 0o777} {
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}

			if got, want := info.ModTime(), time.Unix(lastListed, 0); !got.Equal(want) {
				t.Errorf("%s, %s: time %v, want its last entry's, %v", option, name, got, want)
			}

			if runtime.GOOS == "windows" {
				continue // a directory has no permission bits there
			}

			if option == "-xf" {
				mode &= umaskLeaves(t)
			}

			if got := info.Mode().Perm(); got != mode {
				t.Errorf("%s, %s: mode %v, want %v", option, name, got, mode)
			}
		}
	}
}

// TestContractInteropDirectoryListedTwice: GNU tar leaves the same modes and
// times.
func TestContractInteropDirectoryListedTwice(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	archive := filepath.Join(t.TempDir(), "twice.tar")

	if err := os.WriteFile(archive, listedTwice(t), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, option := range []string{"-xf", "-xpf"} {
		ours, theirs := emptied(t), emptied(t)

		mustRun(t, nil, option, archive, "-C", ours)
		gnu(t, system, option, archive, "-C", theirs)

		if got, want := presentModes(t, ours), presentModes(t, theirs); !maps.Equal(got, want) {
			t.Errorf("%s: modes %v, GNU tar's %v", option, got, want)
		}

		for _, name := range []string{"priv", "open"} {
			mine, err := os.Stat(filepath.Join(ours, name))
			if err != nil {
				t.Fatal(err)
			}

			its, err := os.Stat(filepath.Join(theirs, name))
			if err != nil {
				t.Fatal(err)
			}

			if !mine.ModTime().Equal(its.ModTime()) {
				t.Errorf("%s, %s: time %v, GNU tar's %v", option, name, mine.ModTime(), its.ModTime())
			}
		}
	}
}

// underUmask names, for the child TestContractDirectoryModeFollowsTheUmask
// starts, the directories it is to extract into.
const underUmask = "TARCMD_TEST_UNDER_UMASK"

// TestContractDirectoryModeFollowsTheUmask: the umask a directory's
// permissions lose is the one the command was started with, whatever it
// is: in a process started with another, directories made and directories
// found lose that one's bits.
func TestContractDirectoryModeFollowsTheUmask(t *testing.T) {
	if dirs := os.Getenv(underUmask); dirs != "" {
		for dir := range strings.SplitSeq(dirs, string(os.PathListSeparator)) {
			mustRun(t, modedDirs(t), "-xf", "-", "-C", dir)
		}

		return
	}

	t.Parallel()

	_ = modedDirs(t) // skips where a directory has no mode

	made, found := emptied(t), emptied(t)

	standing(t, found)

	child := exec.CommandContext(t.Context(), "sh", "-c", `umask 027 && exec "$0" "$@"`,
		os.Args[0], "-test.run=^TestContractDirectoryModeFollowsTheUmask$")

	child.Env = append(os.Environ(), underUmask+"="+made+string(os.PathListSeparator)+found)

	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	for _, dir := range []string{made, found} {
		for name, got := range extractedModes(t, dir) {
			want := dirModes()[name] &^ 0o027
			if dir == found && name == "priv" {
				want |= os.ModeSticky
			}

			if got != want {
				t.Errorf("%s: mode %v, want %v", name, got, want)
			}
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
