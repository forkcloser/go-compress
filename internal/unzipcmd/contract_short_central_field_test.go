package unzipcmd_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// Where a number is in the fixed part of a header of the central
// directory, after its signature.
const (
	neededAt = 6
	methodAt = 10
	packedAt = 20
	plainAt  = 24
	extraAt  = 30
	diskAt   = 34
	placeAt  = 42
)

// redirected is what a header of the central directory says in place of
// the truth: thirty-two ones for the numbers at those places, sixteen for
// the disk, that method and that version needed when they are not 0, and
// that extra field, put after any it has.
type redirected struct {
	ones   []int
	method uint16
	needed uint16
	extra  []byte
}

// ones is a header that has thirty-two ones at those places, or sixteen
// for the disk, and that extra field.
func ones(extra []byte, at ...int) redirected {
	return redirected{ones: at, extra: extra}
}

// in is the archive with the header of that number in its central
// directory, the first being 0, saying that, and the end record counting
// the bytes of the field.
func (r redirected) in(t *testing.T, archive []byte, number int) []byte {
	t.Helper()

	end := endOf(archive)
	place := int(binary.LittleEndian.Uint32(archive[end+16:]))

	for range number {
		place += 46 + int(binary.LittleEndian.Uint16(archive[place+28:])) +
			int(binary.LittleEndian.Uint16(archive[place+30:])) + int(binary.LittleEndian.Uint16(archive[place+32:]))
	}

	if string(archive[place:place+4]) != "PK\x01\x02" {
		t.Fatalf("no header %d", number)
	}

	changed := bytes.Clone(archive)
	fixed := changed[place:]

	for _, at := range r.ones {
		if at == diskAt {
			binary.LittleEndian.PutUint16(fixed[at:], math.MaxUint16)
		} else {
			binary.LittleEndian.PutUint32(fixed[at:], math.MaxUint32)
		}
	}

	if r.method != 0 {
		binary.LittleEndian.PutUint16(fixed[methodAt:], r.method)
	}

	if r.needed != 0 {
		binary.LittleEndian.PutUint16(fixed[neededAt:], r.needed)
	}

	had := int(binary.LittleEndian.Uint16(fixed[extraAt:]))

	binary.LittleEndian.PutUint16(fixed[extraAt:], uint16(had+len(r.extra)))
	binary.LittleEndian.PutUint32(changed[end+12:], binary.LittleEndian.Uint32(changed[end+12:])+uint32(len(r.extra)))

	return slices.Insert(changed, place+46+int(binary.LittleEndian.Uint16(fixed[28:]))+had, r.extra...)
}

// directed is an archive of members "m0", "m1" and so on, each of nine
// bytes, the header of each in the central directory saying that in place
// of the truth. Their local headers say what is true, or leave it to what
// follows the data when the archive is described.
func directed(t *testing.T, described bool, headers ...redirected) string {
	t.Helper()

	archive := filepath.Join(t.TempDir(), "directed.zip")

	if described {
		members := make([]member, len(headers))
		for at := range members {
			members[at] = member{name: fmt.Sprintf("m%d", at), data: fmt.Sprintf("member %d\n", at), store: true}
		}

		build(t, archive, members...)
	} else {
		members := make([]raw, len(headers))
		for at := range members {
			data := fmt.Sprintf("member %d\n", at)
			members[at] = raw{stored(fmt.Sprintf("m%d", at), data), data}
		}

		buildRaw(t, archive, members...)
	}

	content := []byte(readFile(t, archive))
	for at, header := range headers {
		content = header.in(t, content, at)
	}

	if err := os.WriteFile(archive, content, 0o644); err != nil {
		t.Fatal(err)
	}

	return archive
}

// shortCentral is what Info-ZIP says under -t of an archive of three
// members by what the headers of its central directory leave to their
// zip64 fields: how many headers it warns of, what it then says of the
// members, with NAME for the archive, and its status. Where the field is
// too short and another follows, it reads the number out of that one and
// says nothing: that is not followed.
type shortCentral struct {
	headers  []redirected
	warned   int
	lines    string
	status   int
	unwarned bool
}

