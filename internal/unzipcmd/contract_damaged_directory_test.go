package unzipcmd_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// What Info-ZIP says of a central directory it cannot read to its end, with
// NAME for the archive's name and COUNT for a number.
const (
	pleaseCheck = "  (please check that you have transferred or created the zipfile in the\n" +
		"  appropriate BINARY mode and that you have compiled UnZip properly)\n"
	noStart   = "error [NAME]:  start of central directory not found;\n  zipfile corrupt.\n" + pleaseCheck
	beforeAll = "error [NAME]:  attempt to seek before beginning of zipfile\n" + pleaseCheck
	noHeader  = "error:  expected central file header signature not found (file #COUNT).\n" + pleaseCheck
)

// headersOf is where each header of an archive's central directory begins.
func headersOf(archive []byte) []int {
	places := []int{}

	at := int(binary.LittleEndian.Uint32(archive[endOf(archive)+offsetField:]))
	for string(archive[at:at+4]) == "PK\x01\x02" {
		places = append(places, at)
		at += 46 + int(binary.LittleEndian.Uint16(archive[at+28:])) +
			int(binary.LittleEndian.Uint16(archive[at+30:])) + int(binary.LittleEndian.Uint16(archive[at+32:]))
	}

	return places
}

// unsigned is the archive with the signature of one of its headers, counted
// from 0, written over.
func unsigned(header int) func([]byte) []byte {
	return func(sound []byte) []byte {
		changed := bytes.Clone(sound)

		copy(changed[headersOf(changed)[header]:], "XXXX")

		return changed
	}
}

// recounted is the archive with the count of its end record moved by a
// number.
func recounted(by int) func([]byte) []byte {
	return func(sound []byte) []byte {
		changed := bytes.Clone(sound)
		end := endOf(changed)
		count := uint16(int(binary.LittleEndian.Uint16(changed[end+10:])) + by)

		binary.LittleEndian.PutUint16(changed[end+8:], count)
		binary.LittleEndian.PutUint16(changed[end+10:], count)

		return changed
	}
}

// endedAt is the archive cut some bytes into its last header, then an end
// record that gives the directory the length it is left with.
func endedAt(into int) func([]byte) []byte {
	return func(sound []byte) []byte {
		headers := headersOf(sound)
		end := endOf(sound)
		cut := headers[len(headers)-1] + into

		changed := append(bytes.Clone(sound[:cut]), sound[end:]...)

		binary.LittleEndian.PutUint32(changed[cut+lengthField:], uint32(cut-headers[0]))

		return changed
	}
}

// longNamed is the archive whose last header says its name is longer than
// what is left of the file.
func longNamed(sound []byte) []byte {
	changed := bytes.Clone(sound)
	headers := headersOf(changed)

	binary.LittleEndian.PutUint16(changed[headers[len(headers)-1]+28:], 4000)

	return changed
}

// nowhere is the archive whose end record gives its directory no offset and
// no length.
func nowhere(sound []byte) []byte {
	changed := bytes.Clone(sound)

	copy(changed[endOf(changed)+lengthField:], make([]byte, 8))

	return changed
}

// lengthened is the archive with a zip64 end record that gives its
// directory more than its length.
func lengthened(by int) func([]byte) []byte {
	return func(sound []byte) []byte {
		changed := wide(0)(sound)
		length := changed[endOf(changed)-20-56+40:]

		binary.LittleEndian.PutUint64(length, binary.LittleEndian.Uint64(length)+uint64(by))

		return changed
	}
}

// overcounted is the archive with a zip64 end record that counts a number
// of headers more than there are.
func overcounted(by uint64) func([]byte) []byte {
	return func(sound []byte) []byte {
		changed := wide(0)(sound)
		record := changed[endOf(changed)-20-56:]

		for _, field := range []int{24, 32} {
			binary.LittleEndian.PutUint64(record[field:], binary.LittleEndian.Uint64(record[field:])+by)
		}

		return changed
	}
}

