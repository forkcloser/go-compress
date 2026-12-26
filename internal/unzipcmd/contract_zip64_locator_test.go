package unzipcmd_test

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// What Info-ZIP says of a zip64 end record that is not where its locator
// says: found right before the locator, and found at neither place.
const (
	recordElsewhere = "error: End-of-centdir-64 signature not where expected (prepended bytes?)\n" +
		"  (attempting to process anyway)\n"
	noRecord64 = "fatal error: read failure while seeking for End-of-centdir-64 signature.\n" +
		"  This zipfile is corrupt.\n"
)

// said is an archive that has a zip64 end record with what its locator says
// of the record's place moved by a number.
func said(by int) func([]byte) []byte {
	return func(wide []byte) []byte {
		changed := bytes.Clone(wide)
		at := changed[endOf(changed)-12:]

		binary.LittleEndian.PutUint64(at, uint64(int(binary.LittleEndian.Uint64(at))+by))

		return changed
	}
}

// recordless is an archive that has a zip64 end record with no signature
// where that record begins.
func recordless(wide []byte) []byte {
	changed := bytes.Clone(wide)

	copy(changed[endOf(changed)-20-56:], "XXXX")

	return changed
}

// inComment is an archive that has a zip64 end record with a copy of that
// record for its comment, which is where its locator says the record is.
func inComment(wide []byte) []byte {
	end := endOf(wide)
	changed := bytes.Clone(wide[:end+22])

	binary.LittleEndian.PutUint64(changed[end-12:], uint64(end+22))
	binary.LittleEndian.PutUint16(changed[end+20:], 56)

	return append(changed, wide[end-20-56:end-20]...)
}

// misled is each way a zip64 locator does not lead to the zip64 end record,
// in an archive whose end record sends to that record, count, length and
// offset all ones, and in one whose end record is whole. The record is
// before the locator and not where it says: after bytes the archive does
// not account for, and under a locator that says five bytes less. There is
// no record: no signature where the locator says nor before the locator;
// a locator that says its own place, where no record reads whole, though
// one stands before it; and a locator that says a place past itself, by a
// byte, by 1<<40, which Info-ZIP 6.00 reads as 0 for the byte it leaves
// out, and in the comment, where a record is.
func misled() []displaced {
	lead, low := after("JUNKJUNK"), said(-5)
	led := recordElsewhere + counted(extraBytes, "8 extra bytes")

	return []displaced{
		{"lead", then(wide(0), lead), led, unzipcmd.ExitWarning, true},
		{"leadwhole", then(oneField(10, 0), lead), led, unzipcmd.ExitWarning, true},
		{"low", then(wide(0), low), recordElsewhere, unzipcmd.ExitOK, true},
		{"lowwhole", then(oneField(10, 0), low), recordElsewhere, unzipcmd.ExitOK, true},
		{"norecord", then(wide(0), recordless), noRecord64, unzipcmd.ExitArchive, false},
		{"norecordwhole", then(oneField(10, 0), recordless), noRecord64, unzipcmd.ExitArchive, false},
		{"self", then(wide(0), said(56)), noRecord64, unzipcmd.ExitArchive, false},
		{"past", then(wide(0), said(57)), noRecord64, unzipcmd.ExitArchive, false},
		{"pastrecord", then(wide(0), inComment), noRecord64, unzipcmd.ExitArchive, false},
		{"pastwhole", then(oneField(10, 0), said(57)), noRecord64, unzipcmd.ExitArchive, false},
		{"far", then(wide(0), said(1<<40)), noRecord64, unzipcmd.ExitArchive, false},
	}
}

// TestContractZip64EndRecordAwayFromItsLocator: a zip64 end record that is
// not where its locator says is looked for right before the locator, where
// it stands when the archive follows other bytes; found there, the archive
// is read from it as the sound one is, after Info-ZIP's line for it, which
// comes before what is said of the bytes, on standard error, and under -t
// on standard output after the line that names the archive; an archive
// that is not announced is named before the line. A locator that leads to
// no record at either place, or past itself, makes the file no archive,
// with Info-ZIP's words for it where the missing end record's would be,
// status 9, and no member read: whatever the end record says, and though
// archive/zip reads the archive when that record is whole.
func TestContractZip64EndRecordAwayFromItsLocator(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound, changed := written(t, dir, misled())

	for _, tc := range misled() {
		archive := changed[tc.name]
		named := "Archive:  " + archive + "\n"
		said := of(tc.said, "NAME", archive)
		quietly := "[" + archive + "]\n" + said

		// The comment of the end record is displayed whatever its locator
		// leads to: a record's signature and the low byte of its size,
		// before the first NUL byte.
		if tc.name == "pastrecord" {
			named += "PK\x06\x06,\n"
		}

		if !tc.members {
			closing := noneUnder(archive)

			for flag, want := range map[string][2]string{
				"-l": {named, said + closing}, "-ql": {"", quietly + closing}, "-t": {named + said + closing, ""},
			} {
				status, stdout, stderr := run(t, flag, archive)
				if status != tc.status || stdout != want[0] || stderr != want[1] {
					t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q", tc.name, flag, status, stdout, stderr)
				}
			}

			continue
		}

		for flag, want := range map[string]string{"-l": said, "-ql": quietly} {
			status, stdout, stderr := run(t, flag, archive)
			if status != tc.status || stdout != of(mustRun(t, flag, sound), sound, archive) || stderr != want {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q", tc.name, flag, status, stdout, stderr)
			}
		}

		tested := strings.Replace(of(mustRun(t, "-t", sound), sound, archive), named, named+said, 1)

		status, stdout, stderr := run(t, "-t", archive)
		if status != tc.status || stdout != tested || stderr != "" {
			t.Errorf("%s: unzip -t: exit %d\nstdout %q\nstderr %q", tc.name, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-p", archive)
		if status != tc.status || stdout != "alpha\nbravo\n" || stderr != quietly {
			t.Errorf("%s: unzip -p: exit %d\nstdout %q\nstderr %q", tc.name, status, stdout, stderr)
		}

		out := filepath.Join(dir, "out", tc.name)

		status, _, stderr = run(t, "-q", archive, "-d", out)
		if status != tc.status || stderr != quietly || readFile(t, filepath.Join(out, "b.txt")) != "bravo\n" {
			t.Errorf("%s: unzip -q -d: exit %d\nstderr %q", tc.name, status, stderr)
		}
	}
}

// TestContractZip64EndRecordAwayFromItsLocatorAsInfoZIP: the same archives
// are listed and tested, and those that are read are piped and extracted,
// with Info-ZIP's status, standard output and standard error.
func TestContractZip64EndRecordAwayFromItsLocatorAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, changed := written(t, dir, misled())
	out := filepath.Join(dir, "out")

	for _, tc := range misled() {
		// Info-ZIP 6.00 leaves the sixth byte of the place out: it reads this
		// one as 0, and finds the record by its guess.
		if tc.name == "far" {
			continue
		}

		archive := changed[tc.name]
		runs := [][]string{{"-ql", archive}, {"-qt", archive}}

		// The comment, which Info-ZIP prints, is not printed under -q.
		if tc.name != "pastrecord" {
			runs = append(runs, []string{"-l", archive}, []string{"-t", archive})
		}

		if tc.members {
			runs = append(runs, []string{"-p", archive}, []string{"-o", archive, "-d", out})
		}

		for _, args := range runs {
			wantStatus, wantStdout, wantStderr := theirs(t, args...)

			status, stdout, stderr := run(t, args...)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s: unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					tc.name, args, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}