func shortCentrals() map[string]shortCentral {
	const (
		fine    = unzipcmd.ExitOK
		warning = unzipcmd.ExitWarning
		format  = unzipcmd.ExitFormat
	)

	var (
		none  = extraField(1)
		half  = extraField(1, 9, 0, 0, 0)
		seven = extraField(1, 9, 0, 0, 0, 0, 0, 0)
		one   = wideSizes(9)
		two   = wideSizes(9, 9)
		three = wideSizes(9, 9, 41)
		disk  = extraField(1, 0, 0, 0, 0)
		long  = []byte{1, 0, 40, 0, 9, 0, 0, 0}
		other = extraField(0x6666, 1, 2)
		all   = testedOK("m0") + testedOK("m1") + testedOK("m2")
		lost  = testedOK("m0") + notAt(2, "lseek", 4294959104) + testedOK("m2")
		sound = redirected{}
		short = ones(none, plainAt)
	)

	second := func(header redirected) []redirected { return []redirected{sound, header, sound} }

	return map[string]shortCentral{
		"a length, half of it there":       {second(ones(half, plainAt)), 1, all, warning, false},
		"a length, none of it there":       {second(short), 1, all, warning, false},
		"a length, seven bytes of it":      {second(ones(seven, plainAt)), 1, all, warning, false},
		"a length and the disk, half":      {second(ones(half, plainAt, diskAt)), 1, all, warning, false},
		"two lengths, one there":           {second(ones(one, plainAt, packedAt)), 1, all, warning, false},
		"the data's length, half":          {second(ones(half, packedAt)), 1, all, warning, false},
		"the data's length, no field":      {second(ones(nil, packedAt)), 0, all, fine, false},
		"the offset, half of it there":     {second(ones(half, placeAt)), 1, lost, format, false},
		"the offset, none of it there":     {second(ones(none, placeAt)), 1, lost, format, false},
		"the offset, no field":             {second(ones(nil, placeAt)), 0, lost, format, false},
		"a length, no field":               {second(ones(nil, plainAt)), 0, all, fine, false},
		"three numbers, two there":         {second(ones(two, plainAt, packedAt, placeAt)), 1, lost, format, false},
		"three numbers, all there":         {second(ones(three, plainAt, packedAt, placeAt)), 0, all, fine, false},
		"the disk, none of it there":       {second(ones(none, diskAt)), 1, all, warning, false},
		"the disk, after a length":         {second(ones(one, plainAt, diskAt)), 1, all, warning, false},
		"the disk, all of it there":        {second(ones(disk, diskAt)), 0, all, fine, false},
		"the disk, three bytes of it":      {second(ones(extraField(1, 0, 0, 0), diskAt)), 1, all, warning, false},
		"the disk, no field":               {second(ones(nil, diskAt)), 0, all, fine, false},
		"the first header":                 {[]redirected{short, sound, sound}, 1, all, warning, false},
		"the last header":                  {[]redirected{sound, sound, short}, 1, all, warning, false},
		"two headers":                      {[]redirected{short, sound, ones(none, packedAt)}, 2, all, warning, false},
		"a field longer than what is left": {second(ones(long, plainAt)), 0, all, fine, false},
		"after another field":              {second(ones(slices.Concat(other, none), plainAt)), 1, all, warning, false},
		"before another field":             {second(ones(slices.Concat(none, other), plainAt)), 1, all, warning, false},
		"a short field, then a whole one":  {second(ones(slices.Concat(none, one), plainAt)), 1, all, warning, true},
		"a whole field, then a short one":  {second(ones(slices.Concat(one, none), plainAt)), 0, all, fine, false},
		"nothing left to the field":        {second(ones(none)), 0, all, fine, false},
		"a number in each header": {
			[]redirected{short, ones(none, packedAt), ones(none, placeAt)},
			3, testedOK("m0") + testedOK("m1") + notAt(3, "lseek", 4294959104), format, false,
		},
	}
}

