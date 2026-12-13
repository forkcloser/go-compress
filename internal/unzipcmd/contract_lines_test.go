package unzipcmd_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// widths is an archive of files, stored and deflated, whose names are on
// each side of the 22 bytes Info-ZIP pads a name to. It has no directory:
// builds of Info-ZIP differ on the line of one.
func widths(t *testing.T) string {
	t.Helper()

	var members []member

	for _, length := range []int{1, 21, 22, 23, 24, 30} {
		pad := strings.Repeat("_", length-1)

		members = append(members,
			member{name: "s" + pad, data: "stored", store: true},
			member{name: "i" + pad, data: strings.Repeat("deflated ", 64)},
		)
	}

	return build(t, filepath.Join(t.TempDir(), "widths.zip"), members...)
}

// TestContractLinesAsInfoZIP: what is said of each entry, tested or
// extracted, is Info-ZIP's line to the byte, the spaces a line ends with
// included, whatever the length of the name. The names are bare, each run
// extracting into its own current directory.
//
//nolint:paralleltest // the current directory is the process's
func TestContractLinesAsInfoZIP(t *testing.T) {
	archive := widths(t)

	for _, args := range [][]string{{"-t", archive}, {archive}} {
		t.Chdir(t.TempDir())

		wantStatus, wantStdout, wantStderr := theirs(t, args...)

		t.Chdir(t.TempDir())

		status, stdout, stderr := run(t, args...)
		if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
			t.Errorf("unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				strings.Join(args, " "), status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}
	}
}

// TestContractLinesOfLongNames: a name longer than the 22 bytes it is
// padded to is followed by what follows a short one: three spaces before
// what -t found, two after the name of a file extracted.
func TestContractLinesOfLongNames(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("n", 30)
	out := t.TempDir()

	archive := build(t, filepath.Join(t.TempDir(), "long.zip"),
		member{name: long, data: "fine"},
		member{name: "bad-" + long, data: "x", badCRC: true},
	)

	status, stdout, _ := run(t, "-t", archive)
	if status != unzipcmd.ExitError {
		t.Fatalf("unzip -t: exit %d", status)
	}

	for _, line := range []string{"    testing: " + long + "   OK\n", "    testing: bad-" + long + "   bad CRC"} {
		if !strings.Contains(stdout, line) {
			t.Errorf("no %q in:\n%s", line, stdout)
		}
	}

	_, stdout, _ = run(t, archive, long, "-d", out)
	if line := "  inflating: " + out + "/" + long + "  \n"; !strings.Contains(stdout, line) {
		t.Errorf("no %q in:\n%s", line, stdout)
	}
}
