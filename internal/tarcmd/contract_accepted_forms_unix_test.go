//go:build unix

package tarcmd_test

// Unix alone: Windows has no umask to take from a mode.

import (
	"archive/tar"
	"io/fs"
	"maps"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestContractNoSamePermissions: --no-same-permissions takes the umask from
// the modes the archive states, as a run without -p does, and it and -p
// undo each other: the last one given is the one in force. Held to GNU tar
// where there is one. Under the umask the tests were started with, which
// is the command's. Not in parallel: reading the umask takes setting it,
// for the whole program.
//
//nolint:paralleltest // reading the umask sets it, for the whole program
func TestContractNoSamePermissions(t *testing.T) {
	when := time.Unix(1_700_000_000, 0)
	archive := filepath.Join(t.TempDir(), "open.tar")

	writeFile(t, archive, string(crafted(t,
		&tar.Header{Name: "d/", Typeflag: tar.TypeDir, Mode: 0o777, ModTime: when},
		&tar.Header{Name: "f", Typeflag: tar.TypeReg, Mode: 0o666, ModTime: when},
	)), 0o600)

	mask := syscall.Umask(0)
	syscall.Umask(mask)

	left := ^fs.FileMode(mask)
	if left&0o777 == 0o777 {
		t.Skip("no umask here: nothing to take from a mode")
	}

	masked := map[string]fs.FileMode{"d": 0o777 & left, "f": 0o666 & left}
	stated := map[string]fs.FileMode{"d": 0o777, "f": 0o666}

	for _, row := range []struct {
		options string
		want    map[string]fs.FileMode
	}{
		{"--no-same-permissions", masked},
		{"-p --no-same-permissions", masked},
		{"--same-permissions --no-same-permissions", masked},
		{"--preserve-permissions --no-same-permissions", masked},
		{"--no-same-permissions -p", stated},
		{"--no-same-permissions --same-permissions", stated},
		{"--no-same-permissions --preserve-permissions", stated},
	} {
		args := func(dir string) []string {
			return append([]string{"-xf", archive, "-C", dir}, strings.Fields(row.options)...)
		}

		out := t.TempDir()
		mustRun(t, nil, args(out)...)

		got := modes(t, out)
		if !maps.Equal(got, row.want) {
			t.Errorf("tar -x %s made %v, want %v", row.options, got, row.want)
		}

		t.Run("as GNU tar "+row.options, func(t *testing.T) {
			system := gnuTar(t)

			reference := t.TempDir()
			gnu(t, system, args(reference)...)

			if theirs := modes(t, reference); !maps.Equal(got, theirs) {
				t.Errorf("made %v, GNU tar %v", got, theirs)
			}
		})
	}
}
