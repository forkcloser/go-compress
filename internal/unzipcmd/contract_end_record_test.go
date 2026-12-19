package unzipcmd_test

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// What Info-ZIP says of an end record that is not where the directory it
// describes ends, with NAME for the archive's name.
const (
	extraBytes = "warning [NAME]:  COUNT at beginning or within zipfile\n  (attempting to process anyway)\n"
	missing    = "error [NAME]:  missing COUNT bytes in zipfile\n  (attempting to process anyway)\n"
	nullOffset = "error [NAME]:  NULL central directory offset\n  (attempting to process anyway)\n"
	tooLong    = "error [NAME]:  reported length of central directory is\n" +
		"  COUNT bytes too long (Atari STZip zipfile?  J.H.Holm ZIPSPLIT 1.1\n" +
		"  zipfile?).  Compensating...\n"
)

// unaccounted is what is said of a zip64 end record and its locator that
// are not the archive's, before an end record that gives the directory its
// place.
func unaccounted() string {
	return counted(extraBytes, "76 extra bytes") + counted(tooLong, "-76")
}

// counted is one of those lines with its count.
func counted(line, count string) string {
	return strings.ReplaceAll(line, "COUNT", count)
}

// displaced is an archive of two stored members, changed so that its end
// record is not where the directory it describes ends: what the change is,
// what is said of the archive, the status that earns, and whether its
// members are still read, which they are when the directory and all of them
// are off by the same number of bytes.
type displaced struct {
	name    string
	change  func(sound []byte) []byte
	said    string
	status  int
	members bool
}

// endOf is where the end record of an archive begins.
func endOf(archive []byte) int {
	return bytes.LastIndex(archive, []byte("PK\x05\x06"))
}

// field is the archive with four bytes of its end record, at some place in
// it, moved by a number.
func field(place, by int) func([]byte) []byte {
	return func(sound []byte) []byte {
		changed := bytes.Clone(sound)
		at := changed[endOf(changed)+place:]

		binary.LittleEndian.PutUint32(at, uint32(int(binary.LittleEndian.Uint32(at))+by))

		return changed
	}
}

// unplaced is the archive with no offset for its directory in its end
// record.
func unplaced(sound []byte) []byte {
	changed := bytes.Clone(sound)

	binary.LittleEndian.PutUint32(changed[endOf(changed)+offsetField:], 0)

	return changed
}

// The directory's length and its offset in the end record.
const (
	lengthField = 12
	offsetField = 16
)

// after is the archive with bytes before it that it does not account for.
func after(junk string) func([]byte) []byte {
	return func(sound []byte) []byte {
		return append([]byte(junk), sound...)
	}
}

// wide is the archive with a zip64 end record and its locator before an end
// record whose count, length and offset are all ones: the zip64 record gives
// what the end record gave, its offset moved by a number.
func wide(by int) func([]byte) []byte {
	return func(sound []byte) []byte {
		end := endOf(sound)
		count := uint64(binary.LittleEndian.Uint16(sound[end+10:]))
		length := uint64(binary.LittleEndian.Uint32(sound[end+lengthField:]))
		offset := uint64(int(binary.LittleEndian.Uint32(sound[end+offsetField:])) + by)

		changed := bytes.Clone(sound[:end])

		changed = append(changed, "PK\x06\x06"...)
		changed = binary.LittleEndian.AppendUint64(changed, 44)
		changed = binary.LittleEndian.AppendUint16(changed, 45)
		changed = binary.LittleEndian.AppendUint16(changed, 45)
		changed = binary.LittleEndian.AppendUint32(changed, 0)
		changed = binary.LittleEndian.AppendUint32(changed, 0)
		changed = binary.LittleEndian.AppendUint64(changed, count)
		changed = binary.LittleEndian.AppendUint64(changed, count)
		changed = binary.LittleEndian.AppendUint64(changed, length)
		changed = binary.LittleEndian.AppendUint64(changed, offset)

		changed = append(changed, "PK\x06\x07"...)
		changed = binary.LittleEndian.AppendUint32(changed, 0)
		changed = binary.LittleEndian.AppendUint64(changed, uint64(end))
		changed = binary.LittleEndian.AppendUint32(changed, 1)

		changed = append(changed, "PK\x05\x06\x00\x00\x00\x00"...)
		changed = append(changed, bytes.Repeat([]byte{0xff}, 12)...)

		return append(changed, 0, 0)
	}
}

