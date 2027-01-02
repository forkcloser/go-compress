package unzipcmd_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// endNote is Info-ZIP's note for a central directory that no end record
// follows.
const endNote = "\nnote:  didn't find end-of-central-dir signature at end of central dir.\n"

// gapped is an archive with four bytes between its directory and what
// follows it: the end record, or the zip64 one, which its locator still
// leads to. Sized, the lengths the archive gives its directory count them.
func gapped(sized bool) func([]byte) []byte {
	return func(archive []byte) []byte {
		end := endOf(archive)
		wide := end >= 76 && string(archive[end-20:end-16]) == "PK\x06\x07"

		at := end
		if wide {
			at = end - 76
		}

		changed := slices.Concat(archive[:at], []byte("GAPS"), archive[at:])
		end += 4

		if wide {
			said := changed[end-12:]
			binary.LittleEndian.PutUint64(said, binary.LittleEndian.Uint64(said)+4)
		}

		if !sized {
			return changed
		}

		if wide {
			length := changed[end-76+40:]
			binary.LittleEndian.PutUint64(length, binary.LittleEndian.Uint64(length)+4)
		}

		if length := changed[end+lengthField:]; binary.LittleEndian.Uint32(length) != math.MaxUint32 {
			binary.LittleEndian.PutUint32(length, binary.LittleEndian.Uint32(length)+4)
		}

		return changed
	}
}

// echoing is an archive that has a zip64 end record with the sixteen low
// bits of one field of that record, at some place in it, all ones, and the
// rest of the field none.
func echoing(place, width int) func([]byte) []byte {
	return func(wide []byte) []byte {
		changed := bytes.Clone(wide)
		field := changed[endOf(changed)-20-56+place:][:width]

		clear(field)
		binary.LittleEndian.PutUint16(field, math.MaxUint16)

		return changed
	}
}

// unended is each archive whose directory no end record follows, and what
// is said of it before its members. Four bytes stand between the directory
// and the end record, which counts them in the directory's length or does
// not, and then finds the directory at its offset as written, or counts
// more than there is, which archive/zip refuses. A zip64 end
// record that differs from an end record whose fields are whole, in its
// disk, the disk of its directory, its count on the disk, its count, its
// length or its offset, is not the archive's: with its locator it is 76
// bytes the end record does not account for, and no end record where the
// directory ends. A zip64 end record that agrees with the end record is the
// archive's, and the bytes before it are before the end: when every field
// of the end record is whole, and when one is all ones that is so in the
// zip64 record too, which the end record then leaves nothing to: its disk
// among them, which the locator gives.
func unended() []displaced {
	unsized := counted(extraBytes, "4 extra bytes") + counted(tooLong, "-4")

	return []displaced{
		{"gap", gapped(true), "", unzipcmd.ExitWarning, true},
		{"gapunsized", gapped(false), unsized, unzipcmd.ExitError, true},
		{
			"gaplong", then(gapped(false), field(lengthField, 50)),
			counted(missing, "46") + counted(tooLong, "46"), unzipcmd.ExitError, true,
		},
		{"differsdisk", differing(16), unaccounted(), unzipcmd.ExitError, true},
		{"differsstart", differing(20), unaccounted(), unzipcmd.ExitError, true},
		{"differshere", differing(24), unaccounted(), unzipcmd.ExitError, true},
		{"differscount", differing(32), unaccounted(), unzipcmd.ExitError, true},
		{"differslength", differing(40), unaccounted(), unzipcmd.ExitError, true},
		{"differsoffset", differing(48), unaccounted(), unzipcmd.ExitError, true},
		{"wholegap", then(oneField(10, 0), gapped(true)), "", unzipcmd.ExitWarning, true},
		{"wholegapunsized", then(oneField(10, 0), gapped(false)), unsized, unzipcmd.ExitError, true},
		{"samestart", then(then(oneField(6, 2), echoing(20, 4)), gapped(true)), "", unzipcmd.ExitWarning, true},
		{"samehere", then(then(oneField(8, 2), echoing(24, 8)), gapped(true)), "", unzipcmd.ExitWarning, true},
		{
			"samedisk", then(then(oneField(4, 2), counting(math.MaxUint16, math.MaxUint16, 1)), gapped(true)),
			manyParts, unzipcmd.ExitWarning, true,
		},
	}
}