// saidTesting is what -t says of an archive after those lines for a run of that
// status.
func saidTesting(archive, lines string, status int) string {
	closing := "At least one error was detected in " + archive + ".\n"

	switch status {
	case unzipcmd.ExitOK:
		closing = "No errors detected in compressed data of " + archive + ".\n"
	case unzipcmd.ExitWarning:
		closing = "At least one warning-error was detected in " + archive + ".\n"
	}

	return "Archive:  " + archive + "\n" + strings.ReplaceAll(lines, "NAME", archive) + closing
}

// TestContractACentralZip64FieldThatIsTooShort: a header of the central
// directory that leaves a number to a zip64 field which ends before it is
// Info-ZIP's warning for the field, once for each such header and before
// anything is said of a member, and status 1 when nothing worse follows.
// The archive is read all the same: the number stays the ones the header
// has, as it does where there is no field, and a member whose offset that
// is is not found. A disk of sixteen ones is in the field too, after the
// rest. The warning is on standard output under -t, and on standard error
// under -l, where the status is 1 as well.
func TestContractACentralZip64FieldThatIsTooShort(t *testing.T) {
	t.Parallel()

	for name, tc := range shortCentrals() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			archive := directed(t, false, tc.headers...)
			warnings := strings.Repeat(corruptField, tc.warned)

			want := saidTesting(archive, warnings+tc.lines, tc.status)

			status, stdout, stderr := run(t, "-t", archive)
			if status != tc.status || stdout != want || stderr != "" {
				t.Errorf("-t: exit %d\nstdout %q\nstderr %q\nwant stdout %q", status, stdout, stderr, want)
			}

			status, stdout, stderr = run(t, "-l", archive)
			if status != min(tc.warned, 1) || stderr != warnings || !strings.HasSuffix(stdout, "3 files\n") {
				t.Errorf("-l: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
			}
		})
	}
}

// TestContractACentralZip64FieldThatIsTooShortAsInfoZIP: Info-ZIP has the
// same status and writes the same on both streams, testing, listing,
// extracting and piping, quiet or not.
func TestContractACentralZip64FieldThatIsTooShortAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, tc := range shortCentrals() {
		if tc.unwarned {
			continue
		}

		for _, option := range []string{"-t", "-tq", "-tqq", "-l", "-lq", "-o", "-oq", "-p"} {
			t.Run(name+", "+option, func(t *testing.T) {
				t.Parallel()

				asTheirs(t, directed(t, false, tc.headers...), option)
			})
		}
	}
}

// asked is the arguments of a run on an archive: an option, then what
// names its members, and the directory to extract into when the option is
// to extract.
func asked(archive, out, option string, members ...string) []string {
	args := append([]string{option, archive}, members...)
	if !strings.HasPrefix(option, "-o") {
		return args
	}

	return append(args, "-d", out)
}

// asTheirs runs both on an archive with that option and what names its
// members, each into a directory of its own, and wants of this one what
// Info-ZIP has.
func asTheirs(t *testing.T, archive, option string, members ...string) {
	t.Helper()

	// Whole, since the system's unzip may write the path it resolved.
	out, theirOut := resolved(t, t.TempDir()), resolved(t, t.TempDir())

	wantStatus, wantStdout, wantStderr := theirs(t, asked(archive, theirOut, option, members...)...)
	status, stdout, stderr := run(t, asked(archive, out, option, members...)...)

	wantStdout = strings.ReplaceAll(wantStdout, theirOut, out)
	wantStderr = strings.ReplaceAll(wantStderr, theirOut, out)

	if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
			status, stdout, stderr, wantStatus, wantStdout, wantStderr)
	}

	if found, left := under(t, out), under(t, theirOut); !slices.Equal(found, left) {
		t.Errorf("extracted %q, Info-ZIP %q", found, left)
	}
}