// oneField is the archive with a zip64 end record, sound, and one field of
// the end record alone all ones: the two bytes of the count or the four of
// the length or of the offset.
func oneField(place, width int) func([]byte) []byte {
	return func(sound []byte) []byte {
		changed := wide(0)(sound)
		end := endOf(changed)

		copy(changed[end+8:], sound[endOf(sound)+8:endOf(sound)+20])
		copy(changed[end+place:], bytes.Repeat([]byte{0xff}, width))

		return changed
	}
}

// differing is the archive with a zip64 end record and its locator before
// an end record whose fields are whole, one field of the zip64 record, at
// some place in it, one more than what the end record gives.
func differing(place int) func([]byte) []byte {
	return then(oneField(10, 0), bumped(place))
}

// bumped is an archive that has a zip64 end record with one field of that
// record, at some place in it, one more.
func bumped(place int) func([]byte) []byte {
	return func(wide []byte) []byte {
		changed := bytes.Clone(wide)

		changed[endOf(changed)-20-56+place]++

		return changed
	}
}

// displacements is each way the end record is not where its directory ends,
// one of them in a file longer than the part an end record is looked for
// in, with the archives that are sound: as written, and with a zip64 end
// record that one field of the end record, all of them or none send to,
// or that a field archive/zip does not read does: the disk of the
// directory, the count on the disk.
func displacements() []displaced {
	return []displaced{
		{"sound", bytes.Clone, "", unzipcmd.ExitOK, true},
		{"lead", after("JUNKJUNK"), counted(extraBytes, "8 extra bytes"), unzipcmd.ExitWarning, true},
		{"lead1", after("J"), counted(extraBytes, "1 extra byte"), unzipcmd.ExitWarning, true},
		{
			"far", after(strings.Repeat("J", 70000)),
			counted(extraBytes, "70000 extra bytes"), unzipcmd.ExitWarning, true,
		},
		{"low", field(offsetField, -7), counted(extraBytes, "7 extra bytes"), unzipcmd.ExitWarning, false},
		{"high", field(offsetField, 7), counted(missing, "7"), unzipcmd.ExitError, false},
		{
			"short", field(lengthField, -10),
			counted(extraBytes, "10 extra bytes") + counted(tooLong, "-10"), unzipcmd.ExitError, true,
		},
		{"null", unplaced, nullOffset, unzipcmd.ExitError, false},
		{"wide", wide(0), "", unzipcmd.ExitOK, true},
		{"widecount", oneField(10, 2), "", unzipcmd.ExitOK, true},
		{"widelength", oneField(lengthField, 4), "", unzipcmd.ExitOK, true},
		{"wideoffset", oneField(offsetField, 4), "", unzipcmd.ExitOK, true},
		{"widewhole", oneField(10, 0), "", unzipcmd.ExitOK, true},
		{"widestart", oneField(6, 2), "", unzipcmd.ExitOK, true},
		{"widehere", oneField(8, 2), "", unzipcmd.ExitOK, true},
		{"widehigh", wide(7), counted(missing, "7"), unzipcmd.ExitError, false},
		{"widelow", wide(-7), counted(extraBytes, "7 extra bytes"), unzipcmd.ExitWarning, false},
	}
}

// displace writes the sound archive and each changed one in a directory,
// and gives the sound one's name and theirs.
func displace(t *testing.T, dir string) (sound string, changed map[string]string) {
	t.Helper()

	return written(t, dir, displacements())
}

