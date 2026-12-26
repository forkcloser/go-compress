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

// counting is an archive that has a zip64 end record, with numbers in the
// fields that name its disks: the disk the locator puts the record on, the
// disk the record says it is on, and how many disks the locator counts.
func counting(led, own, disks uint32) func([]byte) []byte {
	return func(wide []byte) []byte {
		changed := bytes.Clone(wide)
		locator := endOf(changed) - 20

		binary.LittleEndian.PutUint32(changed[locator+4:], led)
		binary.LittleEndian.PutUint32(changed[locator+16:], disks)
		binary.LittleEndian.PutUint32(changed[locator-56+16:], own)

		return changed
	}
}

// led is each archive whose zip64 locator is not of one disk, or
// leads to a record on another disk than the first, and is followed as
// Info-ZIP follows it: from an end record of the last of the disks the
// locator counts, or of a disk of all ones, to a record on the disk the
// locator names. The end record's fields are whole, or all ones, which
// archive/zip does not read the archive by. The warning of several parts
// is for an end record of another disk than the first: by its own number,
// or by the locator's when its own is all ones, a field it then leaves to
// the zip64 record: no end record is looked for after the directory, and
// four bytes between the two are not noted.
func led() []displaced {
	const ones = math.MaxUint16

	return []displaced{
		{
			"lastoftwo",
			then(then(oneField(10, 0), counting(0, 0, 2)), onDisk(1, 0)),
			manyParts,
			unzipcmd.ExitWarning,
			true,
		},
		{"widelastoftwo", then(then(wide(0), counting(0, 0, 2)), onDisk(1, 0)), manyParts, unzipcmd.ExitWarning, true},
		{
			"lastofthree",
			then(then(oneField(10, 0), counting(1, 1, 3)), onDisk(2, 0)),
			manyParts,
			unzipcmd.ExitWarning,
			true,
		},
		{
			"lastofmany",
			then(then(wide(0), counting(0, 0, ones)), onDisk(ones-1, 0)),
			manyParts,
			unzipcmd.ExitWarning,
			true,
		},
		{"onesoftwo", then(then(wide(0), counting(0, 0, 2)), onDisk(ones, 0)), "", unzipcmd.ExitOK, true},
		{"onesofnone", then(then(wide(0), counting(0, 0, 0)), onDisk(ones, 0)), "", unzipcmd.ExitOK, true},
		{"onesonthird", then(then(wide(0), counting(3, 3, 1)), onDisk(ones, 0)), manyParts, unzipcmd.ExitWarning, true},
		{
			"onesonthirdgap", then(then(oneField(4, 2), counting(3, 3, 1)), gapped(true)),
			manyParts, unzipcmd.ExitWarning, true,
		},
		{"onfifth", then(wide(0), counting(5, 5, 1)), "", unzipcmd.ExitOK, true},
		{"wholeonfifth", then(oneField(10, 0), counting(5, 5, 1)), "", unzipcmd.ExitOK, true},
	}
}

// unled is each archive whose zip64 locator is not followed, as
// Info-ZIP does not follow it: its end record, whose fields are whole, is
// of another disk than the last of those the locator counts, which are
// two, three, none, or one more than sixteen bits count; or the record is
// on another disk than the one the locator names. The record and the
// locator are then bytes the end record does not account for.
func unled() []displaced {
	whole := oneField(10, 0)

	return []displaced{
		{"firstoftwo", then(whole, counting(0, 0, 2)), unaccounted(), unzipcmd.ExitError, true},
		{
			"secondofthree",
			then(then(whole, counting(0, 0, 3)), onDisk(1, 0)),
			manyParts + unaccounted(),
			unzipcmd.ExitError,
			true,
		},
		{"firstofnone", then(whole, counting(0, 0, 0)), unaccounted(), unzipcmd.ExitError, true},
		{"firstof65537", then(whole, counting(0, 0, 1<<16+1)), unaccounted(), unzipcmd.ExitError, true},
		{"ledtofifth", then(whole, counting(5, 0, 1)), unaccounted(), unzipcmd.ExitError, true},
		{"recordonfifth", then(whole, counting(0, 5, 1)), unaccounted(), unzipcmd.ExitError, true},
	}
}

// TestContractZip64LocatorOfSeveralDisks: an archive whose zip64 locator
// counts several disks, or puts the record on another than the first, is
// read by its zip64 end record when Info-ZIP's two comparisons hold, and
// by its end record as written when one does not.
func TestContractZip64LocatorOfSeveralDisks(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound, changed := written(t, dir, led())

	for _, tc := range led() {
		tc.reads(t, dir, sound, changed[tc.name])
	}

	_, changed = written(t, dir, unled())

	for _, tc := range unled() {
		archive := changed[tc.name]

		status, stdout, stderr := run(t, "-p", archive)
		if status != tc.status || stdout != "alpha\nbravo\n" ||
			!strings.HasPrefix(stderr, of(tc.said, "NAME", archive)) {
			t.Errorf("%s: unzip -p: exit %d\nstdout %q\nstderr %q", tc.name, status, stdout, stderr)
		}
	}
}

// TestContractZip64LocatorOfSeveralDisksAsInfoZIP: the same archives are
// listed, tested, piped and extracted with Info-ZIP's status, standard
// output and standard error.
func TestContractZip64LocatorOfSeveralDisksAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	cases := append(led(), unled()...)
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
