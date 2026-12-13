package tarcmd_test

import (
	"archive/tar"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// resolved is a fresh directory by the name the system has for it, its
// volume, and its path below that volume in an archive's spelling.
func resolved(t *testing.T) (dir, volume, below string) {
	t.Helper()

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	volume = filepath.VolumeName(dir)

	return dir, volume, strings.TrimLeft(filepath.ToSlash(dir[len(volume):]), "/")
}

// TestContractAMemberOnAnotherVolume: under -P a name is where it says, and
// what extraction is confined to is the root of -C's volume. A name on
// another volume, a drive or a share, plain or in the long form, is refused
// and the run goes on; it is not extracted under -C's volume. Where a name
// carries no volume, "Q:" is a directory.
func TestContractAMemberOnAnotherVolume(t *testing.T) {
	t.Parallel()

	dir, volume, _ := resolved(t)

	other := "Q:"
	if strings.EqualFold(volume, other) {
		other = "R:"
	}

	const token = "tar-other-volume"

	foreign := []string{other + "/" + token + "/f"}
	if volume != "" {
		// The share's host is a name no resolver has.
		share := token + ".invalid/share/" + token + "/f"
		foreign = append(foreign, "//?/"+foreign[0], "//"+share, "//?/UNC/"+share)
	}

	misplaced := filepath.Join(volume+string(filepath.Separator), token)

	t.Cleanup(func() {
		if volume != "" {
			_ = os.RemoveAll(misplaced)
		}
	})

	headers := []*tar.Header{}
	for _, name := range append(foreign, "after") {
		headers = append(headers, &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644})
	}

	status, _, stderr := run(t, crafted(t, headers...), "-xPf", "-", "-C", dir)

	if got := readFile(t, filepath.Join(dir, "after")); got != "after" {
		t.Errorf("the member after them holds %q", got)
	}

	if volume == "" {
		if status != tarcmd.ExitOK || stderr != "" {
			t.Errorf("exit %d, %q; want the name taken as a path under -C", status, stderr)
		}

		if got := readFile(t, filepath.Join(dir, other, token, "f")); got != foreign[0] {
			t.Errorf("the member holds %q", got)
		}

		return
	}

	if status != tarcmd.ExitError {
		t.Errorf("exit %d, %q; want 2", status, stderr)
	}

	for _, name := range foreign {
		if want := "tar: " + name + ": Member name is on another volume\n"; !strings.Contains(stderr, want) {
			t.Errorf("standard error %q lacks %q", stderr, want)
		}
	}

	if _, err := os.Lstat(misplaced); err == nil {
		t.Errorf("%s was made: a member was extracted on -C's volume", misplaced)
	}
}

// TestContractAVolumeSpelledOtherwise: a name on -C's volume is extracted
// where it says however it spells the volume: not at all, in the other
// case, or in the long form.
func TestContractAVolumeSpelledOtherwise(t *testing.T) {
	t.Parallel()

	dir, volume, below := resolved(t)

	spellings := map[string]string{"rooted": ""}
	if strings.HasSuffix(volume, ":") {
		spellings["lower"] = strings.ToLower(volume)
		spellings["upper"] = strings.ToUpper(volume)
		spellings["long"] = "//?/" + volume
	}

	for file, spelling := range spellings {
		name := spelling + "/" + below + "/" + file
		archive := crafted(t, &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644})

		mustRun(t, archive, "-xPf", "-", "-C", t.TempDir())

		if got := readFile(t, filepath.Join(dir, file)); got != name {
			t.Errorf("%s: the member holds %q", name, got)
		}
	}
}

// TestContractDotDotStopsAtTheRoot: under -P a name's ".." are kept and
// resolved from -C's directory; those that would climb above the root stay
// at it, as a path's do.
func TestContractDotDotStopsAtTheRoot(t *testing.T) {
	t.Parallel()

	dir, _, below := resolved(t)

	name := strings.Repeat("../", strings.Count(below, "/")+20) + below + "/up"
	archive := crafted(t, &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644})

	mustRun(t, archive, "-xPf", "-", "-C", t.TempDir())

	if got := readFile(t, filepath.Join(dir, "up")); got != name {
		t.Errorf("the member holds %q", got)
	}
}