// swallowed is the archive whose last header says its comment runs to the
// end of the file, over the end record.
func swallowed(sound []byte) []byte {
	changed := bytes.Clone(sound)
	headers := headersOf(changed)
	last := headers[len(headers)-1]
	before := 46 + int(binary.LittleEndian.Uint16(changed[last+28:])) +
		int(binary.LittleEndian.Uint16(changed[last+30:]))

	binary.LittleEndian.PutUint16(changed[last+32:], uint16(len(changed)-last-before))

	return changed
}

// overrun is the archive in which a header, counted from 0, says its
// comment runs some bytes past the end of the file.
func overrun(header, by int) func([]byte) []byte {
	return func(sound []byte) []byte {
		changed := bytes.Clone(sound)
		at := headersOf(changed)[header]
		before := 46 + int(binary.LittleEndian.Uint16(changed[at+28:])) +
			int(binary.LittleEndian.Uint16(changed[at+30:]))

		binary.LittleEndian.PutUint16(changed[at+32:], uint16(len(changed)-at-before+by))

		return changed
	}
}

// then is two changes, one after the other.
func then(first, second func([]byte) []byte) func([]byte) []byte {
	return func(sound []byte) []byte {
		return second(first(sound))
	}
}

// damaged is an archive of three stored members whose central directory
// archive/zip refuses: what was done to it; how many of its members are
// still worked on, in order; what is said of the archive before any of
// them, with NAME for its name; whether the archive is read at all after
// that; and the status of the run. WHERE in what is said is where the end
// record of the sound archive is.
type damaged struct {
	name    string
	change  func(sound []byte) []byte
	members int
	said    string
	read    bool
	status  int
}

// says is what is said of the damaged archive under its name.
func (d damaged) says(t *testing.T, sound, archive string) string {
	t.Helper()

	return of(of(d.said, "NAME", archive), "WHERE", strconv.Itoa(endOf([]byte(readFile(t, sound)))))
}

// damages is each way the directory is damaged.
func damages() []damaged {
	return []damaged{
		{"start", unsigned(0), 0, noStart, false, unzipcmd.ExitFormat},
		{"second", unsigned(1), 1, counted(noHeader, "2"), true, unzipcmd.ExitFormat},
		{"third", unsigned(2), 2, counted(noHeader, "3"), true, unzipcmd.ExitFormat},
		{"more", recounted(1), 3, counted(noHeader, "4"), true, unzipcmd.ExitFormat},
		{"fewer", recounted(-1), 3, counted(noHeader, "4"), true, unzipcmd.ExitFormat},
		{"uncounted", recounted(-3), 3, counted(noHeader, "4"), true, unzipcmd.ExitFormat},
		{"widemore", overcounted(1 << 16), 3, counted(noHeader, "4"), true, unzipcmd.ExitFormat},
		{"cut", endedAt(20), 2, "", true, unzipcmd.ExitEnd},
		{"cutearly", endedAt(10), 2, "", true, unzipcmd.ExitEnd},
		{"cutname", longNamed, 2, "", true, unzipcmd.ExitEnd},
		{"swallowed", swallowed, 3, "", true, unzipcmd.ExitEnd},
		{"overrun", overrun(2, 5), 3, "", true, unzipcmd.ExitEnd},
		{"overrun1", overrun(2, 1), 3, "", true, unzipcmd.ExitEnd},
		{"overrunfar", overrun(2, 60000), 3, "", true, unzipcmd.ExitEnd},
		{"overrunmiddle", overrun(1, 9), 2, "", true, unzipcmd.ExitEnd},
		{
			"prefixed", then(unsigned(2), after("JUNKJUNK")), 2,
			counted(extraBytes, "8 extra bytes") + counted(noHeader, "3"), true, unzipcmd.ExitFormat,
		},
		{"long", field(lengthField, 50), 3, counted(missing, "50") + counted(tooLong, "50"), true, unzipcmd.ExitError},
		{"widelong", lengthened(50), 3, counted(missing, "50") + counted(tooLong, "50"), true, unzipcmd.ExitError},
		{"far", field(lengthField, 200), 0, counted(missing, "200") + beforeAll, false, unzipcmd.ExitFormat},
		{
			"nowhere",
			nowhere,
			0,
			counted(
				extraBytes,
				"WHERE extra bytes",
			) + "warning [NAME]:  zipfile is empty\n",
			true,
			unzipcmd.ExitWarning,
		},
	}
}

