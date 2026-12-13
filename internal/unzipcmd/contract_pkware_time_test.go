package unzipcmd_test

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// pkwareTime is an archive of one entry, "f", whose only universal time,
// the one returned, is in PKWARE's unix extra field. Its DOS fields are a
// clock seven hours and a quarter ahead, an offset no zone has: read as
// local time they are wrong wherever the test runs.
func pkwareTime(t *testing.T) (archive string, when time.Time) {
	t.Helper()

	when = time.Date(2020, time.January, 2, 3, 4, 4, 0, time.UTC)

	const pkwareUnix = 0x000d

	// Access time, modification time, owner and group.
	field := binary.LittleEndian.AppendUint16(nil, pkwareUnix)
	field = binary.LittleEndian.AppendUint16(field, 12)
	field = binary.LittleEndian.AppendUint32(field, uint32(when.Unix()))
	field = binary.LittleEndian.AppendUint32(field, uint32(when.Unix()))
	field = binary.LittleEndian.AppendUint16(field, 0)
	field = binary.LittleEndian.AppendUint16(field, 0)

	header := stored("f", "f\n")
	header.Modified = time.Time{}
	header.ModifiedDate = uint16(2 | 1<<5 | (2020-1980)<<9) //nolint:staticcheck // SA1019: the DOS fields as they are
	header.ModifiedTime = uint16(4/2 | 19<<5 | 10<<11)      //nolint:staticcheck // SA1019: the DOS fields as they are
	header.Extra = field

	return buildRaw(t, filepath.Join(t.TempDir(), "pkware.zip"), raw{header: header, data: "f\n"}), when
}

// TestContractPKWAREUnixTime: an entry whose universal time is in PKWARE's
// unix extra field is extracted dated at that time, not at its DOS fields
// read as local time.
func TestContractPKWAREUnixTime(t *testing.T) {
	t.Parallel()

	archive, when := pkwareTime(t)
	out := t.TempDir()

	mustRun(t, "-q", archive, "-d", out)

	info, err := os.Stat(filepath.Join(out, "f"))
	if err != nil {
		t.Fatal(err)
	}

	if !info.ModTime().Equal(when) {
		t.Errorf("f is dated %v, want %v", info.ModTime().UTC(), when)
	}
}

// TestContractPKWAREUnixTimeAsInfoZIP: Info-ZIP dates the file it extracts
// from that entry the same.
func TestContractPKWAREUnixTimeAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive, _ := pkwareTime(t)
	ours, reference := t.TempDir(), t.TempDir()

	if status, _, stderr := theirs(t, "-q", archive, "-d", reference); status != 0 {
		t.Fatalf("Info-ZIP: exit %d\n%s", status, stderr)
	}

	mustRun(t, "-q", archive, "-d", ours)

	want, err := os.Stat(filepath.Join(reference, "f"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.Stat(filepath.Join(ours, "f"))
	if err != nil {
		t.Fatal(err)
	}

	if !got.ModTime().Equal(want.ModTime()) {
		t.Errorf("f is dated %v, Info-ZIP's %v", got.ModTime().UTC(), want.ModTime().UTC())
	}
}