// ended is each archive with four bytes between its directory and its
// zip64 end record that Info-ZIP has no note for: an end record that leaves
// a field to the zip64 one, all ones in it and not in that record, is not
// looked for after the directory. The fields are its disk, the disk of its
// directory, its count on the disk, its count, its length and its offset,
// and all of the last three.
func ended() []displaced {
	return []displaced{
		{"leftdisk", then(oneField(4, 2), gapped(true)), "", unzipcmd.ExitOK, true},
		{"leftstart", then(oneField(6, 2), gapped(true)), "", unzipcmd.ExitOK, true},
		{"lefthere", then(oneField(8, 2), gapped(true)), "", unzipcmd.ExitOK, true},
		{"leftcount", then(oneField(10, 2), gapped(true)), "", unzipcmd.ExitOK, true},
		{"leftlength", then(oneField(lengthField, 4), gapped(true)), "", unzipcmd.ExitOK, true},
		{"leftoffset", then(oneField(offsetField, 4), gapped(true)), "", unzipcmd.ExitOK, true},
		{"leftall", then(wide(0), gapped(true)), "", unzipcmd.ExitOK, true},
	}
}

// TestContractDirectoryNoEndRecordFollows: an archive whose directory, read
// to the count of its end record, is followed by no end record, the plain
// one or the zip64 one the archive has, is worked on as the sound one is,
// and Info-ZIP's note is written after all else: on standard error, and
// under -t on standard output before the summary. But for a listing, the
// note has Info-ZIP's two lines on how the file was transferred after it.
// The status is a warning, which the summary of a test calls a
// warning-error, unless something else happened.
func TestContractDirectoryNoEndRecordFollows(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound, changed := written(t, dir, unended())

	for _, tc := range unended() {
		archive := changed[tc.name]
		named := "Archive:  " + archive + "\n"
		said := of(tc.said, "NAME", archive)

		for _, flag := range []string{"-l", "-ql"} {
			status, stdout, stderr := run(t, flag, archive)
			if status != tc.status || stdout != of(mustRun(t, flag, sound), sound, archive) || stderr != said+endNote {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q", tc.name, flag, status, stdout, stderr)
			}
		}

		tested := strings.Replace(of(mustRun(t, "-t", sound), sound, archive), named, named+said, 1)
		tested = strings.Replace(tested, "No errors detected in compressed data of "+archive+".\n",
			endNote+pleaseCheck+"At least one warning-error was detected in "+archive+".\n", 1)

		status, stdout, stderr := run(t, "-t", archive)
		if status != tc.status || stdout != tested || stderr != "" {
			t.Errorf("%s: unzip -t: exit %d\nstdout %q\nstderr %q", tc.name, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-p", archive)
		if status != tc.status || stdout != "alpha\nbravo\n" || stderr != said+endNote+pleaseCheck {
			t.Errorf("%s: unzip -p: exit %d\nstdout %q\nstderr %q", tc.name, status, stdout, stderr)
		}

		out := filepath.Join(dir, "out", tc.name)

		status, _, stderr = run(t, "-q", archive, "-d", out)
		if status != tc.status || stderr != said+endNote+pleaseCheck ||
			readFile(t, filepath.Join(out, "b.txt")) != "bravo\n" {
			t.Errorf("%s: unzip -q -d: exit %d\nstderr %q", tc.name, status, stderr)
		}
	}
}

// TestContractDirectoryNoEndRecordFollowsAndMembersNamed: the note comes
// after the caution for a pattern that matched nothing, and the status is
// then the pattern's; a listing says nothing of the pattern. A test that
// nothing is left for, with no pattern unmatched, has the note alone to
// call an error, a warning-error, and the status of nothing tested.
func TestContractDirectoryNoEndRecordFollowsAndMembersNamed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound, changed := written(t, dir, unended())
	archive := changed["gap"]
	named := "Archive:  " + archive + "\n"
	caution := "caution: filename not matched:  none\n"
	noted := endNote + pleaseCheck

	_, listed, _ := run(t, "-l", sound, "none")

	for _, tc := range []struct {
		args           []string
		stdout, stderr string
	}{
		{[]string{"-l", archive, "none"}, of(listed, sound, archive), endNote},
		{[]string{"-p", archive, "none"}, "", caution + noted},
		{[]string{"-p", archive, "b.txt", "none"}, "bravo\n", caution + noted},
		{
			[]string{"-t", archive, "b.txt", "none"},
			named + "    testing: b.txt                    OK\n" + caution + noted +
				"At least one error was detected in " + archive + ".\n", "",
		},
		{
			[]string{"-t", archive, "-x", "*"},
			named + noted + "At least one warning-error was detected in " + archive + ".\n", "",
		},
		{[]string{"-tqq", archive, "-x", "*"}, noted, ""},
	} {
		status, stdout, stderr := run(t, tc.args...)
		if status != unzipcmd.ExitNoMatch || stdout != tc.stdout || stderr != tc.stderr {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q", tc.args[:1], status, stdout, stderr)
		}
	}
}

// TestContractDirectoryThatEndsInTheLastBytes: a directory whose last
// header runs over the end record to two bytes before the end of the file
// is followed by no end record, where no four bytes are left to read. Its
// name runs over the bytes that follow it, which its local header's does
// not, and that is said first.
func TestContractDirectoryThatEndsInTheLastBytes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound, _ := written(t, dir, nil)

	content := []byte(readFile(t, sound))
	last := bytes.LastIndex(content, []byte("PK\x01\x02"))
	name := content[last+28:]

	binary.LittleEndian.PutUint16(name, binary.LittleEndian.Uint16(name)+20)

	archive := filepath.Join(dir, "nearend.zip")
	if err := os.WriteFile(archive, content, 0o644); err != nil {
		t.Fatal(err)
	}

	if status, _, stderr := run(t, "-l", archive); status != unzipcmd.ExitWarning || stderr != endNote {
		t.Errorf("unzip -l: exit %d\nstderr %q", status, stderr)
	}

	said := misnamed("b.txtUT\x05", "b.txt") + endNote + pleaseCheck

	status, stdout, stderr := run(t, "-p", archive)
	if status != unzipcmd.ExitWarning || stdout != "alpha\nbravo\n" || stderr != said {
		t.Errorf("unzip -p: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// TestContractDirectoryBeforeANeededZip64EndRecord: no end record is looked
// for after the directory of an archive whose end record leaves a field to
// the zip64 one, as Info-ZIP looks for none: bytes between the two are not
// noted, and the archive reads as the sound one does.
func TestContractDirectoryBeforeANeededZip64EndRecord(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound, changed := written(t, dir, ended())

	for _, tc := range ended() {
		archive := changed[tc.name]

		for _, flag := range []string{"-l", "-t"} {
			status, stdout, stderr := run(t, flag, archive)
			if status != tc.status || stdout != of(mustRun(t, flag, sound), sound, archive) || stderr != "" {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q", tc.name, flag, status, stdout, stderr)
			}
		}

		status, stdout, stderr := run(t, "-p", archive)
		if status != tc.status || stdout != "alpha\nbravo\n" || stderr != "" {
			t.Errorf("%s: unzip -p: exit %d\nstdout %q\nstderr %q", tc.name, status, stdout, stderr)
		}
	}
}

// TestContractDirectoryNoEndRecordFollowsAsInfoZIP: the same archives are
// listed, tested, piped and extracted, and the one with the bytes its end
// record counts is with members named, with Info-ZIP's status, standard
// output and standard error.
func TestContractDirectoryNoEndRecordFollowsAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, changed := written(t, dir, slices.Concat(unended(), ended()))
	out := filepath.Join(dir, "out")

	var runs [][]string

	for _, tc := range slices.Concat(unended(), ended()) {
		archive := changed[tc.name]
		runs = append(runs, []string{"-l", archive}, []string{"-ql", archive}, []string{"-t", archive},
			[]string{"-qt", archive}, []string{"-p", archive}, []string{"-o", archive, "-d", out})
	}

	archive := changed["gap"]
	runs = append(runs, []string{"-l", archive, "none"}, []string{"-p", archive, "none"},
		[]string{"-p", archive, "b.txt", "none"}, []string{"-t", archive, "b.txt", "none"},
		[]string{"-t", archive, "-x", "*"}, []string{"-tqq", archive, "-x", "*"},
		[]string{"-oq", archive, "none", "-d", out})

	for _, args := range runs {
		wantStatus, wantStdout, wantStderr := theirs(t, args...)

		status, stdout, stderr := run(t, args...)
		if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				args, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}
	}
}
