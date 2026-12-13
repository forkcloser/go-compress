//go:build unix

package unzipcmd_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forkcloser/go-compress/internal/reference"
	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// asCommand, set, makes this test binary the unzip command: a listing in a
// zone of its own is a child process, the zone being read once a process.
const asCommand = "COMPRESS_TEST_RUN_AS_UNZIP"

func TestMain(m *testing.M) {
	if os.Getenv(asCommand) != "" {
		os.Exit(unzipcmd.Run(os.Args[1:], os.Stdout, os.Stderr, "test"))
	}

	m.Run()
}

// elsewhere is an archive of two entries: "far", 2024-05-06 07:08:10 in
// universal time, written by a clock five hours ahead of it, and "dos",
// that wall clock in the DOS fields alone.
func elsewhere(t *testing.T) string {
	t.Helper()

	return build(t, filepath.Join(t.TempDir(), "elsewhere.zip"),
		member{name: "far", data: "f", when: stamp().In(time.FixedZone("writer", 5*60*60))},
		member{name: "dos", data: "d", dosOnly: true, when: stamp()},
	)
}

// listedIn is what tool prints for -l of the archive, run in the zone.
func listedIn(t *testing.T, zone, archive, tool string, env ...string) (status int, stdout, stderr string) {
	t.Helper()

	var out, diag bytes.Buffer

	cmd := exec.CommandContext(t.Context(), tool, "-l", archive)

	cmd.Env = append(append(os.Environ(), "TZ="+zone), env...)
	cmd.Stdout, cmd.Stderr = &out, &diag

	if err := cmd.Run(); err != nil {
		exit, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			t.Fatalf("%s -l %s: %v", tool, archive, err)
		}

		status = exit.ExitCode()
	}

	return status, out.String(), diag.String()
}

// zones are two readers, neither on the writer's clock nor on universal
// time, with the hour each reads "far" at.
func zones() map[string]string {
	return map[string]string{
		"Asia/Tokyo":      "16:08",
		"America/Phoenix": "00:08",
	}
}

// TestContractListingTimeIsTheReadersZone: -l prints the time of an entry
// that carries a universal time in the zone of whoever lists it, whatever
// the clock of the one that wrote it; an entry with the DOS fields alone
// reads as stored, in any zone.
func TestContractListingTimeIsTheReadersZone(t *testing.T) {
	t.Parallel()

	archive := elsewhere(t)

	for zone, far := range zones() {
		status, stdout, stderr := listedIn(t, zone, archive, os.Args[0], asCommand+"=1")
		if status != unzipcmd.ExitOK || stderr != "" {
			t.Fatalf("%s: exit %d, stderr %q", zone, status, stderr)
		}

		for name, want := range map[string]string{"far": far, "dos": "07:08"} {
			if line := "        1  05-06-2024 " + want + "   " + name + "\n"; !strings.Contains(stdout, line) {
				t.Errorf("%s: no line %q in:\n%s", zone, line, stdout)
			}
		}
	}
}

// TestContractListingTimeAsInfoZIP: Info-ZIP's listing of the same archive
// in the same zone is the same.
func TestContractListingTimeAsInfoZIP(t *testing.T) {
	t.Parallel()

	tool := reference.Find(t, "unzip", "-v")
	archive := elsewhere(t)

	for zone := range zones() {
		wantStatus, wantStdout, wantStderr := listedIn(t, zone, archive, tool)

		status, stdout, stderr := listedIn(t, zone, archive, os.Args[0], asCommand+"=1")
		if status != wantStatus || stdout != monthFirst(wantStdout) || stderr != wantStderr {
			t.Errorf("%s: unzip -l: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				zone, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}
	}
}
