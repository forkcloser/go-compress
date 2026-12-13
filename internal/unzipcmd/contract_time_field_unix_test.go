//go:build unix

package unzipcmd_test

// Unix alone: the zone a time is read in is a process's, and the test runs
// the command as a child in zones of its own.

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forkcloser/go-compress/internal/reference"
	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// timeless is an archive of entries dated 2020-01-02 10:19:04 by their DOS
// fields, each with one extra field of a kind that can carry a universal
// time and here carries none: an extended timestamp without the
// modification bit, one with the bit and no time after it, one with an
// access time alone, PKWARE's and Info-ZIP's unix fields too short for
// their two times, and an NTFS field with no attribute. The names are the entries', in the archive's order.
func timeless(t *testing.T) (archive string, names []string) {
	t.Helper()

	field := func(id uint16, body ...byte) []byte {
		out := binary.LittleEndian.AppendUint16(nil, id)
		out = binary.LittleEndian.AppendUint16(out, uint16(len(body)))

		return append(out, body...)
	}

	fields := []struct {
		name  string
		extra []byte
	}{
		{"no-bit", field(0x5455, 0)},
		{"bit-alone", field(0x5455, 1)},
		{"access-alone", field(0x5455, 2, 0x80, 0x4f, 0x12, 0x5c)},
		{"pkware-short", field(0x000d, 0, 0, 0, 0)},
		{"unix-short", field(0x5855, 0, 0, 0, 0)},
		{"ntfs-empty", field(0x000a, 0, 0, 0, 0)},
	}

	// 2020-01-02 and 10:19:04, as the DOS fields pack them.
	const (
		dosDate = 2 | 1<<5 | (2020-1980)<<9
		dosTime = 4/2 | 19<<5 | 10<<11
	)

	entries := make([]raw, 0, len(fields))

	for _, f := range fields {
		header := stored(f.name, "f\n")
		header.Modified = time.Time{}
		header.ModifiedDate = dosDate //nolint:staticcheck // SA1019: the DOS fields as they are
		header.ModifiedTime = dosTime //nolint:staticcheck // SA1019: the DOS fields as they are
		header.Extra = f.extra

		entries = append(entries, raw{header: header, data: "f\n"})
		names = append(names, f.name)
	}

	return buildRaw(t, filepath.Join(t.TempDir(), "timeless.zip"), entries...), names
}

// extractedIn extracts the archive into a new directory with tool, run in
// the zone, and returns the directory.
func extractedIn(t *testing.T, zone, archive, tool string, env ...string) string {
	t.Helper()

	out := t.TempDir()

	var diag bytes.Buffer

	cmd := exec.CommandContext(t.Context(), tool, "-q", archive, "-d", out)

	cmd.Env = append(append(os.Environ(), "TZ="+zone), env...)
	cmd.Stderr = &diag

	if err := cmd.Run(); err != nil {
		t.Fatalf("%s -q %s -d %s in %s: %v\n%s", tool, archive, out, zone, err, diag.String())
	}

	return out
}

// TestContractTimeFieldWithoutATime: an extra field of a kind that carries
// a universal time, and holds none, leaves the entry its DOS fields, which
// are the wall clock of whoever reads them: listed as stored in any zone,
// and extracted dated at that clock in the zone of the extraction.
func TestContractTimeFieldWithoutATime(t *testing.T) {
	t.Parallel()

	archive, names := timeless(t)

	for zone := range zones() {
		status, stdout, stderr := listedIn(t, zone, archive, os.Args[0], asCommand+"=1")
		if status != unzipcmd.ExitOK || stderr != "" {
			t.Fatalf("%s: exit %d, stderr %q", zone, status, stderr)
		}

		location, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}

		want := time.Date(2020, time.January, 2, 10, 19, 4, 0, location)
		out := extractedIn(t, zone, archive, os.Args[0], asCommand+"=1")

		for _, name := range names {
			if line := "        2  01-02-2020 10:19   " + name + "\n"; !strings.Contains(stdout, line) {
				t.Errorf("%s: no line %q in:\n%s", zone, line, stdout)
			}

			info, statErr := os.Stat(filepath.Join(out, name))
			if statErr != nil {
				t.Fatal(statErr)
			}

			if !info.ModTime().Equal(want) {
				t.Errorf("%s: %s is dated %v, want %v", zone, name, info.ModTime().In(location), want)
			}
		}
	}
}

// TestContractTimeFieldWithoutATimeAsInfoZIP: Info-ZIP lists that archive
// the same in the same zone, and dates what it extracts the same.
func TestContractTimeFieldWithoutATimeAsInfoZIP(t *testing.T) {
	t.Parallel()

	tool := reference.Find(t, "unzip", "-v")
	archive, names := timeless(t)

	for zone := range zones() {
		wantStatus, wantStdout, wantStderr := listedIn(t, zone, archive, tool)

		status, stdout, stderr := listedIn(t, zone, archive, os.Args[0], asCommand+"=1")
		if status != wantStatus || stdout != monthFirst(wantStdout) || stderr != wantStderr {
			t.Errorf("%s: unzip -l: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				zone, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}

		theirs := extractedIn(t, zone, archive, tool)
		ours := extractedIn(t, zone, archive, os.Args[0], asCommand+"=1")

		for _, name := range names {
			want, err := os.Stat(filepath.Join(theirs, name))
			if err != nil {
				t.Fatal(err)
			}

			got, err := os.Stat(filepath.Join(ours, name))
			if err != nil {
				t.Fatal(err)
			}

			if !got.ModTime().Equal(want.ModTime()) {
				t.Errorf("%s: %s is dated %v, Info-ZIP's %v", zone, name, got.ModTime().UTC(), want.ModTime().UTC())
			}
		}
	}
}