// TestContractAShortCentralFieldIsReadPastByInfoZIP: where another field
// follows the one that is too short, Info-ZIP takes the number out of that
// one's bytes and has no warning. Here the field is its own bytes, as a
// local header's is: the warning, and the ones the header has.
func TestContractAShortCentralFieldIsReadPastByInfoZIP(t *testing.T) {
	t.Parallel()

	archive := directed(t, false, shortCentrals()["a short field, then a whole one"].headers...)

	status, stdout, stderr := run(t, "-l", archive)
	if status != unzipcmd.ExitWarning || stderr != corruptField || !strings.Contains(stdout, "\n4294967295  ") {
		t.Errorf("exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	// The tag and the length of the whole field, then half its number.
	const past = 0x9_0008_0001

	wantStatus, wantStdout, wantStderr := theirs(t, "-l", archive)
	if wantStatus != unzipcmd.ExitOK || wantStderr != "" || !strings.Contains(wantStdout, fmt.Sprintf("\n%d  ", past)) {
		t.Errorf("Info-ZIP: exit %d\nstdout %q\nstderr %q", wantStatus, wantStdout, wantStderr)
	}
}

// TestContractAShortCentralFieldLeavesTheNumbersBeforeIt: the numbers the
// field has room for are read, and the others stay ones: a listing has the
// member's length when it is the data's that is not there, and the ones
// when it is its own.
func TestContractAShortCentralFieldLeavesTheNumbersBeforeIt(t *testing.T) {
	t.Parallel()

	for name, length := range map[string]string{
		"a length, none of it there": "4294967295",
		"two lengths, one there":     "        9",
		"the data's length, half":    "        9",
	} {
		archive := directed(t, false, shortCentrals()[name].headers...)

		status, stdout, stderr := run(t, "-l", archive)
		lines := strings.Split(stdout, "\n")

		if status != unzipcmd.ExitWarning || stderr != corruptField || len(lines) < 5 ||
			!strings.HasPrefix(lines[4], length+"  ") || !strings.HasSuffix(lines[4], "   m1") {
			t.Errorf("%s: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}
	}
}

// TestContractAShortCentralFieldIsSaidOfEveryHeader: Info-ZIP reads every
// header of the directory, and warns of one whose member nobody asked for,
// with status 1; where no member matches, the status is 11, as it is
// without the warning. Listing, the warning comes when its header is read,
// before its member's line or where that would be. Info-ZIP writes the
// same.
func TestContractAShortCentralFieldIsSaidOfEveryHeader(t *testing.T) {
	t.Parallel()

	headers := shortCentrals()["a length, none of it there"].headers

	const (
		warning = unzipcmd.ExitWarning
		unmatch = "caution: filename not matched:  none\n"
	)

	for name, tc := range map[string]struct {
		option  string
		members []string
		status  int
		lines   string
	}{
		"another member":   {"-t", []string{"m0"}, warning, corruptField + testedOK("m0")},
		"its member":       {"-t", []string{"m1"}, warning, corruptField + testedOK("m1")},
		"but its member":   {"-t", []string{"-x", "m1"}, warning, corruptField + testedOK("m0") + testedOK("m2")},
		"no member":        {"-t", []string{"none"}, unzipcmd.ExitNoMatch, corruptField + unmatch},
		"listed, another":  {"-l", []string{"m2"}, warning, ""},
		"listed, none":     {"-l", []string{"none"}, unzipcmd.ExitNoMatch, ""},
		"extracted, other": {"-o", []string{"m2"}, warning, ""},
		"piped, another":   {"-p", []string{"m0"}, warning, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			archive := directed(t, false, headers...)

			status, stdout, stderr := run(t, asked(archive, t.TempDir(), tc.option, tc.members...)...)
			if status != tc.status {
				t.Errorf("exit %d, want %d\nstdout %q\nstderr %q", status, tc.status, stdout, stderr)
			}

			if tc.option == "-t" {
				if want := saidTesting(archive, tc.lines, tc.status); stdout != want || stderr != "" {
					t.Errorf("stdout %q\nstderr %q\nwant stdout %q", stdout, stderr, want)
				}
			} else if stderr != corruptField {
				t.Errorf("stderr %q", stderr)
			}

			asTheirs(t, archive, tc.option, tc.members...)
		})
	}
}

// TestContractAShortCentralFieldAmongMembersSetAside: the warning is said
// when its header is read, as a member set aside for its method or its
// version is: before that header's own line when its member is set aside,
// after those of the headers before it, and before any member is worked
// on. Info-ZIP writes the same.
func TestContractAShortCentralFieldAmongMembersSetAside(t *testing.T) {
	t.Parallel()

	short := ones(extraField(1), plainAt)
	unknown, late := short, redirected{needed: 99}
	unknown.method = 99

	archive := directed(t, false, short, redirected{method: 99}, unknown, late, redirected{})
	want := saidTesting(archive, corruptField+
		"   skipping: m1                      unsupported compression method 99\n"+
		corruptField+
		"   skipping: m2                      unsupported compression method 99\n"+
		"   skipping: m3                      need PK compat. v9.9 (can do v4.5)\n"+
		testedOK("m0")+testedOK("m4"), unzipcmd.ExitWarning) +
		"3 files skipped because of unsupported compression or encoding.\n"

	status, stdout, stderr := run(t, "-t", archive)
	if status != unzipcmd.ExitUnsupported || stdout != want || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nwant stdout %q", status, stdout, stderr, want)
	}

	for _, option := range []string{"-t", "-tq", "-l", "-o", "-p"} {
		asTheirs(t, archive, option)
	}

	// Asked for alone, a member set aside is still said when its header is
	// read, after the warnings of the headers before it.
	want = saidTesting(archive, corruptField+corruptField+
		"   skipping: m3                      need PK compat. v9.9 (can do v4.5)\n", unzipcmd.ExitWarning) +
		"1 file skipped because of unsupported compression or encoding.\n"

	status, stdout, stderr = run(t, "-t", archive, "m3")
	if status != unzipcmd.ExitUnsupported || stdout != want || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nwant stdout %q", status, stdout, stderr, want)
	}

	asTheirs(t, archive, "-t", "m3")
}

// TestContractAShortCentralFieldInEveryHeader: a directory long enough to
// be read in many parts, every header of it with such a field, is read
// whole, with as many warnings as it has headers. Info-ZIP writes the
// same.
func TestContractAShortCentralFieldInEveryHeader(t *testing.T) {
	t.Parallel()

	const members = 5000

	headers := make([]redirected, members)
	lines := strings.Repeat(corruptField, members)

	for at := range headers {
		headers[at] = ones(extraField(1), plainAt, packedAt)
		lines += testedOK(fmt.Sprintf("m%d", at))
	}

	archive := directed(t, false, headers...)

	status, stdout, stderr := run(t, "-t", archive)
	if want := saidTesting(archive, lines, unzipcmd.ExitWarning); status != unzipcmd.ExitWarning ||
		stdout != want || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	asTheirs(t, archive, "-t")
	asTheirs(t, archive, "-l")
}

// TestContractAShortCentralFieldInADirectoryThatStops: a header that does
// not read ends the directory, and what is said of that comes after the
// warning for a header before it; the headers after it are not read, and
// nothing is said of one of them. Info-ZIP writes the same.
func TestContractAShortCentralFieldInADirectoryThatStops(t *testing.T) {
	t.Parallel()

	short := ones(extraField(1), plainAt)
	stopped := counted(noHeader, "3") + testedOK("m0") + testedOK("m1")

	for name, tc := range map[string]struct {
		headers []redirected
		lines   string
	}{
		"before": {[]redirected{short, {}, {}, {}}, corruptField + stopped},
		"after":  {[]redirected{{}, {}, {}, short}, stopped},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			archive := directed(t, false, tc.headers...)
			if err := os.WriteFile(archive, unsigned(2)([]byte(readFile(t, archive))), 0o644); err != nil {
				t.Fatal(err)
			}

			status, stdout, stderr := run(t, "-t", archive)
			if want := saidTesting(archive, tc.lines, unzipcmd.ExitFormat); status != unzipcmd.ExitFormat ||
				stdout != want || stderr != "" {
				t.Errorf("exit %d\nstdout %q\nstderr %q\nwant stdout %q", status, stdout, stderr, want)
			}

			for _, option := range []string{"-t", "-l", "-o", "-p"} {
				asTheirs(t, archive, option)
			}
		})
	}
}

