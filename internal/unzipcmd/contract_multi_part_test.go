package unzipcmd_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// manyParts is Info-ZIP's warning for an archive whose end record is of
// another disk than the first.
const manyParts = "warning [NAME]:  zipfile claims to be last disk of a multi-part archive;\n" +
	"  attempting to process anyway, assuming all parts have been concatenated\n" +
	"  together in order.  Expect \"errors\" and warnings...true multi-part support\n" +
	"  doesn't exist yet (coming soon).\n"

// onDisk is the archive with numbers in the two fields of its end record
// that name a disk: its own, and the one its directory starts on.
func onDisk(own, start uint16) func([]byte) []byte {
	return func(sound []byte) []byte {
		changed := bytes.Clone(sound)
		end := endOf(changed)

		binary.LittleEndian.PutUint16(changed[end+4:], own)
		binary.LittleEndian.PutUint16(changed[end+6:], start)

		return changed
	}
}

// parted is each archive whose end record names a disk: its own, which is
// the warning unless it is the first, all ones included when no zip64 end
// record gives it; and the one of its directory alone, of which nothing is
// said. The warning comes before what is said of bytes that are not
// accounted for or are missing, and takes nothing from an error's status.
func parted() []displaced {
	return []displaced{
		{"disk", onDisk(1, 0), manyParts, unzipcmd.ExitWarning, true},
		{"diskboth", onDisk(1, 1), manyParts, unzipcmd.ExitWarning, true},
		{"diskones", onDisk(math.MaxUint16, 0), manyParts, unzipcmd.ExitWarning, true},
		{"start", onDisk(0, 1), "", unzipcmd.ExitOK, true},
		{
			"disklead", then(after("JUNKJUNK"), onDisk(1, 0)),
			manyParts + counted(extraBytes, "8 extra bytes"), unzipcmd.ExitWarning, true,
		},
		{
			"diskhigh", then(field(offsetField, 7), onDisk(1, 0)),
			manyParts + counted(missing, "7"), unzipcmd.ExitError, false,
		},
		{"wideones", then(wide(0), onDisk(math.MaxUint16, 0)), "", unzipcmd.ExitOK, true},
		{"wholeones", then(oneField(10, 0), onDisk(math.MaxUint16, 0)), "", unzipcmd.ExitOK, true},
	}
}

// beside is each archive whose end record stands after a zip64 end record
// and its locator that are not the archive's, with what is said of it
// first and whether its members are read. The end record is of a disk of
// all ones, and the zip64 record counts one header more than it does; or
// it is of the second disk, where the locator is of one disk: its fields
// whole, before a record that is sound, and before none where the locator
// says or before the locator; its count, length and offset all ones, which
// then stand as written.
func beside() []displaced {
	second := onDisk(1, 0)

	return []displaced{
		{
			"differsones", then(differing(32), onDisk(math.MaxUint16, 0)),
			manyParts + unaccounted(), unzipcmd.ExitError, true,
		},
		{"wholedisk", then(oneField(10, 0), second), manyParts + unaccounted(), unzipcmd.ExitError, true},
		{
			"norecorddisk", then(then(oneField(10, 0), recordless), second),
			manyParts + unaccounted(), unzipcmd.ExitError, true,
		},
		{"widedisk", then(wide(0), second), manyParts, unzipcmd.ExitFormat, false},
	}
}

// TestContractEndRecordOfAnotherDisk: an archive whose end record is of
// another disk than the first is worked on after Info-ZIP's warning that it
// claims to be the last disk of several, and the status is 1 when nothing
// worse happens. A disk of all ones is the first when a zip64 end record
// that is the archive's gives it, and not otherwise. A zip64 locator of
// one disk is nothing to an end record of the second: the record it leads
// to is not read, nor missed where there is none.
func TestContractEndRecordOfAnotherDisk(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound, changed := written(t, dir, parted())

	for _, tc := range parted() {
		tc.reads(t, dir, sound, changed[tc.name])
	}

	_, changed = written(t, dir, beside())

	for _, tc := range beside() {
		archive := changed[tc.name]

		piped := ""
		if tc.members {
			piped = "alpha\nbravo\n"
		}

		status, stdout, stderr := run(t, "-p", archive)
		if status != tc.status || stdout != piped || !strings.HasPrefix(stderr, of(tc.said, "NAME", archive)) {
			t.Errorf("%s: unzip -p: exit %d\nstdout %q\nstderr %q", tc.name, status, stdout, stderr)
		}
	}
}

// TestContractEndRecordOfAnotherDiskAsInfoZIP: the same archives are
// listed, and those whose members are read are tested, piped and extracted,
// with Info-ZIP's status, standard output and standard error.
func TestContractEndRecordOfAnotherDiskAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cases := parted()

	// Every run is compared, of those the members are not read from too.
	for _, tc := range beside() {
		tc.members = true
		cases = append(cases, tc)
	}

	_, changed := written(t, dir, cases)

	for _, tc := range cases {
		for _, args := range tc.compared(changed[tc.name], filepath.Join(dir, "out")) {
			wantStatus, wantStdout, wantStderr := theirs(t, args...)

			status, stdout, stderr := run(t, args...)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s: unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					tc.name, args, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}