// trio writes the sound archive of three stored members, and each damaged
// one in a directory; it gives the sound one's name and theirs.
func trio(t *testing.T, dir string) (sound string, changed map[string]string) {
	t.Helper()

	sound = build(t, filepath.Join(t.TempDir(), "sound.zip"),
		member{name: "m0.txt", data: "zero\n", store: true},
		member{name: "m1.txt", data: "one\n", store: true},
		member{name: "m2.txt", data: "two\n", store: true})

	content := []byte(readFile(t, sound))
	changed = map[string]string{}

	for _, tc := range damages() {
		changed[tc.name] = filepath.Join(dir, tc.name+".zip")

		if err := os.WriteFile(changed[tc.name], tc.change(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return sound, changed
}

// expected is what a run on a damaged archive writes, from what the same
// run writes on the sound one: the line that names the archive, what is
// said of the archive, on standard error but under -t; then, when the
// archive is read, the lines of the members still worked on. A listing has
// its heading and, when the whole directory read, its totals; a test has
// its summary, of an error unless the status is not one.
func (d damaged) expected(t *testing.T, flag, sound, archive string) (stdout, stderr string) {
	t.Helper()

	said := d.says(t, sound, archive)
	lines := strings.SplitAfter(of(mustRun(t, flag, sound), sound, archive), "\n")
	named, lines := lines[0], lines[1:]

	if flag == "-t" {
		named, said = named+said, ""
	}

	if !d.read || strings.HasSuffix(d.said, "zipfile is empty\n") {
		return named, said
	}

	whole := d.status == unzipcmd.ExitError

	switch {
	case flag == "-l" && whole:
		return named + strings.Join(lines, ""), said
	case flag == "-l":
		return named + strings.Join(lines[:2+d.members], "") + d.comment(), said
	case whole:
		return named + strings.Join(lines, ""), said
	}

	return named + strings.Join(lines[:d.members], "") + "At least one error was detected in " + archive + ".\n", said
}

// comment is what a listing displays of the comment of the last header
// read, when that comment runs to the end of the file or past it: what is
// there, the end record or the header after it, up to its first NUL byte,
// and a line feed after a comment that is whole.
func (d damaged) comment() string {
	switch d.name {
	case "swallowed":
		return "PK\x05\x06\n"
	case "overrun", "overrun1", "overrunfar":
		return "PK\x05\x06"
	case "overrunmiddle":
		return "PK\x01\x02\x14\x03\x14"
	}

	return ""
}

// TestContractDamagedDirectory: an archive that has an end record, and a
// central directory that does not read to the end that record counts, is
// worked on as far as its headers read, in Info-ZIP's words and with its
// status. A directory that is not where it is looked for is said not to be
// found, with status 3, and one sought before the start of the file is
// said so; nothing more is said of the archive, and no other name is tried.
// A header whose signature is not there, before the count is reached or
// after it, is said by its number, with status 3, before the members ahead
// of it are worked on, and a listing stops there without its totals; the
// members are read where the bytes before the archive put them. A header
// the file ends in is status 51 and no word, and so is a directory that
// runs to the end of the file. A header the file ends in the comment of
// is read: its member is worked on, a listing displays what the file has
// of the comment with no line feed added, and the status is 51 after it.
// A directory found at its offset as written,
// when its length is wrong, reads whole, by a zip64 end record too. The
// count of a zip64 end record is all of it: 65536 headers more than there
// are is a header that is not there, where sixteen bits would count them
// right.
func TestContractDamagedDirectory(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound, changed := trio(t, dir)
	contents := []string{"zero\n", "one\n", "two\n"}

	for _, tc := range damages() {
		archive := changed[tc.name]

		for _, flag := range []string{"-l", "-t"} {
			wantStdout, wantStderr := tc.expected(t, flag, sound, archive)

			status, stdout, stderr := run(t, flag, archive)
			if status != tc.status || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q\nwant\nstdout %q\nstderr %q",
					tc.name, flag, status, stdout, stderr, wantStdout, wantStderr)
			}
		}

		said := tc.says(t, sound, archive)

		status, stdout, stderr := run(t, "-p", archive)
		if status != tc.status || stdout != strings.Join(contents[:tc.members], "") || stderr != said {
			t.Errorf("%s: unzip -p: exit %d\nstdout %q\nstderr %q", tc.name, status, stdout, stderr)
		}

		out := filepath.Join(dir, "out", tc.name)

		status, _, stderr = run(t, "-q", archive, "-d", out)
		if status != tc.status || stderr != said {
			t.Errorf("%s: unzip -q -d: exit %d\nstderr %q", tc.name, status, stderr)
		}

		for i, content := range contents {
			got, err := os.ReadFile(filepath.Join(out, fmt.Sprintf("m%d.txt", i)))
			if i < tc.members && (err != nil || string(got) != content) || i >= tc.members && err == nil {
				t.Errorf("%s: unzip -q -d: m%d.txt holds %q, %v", tc.name, i, got, err)
			}
		}
	}
}

// astray is the archive whose end record gives its directory three bytes
// more than its length, and an offset: the directory is at neither place it
// is then looked for.
func astray(offset uint32) func([]byte) []byte {
	return func(sound []byte) []byte {
		changed := field(lengthField, 3)(sound)

		binary.LittleEndian.PutUint32(changed[endOf(changed)+offsetField:], offset)

		return changed
	}
}

// TestContractDirectoryNotFoundPastTheEndOfTheFile: a directory that is not
// found ends the run with status 51, and not 3, when Info-ZIP has nothing
// to read at the offset as written: it reads the file by blocks of 8192
// bytes, and the block that holds the offset begins at or after the end of
// the file. The words are the same, and Info-ZIP's status, standard output
// and standard error are those.
func TestContractDirectoryNotFoundPastTheEndOfTheFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound, _ := trio(t, dir)
	content := []byte(readFile(t, sound))
	end := endOf(content)
	padded := after(string(make([]byte, 9000)))
	out := filepath.Join(dir, "out")

	// What the end record gives the directory, and the bytes that are then
	// missing before an end record at some place, for a directory at another.
	length := end - int(binary.LittleEndian.Uint32(content[end+offsetField:])) + 3
	short := func(end, offset int) string { return counted(missing, strconv.Itoa(offset+length-end)) }
	spare := counted(extraBytes, strconv.Itoa(end+9000-9100-length)+" extra bytes")

	for _, tc := range []damaged{
		{"inblock", astray(8191), 0, short(end, 8191) + noStart, false, unzipcmd.ExitFormat},
		{"nextblock", astray(8192), 0, short(end, 8192) + noStart, false, unzipcmd.ExitEnd},
		{"far", astray(100000), 0, short(end, 100000) + noStart, false, unzipcmd.ExitEnd},
		{"paddedin", then(padded, astray(9100)), 0, spare + noStart, false, unzipcmd.ExitFormat},
		{
			"paddednext", then(padded, astray(16384)), 0,
			short(end+9000, 16384) + noStart, false, unzipcmd.ExitEnd,
		},
	} {
		archive := filepath.Join(dir, tc.name+".zip")
		if err := os.WriteFile(archive, tc.change(content), 0o644); err != nil {
			t.Fatal(err)
		}

		for _, flag := range []string{"-l", "-t"} {
			wantStdout, wantStderr := tc.expected(t, flag, sound, archive)

			status, stdout, stderr := run(t, flag, archive)
			if status != tc.status || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q\nwant\nstdout %q\nstderr %q",
					tc.name, flag, status, stdout, stderr, wantStdout, wantStderr)
			}
		}

		for _, args := range [][]string{
			{"-l", archive}, {"-ql", archive}, {"-t", archive}, {"-p", archive}, {"-o", archive, "-d", out},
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

// TestContractDamagedDirectoryAndMembersNamed: the header that does not
// read is numbered as it stands in the directory, whichever members were
// asked for, where Info-ZIP counts only those it works on when it tests or
// extracts. A pattern that matches no member is still said, after it, when
// testing; a listing stops before it would be.
func TestContractDamagedDirectoryAndMembersNamed(t *testing.T) {
	t.Parallel()

	sound, changed := trio(t, t.TempDir())
	archive := changed["third"]
	named, third := "Archive:  "+archive+"\n", counted(noHeader, "3")
	closing := "At least one error was detected in " + archive + ".\n"

	status, stdout, _ := run(t, "-t", archive, "m1*")
	if want := named + third + "    testing: m1.txt                   OK\n" + closing; status != unzipcmd.ExitFormat ||
		stdout != want {
		t.Errorf("unzip -t m1*: exit %d\nstdout %q\nwant %q", status, stdout, want)
	}

	status, stdout, _ = run(t, "-t", archive, "nope")
	if want := named + third + "caution: filename not matched:  nope\n" + closing; status != unzipcmd.ExitFormat ||
		stdout != want {
		t.Errorf("unzip -t nope: exit %d\nstdout %q\nwant %q", status, stdout, want)
	}

	status, stdout, stderr := run(t, "-ql", archive, "nope")
	if want := strings.Join(strings.SplitAfter(mustRun(t, "-ql", sound), "\n")[:2], ""); status !=
		unzipcmd.ExitFormat || stdout != want || stderr != third {
		t.Errorf("unzip -ql nope: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// TestContractDamagedDirectoryUnderAnotherName: an archive whose directory
// is not found is one archive that was found: looked for without its
// suffix it ends the lookup, and a pattern counts it, and one whose
// directory stops early, with the archives that had fatal errors.
func TestContractDamagedDirectoryUnderAnotherName(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, changed := trio(t, dir)

	for name, archive := range changed {
		if name != "start" && name != "third" && name != "long" {
			if err := os.Remove(archive); err != nil {
				t.Fatal(err)
			}
		}
	}

	status, stdout, stderr := run(t, "-l", filepath.Join(dir, "start"))
	if want := of(noStart, "NAME", changed["start"]); status != unzipcmd.ExitFormat ||
		stdout != "Archive:  "+changed["start"]+"\n" || stderr != want {
		t.Errorf("unzip -l start: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	if err := os.Remove(changed["long"]); err != nil {
		t.Fatal(err)
	}

	status, _, stderr = run(t, "-l", filepath.Join(dir, "*.zip"))
	if !strings.HasSuffix(stderr, "\n2 archives had fatal errors.\n") || status != unzipcmd.ExitFormat {
		t.Errorf("unzip -l *.zip: exit %d\nstderr %q", status, stderr)
	}
}

// TestContractEmptyArchiveAwayFromTheStart: an archive without a member
// whose end record puts its directory, of no length, where the record
// itself is, after other bytes, is the empty archive it is: Info-ZIP's
// warning and status 1, where Info-ZIP itself says the directory is not
// found.
func TestContractEmptyArchiveAwayFromTheStart(t *testing.T) {
	t.Parallel()

	archive := filepath.Join(t.TempDir(), "empty.zip")
	content := []byte("JUNKJUNKPK\x05\x06" + strings.Repeat("\x00", 18))

	binary.LittleEndian.PutUint32(content[8+offsetField:], 8)

	if err := os.WriteFile(archive, content, 0o644); err != nil {
		t.Fatal(err)
	}

	status, stdout, stderr := run(t, "-l", archive)
	if status != unzipcmd.ExitWarning || stdout != "Archive:  "+archive+"\n" ||
		stderr != "warning ["+archive+"]:  zipfile is empty\n" {
		t.Errorf("unzip -l: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// TestContractDamagedDirectoryOfOtherMembers: a directory whose only header
// the file ends in gives no member, the heading of a listing, and status
// 51, not the warning of an empty archive; it is found by its signature at
// the offset as written when its length is wrong as well. A header's own
// comment is part of it: the header after it is found where the comment
// ends.
func TestContractDamagedDirectoryOfOtherMembers(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	one := build(t, filepath.Join(dir, "one.zip"), member{name: "m0.txt", data: "zero\n", store: true})

	commented := make([]raw, 3)
	for i, content := range []string{"zero\n", "one\n", "two\n"} {
		commented[i] = raw{stored(fmt.Sprintf("m%d.txt", i), content), content}
		commented[i].header.Comment = "a comment"
	}

	for _, tc := range []struct {
		damaged

		sound string
		flags []string
	}{
		{damaged{"onecut", endedAt(20), 0, "", true, unzipcmd.ExitEnd}, one, []string{"-l", "-t"}},
		{
			damaged{
				"onecutshort", then(endedAt(20), field(lengthField, -10)), 0,
				counted(extraBytes, "10 extra bytes") + counted(tooLong, "-10"), true, unzipcmd.ExitEnd,
			},
			one,
			[]string{"-l", "-t"},
		},
		{
			damaged{"commented", unsigned(2), 2, counted(noHeader, "3"), true, unzipcmd.ExitFormat},
			buildRaw(t, filepath.Join(dir, "three.zip"), commented...),
			[]string{"-t"},
		},
	} {
		archive := filepath.Join(dir, tc.name+".zip")
		if err := os.WriteFile(archive, tc.change([]byte(readFile(t, tc.sound))), 0o644); err != nil {
			t.Fatal(err)
		}

		for _, flag := range tc.flags {
			wantStdout, wantStderr := tc.expected(t, flag, tc.sound, archive)

			status, stdout, stderr := run(t, flag, archive)
			if status != tc.status || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q\nwant\nstdout %q\nstderr %q",
					tc.name, flag, status, stdout, stderr, wantStdout, wantStderr)
			}
		}
	}
}

// shortened is the sound archive of three members with less than its
// directory's length in its end record: none, then less by its first
// header. It gives each archive and how many bytes its length is short of.
func shortened(t *testing.T, dir string) (sound string, short map[string]int) {
	t.Helper()

	sound, _ = trio(t, t.TempDir())
	content := []byte(readFile(t, sound))
	headers := headersOf(content)
	length := int(binary.LittleEndian.Uint32(content[endOf(content)+lengthField:]))
	short = map[string]int{}

	for name, by := range map[string]int{"sizeless": length, "headless": headers[1] - headers[0]} {
		archive := filepath.Join(dir, name+".zip")
		short[archive] = by

		if err := os.WriteFile(archive, field(lengthField, -by)(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return sound, short
}

// TestContractDirectoryAtItsOffsetAsWritten: a directory that is whole at
// the offset its end record gives is read there when the record gives it
// less than its length, none included: the bytes the record does not
// account for are said, then Info-ZIP's words for a length that is wrong,
// and every member is read. Info-ZIP reads from where the length would have
// the directory begin when a header is there as well.
func TestContractDirectoryAtItsOffsetAsWritten(t *testing.T) {
	t.Parallel()

	sound, short := shortened(t, t.TempDir())

	for archive, by := range short {
		want := of(
			counted(extraBytes, fmt.Sprintf("%d extra bytes", by))+counted(tooLong, fmt.Sprint(-by)),
			"NAME",
			archive,
		)

		status, stdout, stderr := run(t, "-l", archive)
		if status != unzipcmd.ExitError || stdout != of(mustRun(t, "-l", sound), sound, archive) || stderr != want {
			t.Errorf("unzip -l %s: exit %d\nstdout %q\nstderr %q\nwant %q", archive, status, stdout, stderr, want)
		}
	}
}

// TestContractDirectoryAfterAHeaderSignature: bytes before an archive put
// its directory after the offset as written; a header's signature at that
// offset, in the data of a member, with no header there, is not the
// directory: the archive is read where the bytes put it, and only they are
// said.
func TestContractDirectoryAfterAHeaderSignature(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	content := strings.Repeat("d", 92) + "PK\x01\x02XXXX"
	sound := buildRaw(t, filepath.Join(dir, "sound.zip"), raw{stored("m0.txt", content), content})
	archive := filepath.Join(dir, "signed.zip")

	if err := os.WriteFile(archive, []byte("JUNKJUNK"+readFile(t, sound)), 0o644); err != nil {
		t.Fatal(err)
	}

	want := of(counted(extraBytes, "8 extra bytes"), "NAME", archive)

	status, stdout, stderr := run(t, "-l", archive)
	if status != unzipcmd.ExitWarning || stdout != of(mustRun(t, "-l", sound), sound, archive) || stderr != want {
		t.Errorf("unzip -l: exit %d\nstdout %q\nstderr %q\nwant %q", status, stdout, stderr, want)
	}

	status, stdout, _ = run(t, "-p", archive)
	if status != unzipcmd.ExitWarning || stdout != content {
		t.Errorf("unzip -p: exit %d\nstdout %q", status, stdout)
	}
}

// uncounting is an archive of 65537 stored members, one more than the
// count of an end record holds, with an end record that is not the zip64
// one and counts 1: as it is, with more than the directory's length in the
// record, and with a zip64 end record and its locator before it that give
// what it gives.
func uncounting(t *testing.T, dir string) (sound, long, beside string) {
	t.Helper()

	entries := make([]member, 1<<16+1)
	for i := range entries {
		entries[i] = member{name: fmt.Sprintf("m%05d", i), data: "x", store: true}
	}

	sound, long = filepath.Join(dir, "uncounting.zip"), filepath.Join(dir, "uncountinglong.zip")
	beside = filepath.Join(dir, "uncountingbeside.zip")
	content := []byte(readFile(t, build(t, sound, entries...)))
	wide := endOf(content) - 20 - 56

	if string(content[wide:wide+4]) != "PK\x06\x06" {
		t.Fatalf("no zip64 end record where one is expected: %q", content[wide:wide+4])
	}

	length := uint32(binary.LittleEndian.Uint64(content[wide+40:]))
	offset := uint32(binary.LittleEndian.Uint64(content[wide+48:]))

	for name, more := range map[string]uint32{sound: 0, long: 50, beside: 0} {
		changed := bytes.Clone(content[:wide])

		if name == beside {
			changed = append(changed, content[wide:wide+24]...)
			changed = binary.LittleEndian.AppendUint64(changed, 1)
			changed = binary.LittleEndian.AppendUint64(changed, 1)
			changed = append(changed, content[wide+40:wide+56+20]...)
		}

		changed = append(changed, "PK\x05\x06\x00\x00\x00\x00\x01\x00\x01\x00"...)
		changed = binary.LittleEndian.AppendUint32(changed, length+more)
		changed = binary.LittleEndian.AppendUint32(changed, offset)

		if err := os.WriteFile(name, append(changed, 0, 0), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return sound, long, beside
}

// TestContractDamagedDirectoryOfMoreThanItsEndRecordCounts: the headers are
// counted against the end record in the sixteen bits its count has, as
// Info-ZIP and archive/zip count them: 65537 headers are the 1 it says, in
// a directory that archive/zip refuses for its length as in one it reads.
// With a zip64 end record beside it that says 1 as well, the count is that
// record's, whole: the 65537 headers are then one header too many of 1, and
// the listing has no totals.
func TestContractDamagedDirectoryOfMoreThanItsEndRecordCounts(t *testing.T) {
	t.Parallel()

	sound, long, beside := uncounting(t, t.TempDir())
	want := of(counted(missing, "50")+counted(tooLong, "50"), "NAME", long)

	status, stdout, stderr := run(t, "-ql", long)
	if status != unzipcmd.ExitError || stdout != mustRun(t, "-ql", sound) || stderr != want {
		t.Errorf("unzip -ql: exit %d\nstdout ends %q\nstderr %q\nwant %q",
			status, stdout[max(0, len(stdout)-200):], stderr, want)
	}

	lines := strings.SplitAfter(mustRun(t, "-ql", sound), "\n")
	listed, want := strings.Join(lines[:len(lines)-3], ""), counted(noHeader, "65538")

	status, stdout, stderr = run(t, "-ql", beside)
	if status != unzipcmd.ExitFormat || stdout != listed || stderr != want {
		t.Errorf("unzip -ql: exit %d\nstdout ends %q\nstderr %q\nwant %q",
			status, stdout[max(0, len(stdout)-200):], stderr, want)
	}
}

// TestContractFileWithoutAnEndRecord: a file that has no end record is no
// archive, however long it is and whatever the end of it would read as.
func TestContractFileWithoutAnEndRecord(t *testing.T) {
	t.Parallel()

	archive := filepath.Join(t.TempDir(), "zeros.zip")
	if err := os.WriteFile(archive, make([]byte, 64), 0o644); err != nil {
		t.Fatal(err)
	}

	status, stdout, stderr := run(t, "-l", archive)
	if status != unzipcmd.ExitArchive || stdout != "Archive:  "+archive+"\n" ||
		stderr != noArchiveIn+noneUnder(archive) {
		t.Errorf("unzip -l: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// many is an archive of a number of stored members, the signature of one
// of its headers, counted from 0, written over.
func many(t *testing.T, dir string, members, header int) string {
	t.Helper()

	entries := make([]member, members)
	for i := range entries {
		entries[i] = member{name: fmt.Sprintf("m%05d", i), data: "x", store: true}
	}

	archive := build(t, filepath.Join(dir, fmt.Sprintf("many-%d.zip", header)), entries...)

	if err := os.WriteFile(archive, unsigned(header)([]byte(readFile(t, archive))), 0o644); err != nil {
		t.Fatal(err)
	}

	return archive
}

// TestContractDamagedDirectoryBeyondABlock: Info-ZIP reads the headers of
// 16384 members, works on them, and reads on; what is wrong with a header
// is said when it is read. So a header that does not read after 16385
// members is said after 16384 of them were tested and before the last, and
// one after 16384 members once they all were.
func TestContractDamagedDirectoryBeyondABlock(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for header, after := range map[int]int{16385: 1, 16384: 0} {
		archive := many(t, dir, 16390, header)

		status, stdout, _ := run(t, "-t", archive)
		lines := strings.SplitAfter(stdout, "\n")

		if status != unzipcmd.ExitFormat || len(lines) < 16390 {
			t.Fatalf("header %d: unzip -t: exit %d, %d lines", header, status, len(lines))
		}

		said := strings.Join(lines[16385:16388], "")
		if want := counted(noHeader, fmt.Sprint(header+1)); said != want {
			t.Errorf("header %d: after 16384 members unzip -t says %q, want %q", header, said, want)
		}

		rest := strings.Join(lines[16388:], "")
		if want := strings.Repeat("    testing: m16384                   OK\n", after) +
			"At least one error was detected in " + archive + ".\n"; rest != want {
			t.Errorf("header %d: unzip -t ends %q, want %q", header, rest, want)
		}
	}
}

// TestContractDamagedDirectoryAsInfoZIP: the damaged archives are listed,
// tested, piped and extracted with Info-ZIP's status, standard output and
// standard error. Not compared: a header the file ends in when it is not
// listed, where Info-ZIP names the member before it as the one with a bad
// name; one whose name is said to be longer than a name may be, which
// Info-ZIP reads on from; and the directory read at its offset as written
// where Info-ZIP reads it elsewhere.
func TestContractDamagedDirectoryAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, changed := trio(t, dir)
	out := filepath.Join(dir, "out")

	_, uncounted, beside := uncounting(t, dir)
	_, short := shortened(t, dir)

	runs := map[string][][]string{
		"named":      {{"-ql", changed["third"], "nope"}},
		"blocks":     {{"-t", many(t, dir, 16390, 16385)}, {"-t", many(t, dir, 16390, 16384)}},
		"uncounting": {{"-ql", uncounted}, {"-ql", beside}},
	}

	for archive := range short {
		if strings.HasSuffix(archive, "sizeless.zip") {
			runs["sizeless"] = [][]string{{"-l", archive}, {"-t", archive}}
		}
	}

	for _, tc := range damages() {
		archive := changed[tc.name]

		switch tc.status {
		case unzipcmd.ExitEnd:
			switch tc.name {
			case "cut":
				runs[tc.name] = [][]string{{"-l", archive}, {"-ql", archive}}
			case "swallowed":
				runs[tc.name] = [][]string{
					{"-l", archive}, {"-ql", archive}, {"-t", archive}, {"-qt", archive}, {"-p", archive},
				}
			case "overrun", "overrun1", "overrunfar", "overrunmiddle":
				runs[tc.name] = [][]string{
					{"-l", archive},
					{"-ql", archive},
					{"-l", archive, "m0.txt"},
					{"-t", archive},
					{"-qt", archive},
					{"-p", archive},
					{"-o", archive, "-d", out},
				}
			}
		default:
			runs[tc.name] = [][]string{
				{"-l", archive},
				{"-ql", archive},
				{"-t", archive},
				{"-qt", archive},
				{"-p", archive},
				{"-o", archive, "-d", out},
			}
		}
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
