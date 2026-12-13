package unzipcmd_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

const keptData = "all of it is here\n"

// keptArchive is an entry whose CRC is wrong, of a mode no umask in use
// leaves a new file with, and a sound one of the same time.
func keptArchive(t *testing.T) string {
	t.Helper()

	header := stored("kept", keptData)
	header.CRC32 = wrongCRC
	header.SetMode(0o666)

	return buildRaw(t, filepath.Join(t.TempDir(), "kept.zip"),
		raw{header: header, data: keptData},
		raw{header: stored("ok", soundData), data: soundData})
}

// TestContractDamagedEntryIsKept: an entry whose data is not what its CRC
// says is extracted all the same, as Info-ZIP extracts it: the status is 2
// and the words say so, and the file is there with all the entry's data,
// its mode and its time.
func TestContractDamagedEntryIsKept(t *testing.T) {
	t.Parallel()

	archive := keptArchive(t)

	for _, options := range []string{"-o", "-qo"} {
		into := t.TempDir()

		status, _, stderr := run(t, options, archive, "-d", into)
		if status != unzipcmd.ExitError || stderr == "" {
			t.Errorf("unzip %s: exit %d, stderr %q", options, status, stderr)
		}

		if got := readFile(t, filepath.Join(into, "kept")); got != keptData {
			t.Errorf("unzip %s: the damaged entry's file holds %q", options, got)
		}

		kept, sound := stat(t, filepath.Join(into, "kept")), stat(t, filepath.Join(into, "ok"))
		if !kept.ModTime().Equal(sound.ModTime()) {
			t.Errorf("unzip %s: the damaged entry's file is dated %v, the sound one %v",
				options, kept.ModTime(), sound.ModTime())
		}

		if runtime.GOOS != "windows" && kept.Mode().Perm() != 0o666 {
			t.Errorf("unzip %s: the damaged entry's file has mode %v", options, kept.Mode().Perm())
		}
	}
}

func stat(t *testing.T, path string) os.FileInfo {
	t.Helper()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	return info
}

// TestContractDamagedEntryIsKeptAsInfoZIP: Info-ZIP leaves the same file,
// content and mode, and dates it as it dates a sound entry.
func TestContractDamagedEntryIsKeptAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive := keptArchive(t)
	mine, their := t.TempDir(), t.TempDir()

	wantStatus, _, _ := theirs(t, "-qo", archive, "-d", their)

	if status, _, _ := run(t, "-qo", archive, "-d", mine); status != wantStatus {
		t.Errorf("unzip: exit %d; Info-ZIP: exit %d", status, wantStatus)
	}

	if got, want := readFile(t, filepath.Join(mine, "kept")), readFile(t, filepath.Join(their, "kept")); got != want {
		t.Errorf("the damaged entry's file holds %q; Info-ZIP's %q", got, want)
	}

	// Dated as it dates the sound entry, which is what is held of this
	// command above.
	got, want := stat(t, filepath.Join(mine, "kept")), stat(t, filepath.Join(their, "kept"))
	if sound := stat(t, filepath.Join(their, "ok")); got.Mode() != want.Mode() ||
		!want.ModTime().Equal(sound.ModTime()) {
		t.Errorf("the damaged entry's file: %v; Info-ZIP's: %v, dated %v, its sound one %v",
			got.Mode(), want.Mode(), want.ModTime(), sound.ModTime())
	}
}