// TestContractAShortCentralFieldOfADescribedMember: a member whose local
// header leaves its lengths to what follows the data is read by those of
// the central directory, the ones a short field left there too. Its own
// length is then not the data's, which is Info-ZIP's two lines for a
// stored member and a warning; the data's is the rest of the file, and the
// CRC of that is not the member's. Info-ZIP writes the same.
func TestContractAShortCentralFieldOfADescribedMember(t *testing.T) {
	t.Parallel()

	archive := directed(t, true, redirected{}, ones(extraField(1), plainAt), redirected{})
	want := saidTesting(archive, corruptField+testedOK("m0")+
		"m1:  ucsize 4294967295 <> csize 9 for STORED entry\n"+
		"         continuing with \"compressed\" size value\n"+
		testedOK("m1")+testedOK("m2"), unzipcmd.ExitWarning)

	status, stdout, stderr := run(t, "-t", archive)
	if status != unzipcmd.ExitWarning || stdout != want || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nwant stdout %q", status, stdout, stderr, want)
	}

	for _, option := range []string{"-t", "-o", "-p"} {
		asTheirs(t, archive, option)
	}

	archive = directed(t, true, redirected{}, ones(extraField(1), packedAt), redirected{})

	status, stdout, _ = run(t, "-t", archive)
	if status != unzipcmd.ExitError ||
		!strings.Contains(stdout, "m1:  ucsize 9 <> csize 4294967295 for STORED entry\n") ||
		!strings.Contains(stdout, "bad CRC ") {
		t.Errorf("exit %d\nstdout %q", status, stdout)
	}

	for _, option := range []string{"-t", "-o", "-p"} {
		asTheirs(t, archive, option)
	}
}

