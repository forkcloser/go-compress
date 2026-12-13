//go:build unix

package zipcmd_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forkcloser/go-compress/internal/reference"
	"github.com/forkcloser/go-compress/internal/zipcmd"
)

// asCommand, set, makes this test binary the zip command: a run in a zone
// of its own is a child process, the zone being read once a process.
const asCommand = "COMPRESS_TEST_RUN_AS_ZIP"

func TestMain(m *testing.M) {
	if os.Getenv(asCommand) != "" {
		os.Exit(zipcmd.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, "test"))
	}

	m.Run()
}

// zoned runs tool in dir, in the zone.
func zoned(t *testing.T, dir, zone, tool string, args ...string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), tool, args...)
	cmd.Dir = dir

	cmd.Env = append(os.Environ(), "TZ="+zone, asCommand+"=1")

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("TZ=%s %s %s: %v\n%s", zone, tool, strings.Join(args, " "), err, out)
	}
}

// latestRow is an archive of "new", a file dated 2020-01-02 03:04:06 in
// universal time, written in one zone and given the time of its latest
// entry by -o in another.
type latestRow struct {
	name    string
	wrote   string
	options string // of the run that writes the archive
	read    string
	adding  bool          // -o in a run that adds "old", a file of the day before
	shift   time.Duration // of the archive's time from the file's
}

func latestRows() []latestRow {
	const tokyo, phoenix = "Asia/Tokyo", "America/Phoenix"

	return []latestRow{
		{name: "DOS fields alone", wrote: tokyo, options: "-qX", read: tokyo},
		{name: "DOS fields alone, adding an older file", wrote: tokyo, options: "-qX", read: tokyo, adding: true},
		// The wall clock of a zone seven hours behind universal time, read
		// in one nine hours ahead.
		{
			name:    "DOS fields alone, from another zone",
			wrote:   phoenix,
			options: "-qX",
			read:    tokyo,
			shift:   -16 * time.Hour,
		},
		{name: "universal time", wrote: phoenix, options: "-q", read: tokyo},
		{name: "universal time, adding an older file", wrote: phoenix, options: "-q", read: tokyo, adding: true},
	}
}

// latest is the time tool's -o gives the row's archive.
func latest(t *testing.T, tool string, row latestRow) (archive, file time.Time) {
	t.Helper()

	dir := t.TempDir()
	file = time.Date(2020, time.January, 2, 3, 4, 6, 0, time.UTC)

	for name, when := range map[string]time.Time{"new": file, "old": file.Add(-24 * time.Hour)} {
		writeFile(t, filepath.Join(dir, name), name)

		if err := os.Chtimes(filepath.Join(dir, name), when, when); err != nil {
			t.Fatal(err)
		}
	}

	zoned(t, dir, row.wrote, tool, row.options, "a.zip", "new")

	if row.adding {
		zoned(t, dir, row.read, tool, row.options, "-o", "a.zip", "old")
	} else {
		zoned(t, dir, row.read, tool, "-o", "a.zip")
	}

	info, err := os.Stat(filepath.Join(dir, "a.zip"))
	if err != nil {
		t.Fatal(err)
	}

	return info.ModTime(), file
}

// TestContractLatestEntryTime: -o dates the archive at its latest entry as
// Info-ZIP reads an entry's time: the universal time it carries, wherever
// it was written; the DOS fields, when it has no other, as a wall clock in
// the zone of the run.
func TestContractLatestEntryTime(t *testing.T) {
	for _, row := range latestRows() {
		archive, file := latest(t, os.Args[0], row)
		if want := file.Add(row.shift); !archive.Equal(want) {
			t.Errorf("%s: the archive is dated %v, want %v", row.name, archive.UTC(), want)
		}
	}
}

// TestContractLatestEntryTimeAsInfoZIP: Info-ZIP's zip dates the archive
// the same.
func TestContractLatestEntryTimeAsInfoZIP(t *testing.T) {
	theirZip := reference.Find(t, "zip", "-v")

	for _, row := range latestRows() {
		ours, _ := latest(t, os.Args[0], row)

		theirs, _ := latest(t, theirZip, row)
		if !ours.Equal(theirs) {
			t.Errorf("%s: the archive is dated %v, Info-ZIP's %v", row.name, ours.UTC(), theirs.UTC())
		}
	}
}
