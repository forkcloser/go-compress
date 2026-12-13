package unzipcmd_test

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// noCalendar is an archive of two entries whose DOS fields hold what no
// calendar has, and no timestamp field: one with every field zero, a month
// 0 and a day 0, and one with every field full, a month 15, an hour 31 and
// a minute 63. A third entry has a date there is.
func noCalendar(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "dates.zip")

	archive, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	writer := zip.NewWriter(archive)

	for _, entry := range []struct {
		name        string
		date, clock uint16
	}{
		{"zero", 0, 0},
		{"full", 5<<9 | 15<<5 | 31, 31<<11 | 63<<5},
		{"plain", 44<<9 | 5<<5 | 6, 7<<11 | 8<<5},
	} {
		// Without a Modified time the writer stores these as they are, and
		// no timestamp field.
		//nolint:staticcheck // SA1019: the fields as stored are what the test is about
		header := &zip.FileHeader{
			Name:         entry.name,
			Method:       zip.Store,
			ModifiedDate: entry.date,
			ModifiedTime: entry.clock,
		}

		member, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := member.Write([]byte(entry.name)); err != nil {
			t.Fatal(err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	return path
}

// TestContractListingShowsTheStoredDate: an entry with the DOS fields alone
// is listed with what they hold, as Info-ZIP lists it, and not with the
// date a calendar makes of it: month 0, day 0 of 1980 is not the 30th of
// November 1979.
func TestContractListingShowsTheStoredDate(t *testing.T) {
	t.Parallel()

	status, stdout, stderr := run(t, "-l", noCalendar(t))
	if status != unzipcmd.ExitOK || stderr != "" {
		t.Fatalf("exit %d, stderr %q", status, stderr)
	}

	for _, want := range []string{
		"        4  00-00-1980 00:00   zero\n",
		"        4  15-31-1985 31:63   full\n",
		"        5  05-06-2024 07:08   plain\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the listing has no line %q:\n%s", want, stdout)
		}
	}
}

// TestContractListingShowsTheStoredDateAsInfoZIP: the listing is Info-ZIP's.
func TestContractListingShowsTheStoredDateAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive := noCalendar(t)

	wantStatus, wantStdout, wantStderr := theirs(t, "-l", archive)

	// A listing's dates are in the order this command writes them.
	wantStdout = monthFirst(wantStdout)

	if status, stdout, stderr := run(
		t,
		"-l",
		archive,
	); status != wantStatus || stdout != wantStdout ||
		stderr != wantStderr {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
			status, stdout, stderr, wantStatus, wantStdout, wantStderr)
	}
}