// TestContractAShortCentralFieldBeyondABlock: Info-ZIP reads the headers
// of 16384 members, works on them, and reads on, and the warning is said
// when its header is read: for a header after those, once they were
// tested. Info-ZIP writes the same.
func TestContractAShortCentralFieldBeyondABlock(t *testing.T) {
	t.Parallel()

	const (
		members = 16390
		first   = 5
		later   = 16386
	)

	entries := make([]raw, members)
	for at := range entries {
		entries[at] = raw{stored(fmt.Sprintf("m%05d", at), "x"), "x"}
	}

	archive := buildRaw(t, filepath.Join(t.TempDir(), "many.zip"), entries...)
	short := ones(extraField(1), plainAt)

	content := short.in(t, short.in(t, []byte(readFile(t, archive)), first), later)
	if err := os.WriteFile(archive, content, 0o644); err != nil {
		t.Fatal(err)
	}

	status, stdout, stderr := run(t, "-t", archive)
	lines := strings.SplitAfter(stdout, "\n")

	if status != unzipcmd.ExitWarning || stderr != "" || len(lines) != members+5 {
		t.Fatalf("exit %d, %d lines\nstderr %q", status, len(lines), stderr)
	}

	for at, want := range map[int]string{
		1:     corruptField,
		2:     testedOK("m00000"),
		16385: testedOK("m16383"),
		16386: corruptField,
		16387: testedOK("m16384"),
	} {
		if lines[at] != want {
			t.Errorf("line %d is %q, want %q", at, lines[at], want)
		}
	}

	wantStatus, wantStdout, wantStderr := theirs(t, "-t", archive)
	if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
		t.Errorf("Info-ZIP: exit %d, %d bytes\nstderr %q", wantStatus, len(wantStdout), wantStderr)
	}
}