// written writes a sound archive of two stored members, and each way it is
// changed in a directory, and gives the sound one's name and theirs.
func written(t *testing.T, dir string, cases []displaced) (sound string, changed map[string]string) {
	t.Helper()

	sound = build(t, filepath.Join(t.TempDir(), "sound.zip"),
		member{name: "a.txt", data: "alpha\n", store: true},
		member{name: "b.txt", data: "bravo\n", store: true})

	content := []byte(readFile(t, sound))
	changed = map[string]string{}

	for _, tc := range cases {
		changed[tc.name] = filepath.Join(dir, tc.name+".zip")

		if err := os.WriteFile(changed[tc.name], tc.change(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return sound, changed
}

// of is what was written of one archive, as it reads of another.
func of(text, one, other string) string {
	return strings.ReplaceAll(text, one, other)
}

// TestContractEndRecordAwayFromItsDirectory: an archive whose end record
// is not where the directory it describes ends is read as the sound one is,
// after Info-ZIP's words for the difference, on standard error and under
// -t on standard output after the line that names the archive; the status
// is the warning's or the error's when nothing worse happens. A zip64 end
// record is the one that counts when a field of the end record sends to it;
// when none does, the directory still ends at a zip64 end record that
// agrees with the end record, as in an archive zip writes from standard
// input, and nothing is said of it.
func TestContractEndRecordAwayFromItsDirectory(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound, changed := displace(t, dir)

	for _, tc := range displacements() {
		tc.reads(t, dir, sound, changed[tc.name])
	}
}

// reads checks that the changed archive is listed as the sound one is,
// after what is said of it, and with its status; and tested, piped and
// extracted so when its members are read.
func (d displaced) reads(t *testing.T, dir, sound, archive string) {
	t.Helper()

	d.readsAfter(t, dir, sound, archive, "")
}

// readsAfter is reads for a changed archive that has a comment, which the
// sound one has not: what is displayed of it is shown, after the line that
// names the archive and before anything said of it, unless -q.
func (d displaced) readsAfter(t *testing.T, dir, sound, archive, shown string) {
	t.Helper()

	said := of(d.said, "NAME", archive)
	named := "Archive:  " + archive + "\n"

	for flag, comment := range map[string]string{"-l": shown, "-ql": ""} {
		want := strings.Replace(of(mustRun(t, flag, sound), sound, archive), named, named+comment, 1)

		status, stdout, stderr := run(t, flag, archive)
		if status != d.status || stdout != want || stderr != said {
			t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q", d.name, flag, status, stdout, stderr)
		}
	}

	if !d.members {
		return
	}

	tested := strings.Replace(of(mustRun(t, "-t", sound), sound, archive), named, named+shown+said, 1)

	status, stdout, stderr := run(t, "-t", archive)
	if status != d.status || stdout != tested || stderr != "" {
		t.Errorf("%s: unzip -t: exit %d\nstdout %q\nstderr %q", d.name, status, stdout, stderr)
	}

	status, stdout, stderr = run(t, "-p", archive)
	if status != d.status || stdout != "alpha\nbravo\n" || stderr != said {
		t.Errorf("%s: unzip -p: exit %d\nstdout %q\nstderr %q", d.name, status, stdout, stderr)
	}

	out := filepath.Join(dir, "out", d.name)

	status, _, stderr = run(t, "-q", archive, "-d", out)
	if status != d.status || stderr != said || readFile(t, filepath.Join(out, "b.txt")) != "bravo\n" {
		t.Errorf("%s: unzip -q -d: exit %d\nstderr %q", d.name, status, stderr)
	}
}

// compared are the runs on the changed archive that are compared with
// Info-ZIP's: listings, and a test, a pipe and an extraction when its
// members are read.
func (d displaced) compared(archive, out string) [][]string {
	runs := [][]string{{"-l", archive}, {"-ql", archive}}

	if d.members {
		runs = append(runs, []string{"-t", archive}, []string{"-p", archive}, []string{"-o", archive, "-d", out})
	}

	return runs
}

// junkThenEmpty is an archive without a member after eight bytes it does
// not account for.
func junkThenEmpty(t *testing.T, dir string) string {
	t.Helper()

	archive := filepath.Join(dir, "emptylead.zip")
	if err := os.WriteFile(archive, []byte("JUNKJUNKPK\x05\x06"+strings.Repeat("\x00", 18)), 0o644); err != nil {
		t.Fatal(err)
	}

	return archive
}

// TestContractEmptyArchiveAfterOtherBytes: the bytes before an archive
// without a member are said before it is said to be empty, and the status
// is the warning's.
func TestContractEmptyArchiveAfterOtherBytes(t *testing.T) {
	t.Parallel()

	archive := junkThenEmpty(t, t.TempDir())
	want := of(counted(extraBytes, "8 extra bytes"), "NAME", archive) + "warning [" + archive + "]:  zipfile is empty\n"

	status, stdout, stderr := run(t, "-l", archive)
	if status != unzipcmd.ExitWarning || stdout != "Archive:  "+archive+"\n" || stderr != want {
		t.Errorf("unzip -l: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// junkThenCommented is the sound archive with a comment of two thousand
// bytes, after eight bytes it does not account for: its end record is
// further from the end of the file than most are.
func junkThenCommented(t *testing.T, dir string) string {
	t.Helper()

	sound, _ := displace(t, t.TempDir())
	content := []byte(readFile(t, sound))

	binary.LittleEndian.PutUint16(content[endOf(content)+20:], 2000)

	content = append([]byte("JUNKJUNK"), content...)
	content = append(content, bytes.Repeat([]byte("c"), 2000)...)

	archive := filepath.Join(dir, "commented.zip")
	if err := os.WriteFile(archive, content, 0o644); err != nil {
		t.Fatal(err)
	}

	return archive
}

// TestContractEndRecordBeforeALongComment: the end record is found before
// a comment of two thousand bytes, and the bytes before the archive are
// said.
func TestContractEndRecordBeforeALongComment(t *testing.T) {
	t.Parallel()

	archive := junkThenCommented(t, t.TempDir())

	status, _, stderr := run(t, "-ql", archive)
	if status != unzipcmd.ExitWarning || stderr != of(counted(extraBytes, "8 extra bytes"), "NAME", archive) {
		t.Errorf("unzip -ql: exit %d\nstderr %q", status, stderr)
	}
}

// TestContractAPatternCountsAnArchiveByItsEndRecord: of the archives a
// pattern finds, one whose end record earns a warning is counted with
// those that had warnings and one whose end record earns an error with
// those that had fatal errors, and the status is the highest.
func TestContractAPatternCountsAnArchiveByItsEndRecord(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, changed := displace(t, dir)

	for name, archive := range changed {
		if name != "sound" && name != "lead" && name != "high" {
			if err := os.Remove(archive); err != nil {
				t.Fatal(err)
			}
		}
	}

	closing := "\n1 archive was successfully processed.\n1 archive had warnings but no fatal errors.\n" +
		"1 archive had fatal errors.\n"

	status, _, stderr := run(t, "-l", filepath.Join(dir, "*.zip"))
	if status != unzipcmd.ExitError || !strings.HasSuffix(stderr, closing) {
		t.Errorf("unzip -l *.zip: exit %d\nstderr %q", status, stderr)
	}
}

// TestContractEndRecordAwayFromItsDirectoryAsInfoZIP: the same archives are
// listed, and those whose members are read are tested, piped and extracted,
// with Info-ZIP's status, standard output and standard error.
func TestContractEndRecordAwayFromItsDirectoryAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, changed := displace(t, dir)
	out := filepath.Join(dir, "out")

	// The comment is not printed under -q.
	runs := map[string][][]string{
		"emptylead": {{"-l", junkThenEmpty(t, dir)}, {"-t", junkThenEmpty(t, dir)}},
		"commented": {{"-ql", junkThenCommented(t, dir)}},
	}

	for _, tc := range displacements() {
		runs[tc.name] = tc.compared(changed[tc.name], out)
	}

	for name, each := range runs {
		for _, args := range each {
			wantStatus, wantStdout, wantStderr := theirs(t, args...)

			status, stdout, stderr := run(t, args...)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s: unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					name, args, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}
