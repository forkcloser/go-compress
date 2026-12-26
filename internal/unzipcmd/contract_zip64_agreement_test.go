package unzipcmd_test

import (
	"encoding/binary"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// disagreements is each archive of two stored members whose end record
// leaves a field to a zip64 end record that differs from it in another,
// which it gives whole: the zip64 record is then not the archive's, and the
// end record stands as written, all ones included. With a length of all
// ones, under a zip64 record of another count or on another disk, bytes are
// missing and the directory would begin before the file; so it would with
// every field all ones. With an offset of all ones the directory is not
// found, past the end of the file. With a count of all ones the zip64
// record and its locator are bytes the end record does not account for,
// the directory is read at its offset as written, and its two headers are
// not the 65535 counted.
func disagreements(sound []byte) []damaged {
	end := endOf(sound)
	length := int(binary.LittleEndian.Uint32(sound[end+lengthField:]))
	offset := int(binary.LittleEndian.Uint32(sound[end+offsetField:]))
	short := func(by int) string { return counted(missing, strconv.Itoa(by)) }
	sizeless := short(math.MaxUint32-length-76) + beforeAll

	return []damaged{
		{"lengthcount", then(oneField(lengthField, 4), bumped(32)), 0, sizeless, false, unzipcmd.ExitFormat},
		{"lengthdisk", then(oneField(lengthField, 4), bumped(16)), 0, sizeless, false, unzipcmd.ExitFormat},
		{
			"offsetlength", then(oneField(offsetField, 4), bumped(40)), 0,
			short(math.MaxUint32-offset-76) + noStart, false, unzipcmd.ExitEnd,
		},
		{
			"alldisk", then(wide(0), bumped(16)), 0,
			short(2*math.MaxUint32-end-76) + beforeAll, false, unzipcmd.ExitFormat,
		},
		{
			"countlength", then(oneField(10, 2), bumped(40)), 2,
			unaccounted() + counted(noHeader, "3"), true, unzipcmd.ExitFormat,
		},
	}
}

// disagree writes the sound archive and each of those in a directory, and
// gives the sound one's name, theirs, and what each is.
func disagree(t *testing.T, dir string) (sound string, changed map[string]string, cases []damaged) {
	t.Helper()

	sound, _ = written(t, dir, nil)
	cases = disagreements([]byte(readFile(t, sound)))

	var each []displaced
	for _, tc := range cases {
		each = append(each, displaced{name: tc.name, change: tc.change})
	}

	_, changed = written(t, dir, each)

	return sound, changed, cases
}

// TestContractZip64EndRecordThatDisagrees: a zip64 end record is the
// archive's when it gives what the end record gives in each field that is
// not all ones, as Info-ZIP has it; one that does not is left out, though a
// field of the end record is all ones and archive/zip would read the
// archive by the zip64 record. The end record then stands as written, and
// what Info-ZIP says of an archive so described is said, with its status.
func TestContractZip64EndRecordThatDisagrees(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound, changed, cases := disagree(t, dir)
	contents := []string{"alpha\n", "bravo\n"}

	for _, tc := range cases {
		archive := changed[tc.name]

		for _, flag := range []string{"-l", "-t"} {
			wantStdout, wantStderr := tc.expected(t, flag, sound, archive)

			status, stdout, stderr := run(t, flag, archive)
			if status != tc.status || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q\nwant\nstdout %q\nstderr %q",
					tc.name, flag, status, stdout, stderr, wantStdout, wantStderr)
			}
		}

		status, stdout, stderr := run(t, "-p", archive)
		if status != tc.status || stdout != strings.Join(contents[:tc.members], "") ||
			stderr != tc.says(t, sound, archive) {
			t.Errorf("%s: unzip -p: exit %d\nstdout %q\nstderr %q", tc.name, status, stdout, stderr)
		}
	}
}

// TestContractZip64EndRecordThatDisagreesAsInfoZIP: the same archives are
// listed, tested, piped and extracted with Info-ZIP's status, standard
// output and standard error.
func TestContractZip64EndRecordThatDisagreesAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, changed, cases := disagree(t, dir)
	out := filepath.Join(dir, "out")

	for _, tc := range cases {
		archive := changed[tc.name]

		for _, args := range [][]string{
			{"-l", archive},
			{"-ql", archive},
			{"-t", archive},
			{"-qt", archive},
			{"-p", archive},
			{"-o", archive, "-d", out},
		} {
			wantStatus, wantStdout, wantStderr := theirs(t, args...)

			status, stdout, stderr := run(t, args...)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s: unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					tc.name, args, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}
