package unzipcmd_test

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// placed is a stored member of an archive written by hand: its local
// header's signature when it is not a local header's, the offset its
// central header gives when it is not its local header's, from that one and
// from where the archive's comment begins, and the method, the flags and
// the mode of a member that is no plain file.
type placed struct {
	name, data    string
	signature     string
	at            func(own, comment uint32) uint32
	method, flags uint16
	mode          uint32
}

// localBytes is a local header of that signature for those bytes, which
// says its name and its extra field have those lengths.
func localBytes(signature, data string, name, extra int, method, flags uint16) []byte {
	to := binary.LittleEndian.AppendUint16([]byte(signature), 20)
	to = binary.LittleEndian.AppendUint16(to, flags)
	to = binary.LittleEndian.AppendUint16(to, method)
	to = binary.LittleEndian.AppendUint16(to, 0x1863)
	to = binary.LittleEndian.AppendUint16(to, 0x5822)
	to = binary.LittleEndian.AppendUint32(to, crc32.ChecksumIEEE([]byte(data)))
	to = binary.LittleEndian.AppendUint32(to, uint32(len(data)))
	to = binary.LittleEndian.AppendUint32(to, uint32(len(data)))
	to = binary.LittleEndian.AppendUint16(to, uint16(name))

	return binary.LittleEndian.AppendUint16(to, uint16(extra))
}

// misplaced writes an archive of those members with that comment, and is
// its name and the directory it is in.
func misplaced(t *testing.T, comment string, members ...placed) (archive, dir string) {
	t.Helper()

	var body, directory []byte

	length := 22
	for _, member := range members {
		length += 30 + 46 + 2*len(member.name) + len(member.data)
	}

	for _, member := range members {
		offset := uint32(len(body))
		if member.at != nil {
			offset = member.at(offset, uint32(length))
		}

		signature := cmp.Or(member.signature, "PK\x03\x04")
		local := localBytes(signature, member.data, len(member.name), 0, member.method, member.flags)
		body = slices.Concat(body, local, []byte(member.name), []byte(member.data))

		directory = append(directory, "PK\x01\x02\x1e\x03"...)
		directory = append(directory, local[4:]...)
		directory = append(directory, 0, 0, 0, 0, 0, 0)
		directory = binary.LittleEndian.AppendUint32(directory, cmp.Or(member.mode, 0o100644)<<16)
		directory = binary.LittleEndian.AppendUint32(directory, offset)
		directory = append(directory, member.name...)
	}

	end := []byte("PK\x05\x06\x00\x00\x00\x00")
	end = binary.LittleEndian.AppendUint16(end, uint16(len(members)))
	end = binary.LittleEndian.AppendUint16(end, uint16(len(members)))
	end = binary.LittleEndian.AppendUint32(end, uint32(len(directory)))
	end = binary.LittleEndian.AppendUint32(end, uint32(len(body)))
	end = binary.LittleEndian.AppendUint16(end, uint16(len(comment)))

	dir = t.TempDir()
	archive = filepath.Join(dir, "a.zip")

	whole := slices.Concat(body, directory, end, []byte(comment))
	if len(whole) != length+len(comment) {
		t.Fatalf("the archive is %d bytes before its comment, not %d", len(whole)-len(comment), length)
	}

	if err := os.WriteFile(archive, whole, 0o644); err != nil {
		t.Fatal(err)
	}

	return archive, dir
}

// misread is an archive with a member whose local header does not read,
// the lines Info-ZIP has for it, and the status that earns.
type misread struct {
	comment string
	members []placed
	said    string
	status  int
}

// notAt is Info-ZIP's line for the member of that number whose local
// header is not at that place, for that reason.
func notAt(number int, reason string, place int64) string {
	return fmt.Sprintf("file #%d:  bad zipfile offset (%s):  %d\n", number, reason, place)
}

const (
	otherSignature = "PK\x03\x05"
	noSignature    = "local header sig"
	cutHeader      = "file #2:  bad local header\n"
	cutField       = "b:  bad extra field length (local)\n"
)

// Three members of five bytes under one letter: thirty-six bytes each, and
// a comment that begins at 271.
func three(change func(members []placed)) []placed {
	members := []placed{{name: "a", data: "aaaa\n"}, {name: "b", data: "bbbb\n"}, {name: "c", data: "cccc\n"}}
	change(members)

	return members
}

func offsetAt(offset uint32) func(uint32, uint32) uint32 {
	return func(uint32, uint32) uint32 { return offset }
}

func atComment(_, comment uint32) uint32 {
	return comment
}

// misreads is those archives where Info-ZIP says the same, by what is
// wrong with each.
func misreads() map[string]misread {
	other := func(numbers ...int) func([]placed) {
		return func(members []placed) {
			for _, number := range numbers {
				members[number].signature = otherSignature
			}
		}
	}
	second := func(at func(uint32, uint32) uint32) []placed {
		return three(func(members []placed) { members[1].at = at })
	}
	inComment := localBytes("PK\x03\x04", "bbbb\n", 1, 8, 0, 0)

	return map[string]misread{
		"another signature first":  {members: three(other(0)), said: notAt(1, noSignature, 0), status: 2},
		"another signature second": {members: three(other(1)), said: notAt(2, noSignature, 36), status: 2},
		"another signature last":   {members: three(other(2)), said: notAt(3, noSignature, 72), status: 2},
		"another signature twice": {
			members: three(other(0, 2)),
			said:    notAt(1, noSignature, 0) + notAt(3, noSignature, 72), status: 2,
		},
		"another signature every time": {
			members: three(other(0, 1, 2)),
			said:    notAt(1, noSignature, 0) + notAt(2, noSignature, 36) + notAt(3, noSignature, 72),
			status:  2,
		},
		"another signature alone": {
			members: three(other(0))[:1], said: notAt(1, noSignature, 0), status: 2,
		},
		"one byte on": {
			members: second(func(own, _ uint32) uint32 { return own + 1 }),
			said:    notAt(2, noSignature, 37), status: 2,
		},
		"in the directory":          {members: second(offsetAt(108)), said: notAt(2, noSignature, 108), status: 2},
		"four bytes before the end": {members: second(offsetAt(267)), said: notAt(2, noSignature, 267), status: 2},
		"two bytes before the end":  {members: second(offsetAt(269)), said: notAt(2, noSignature, 269), status: 2},
		"one byte before the end":   {members: second(offsetAt(270)), said: notAt(2, noSignature, 270), status: 2},
		"at the end":                {members: second(atComment), said: notAt(2, "EOF", 271), status: 3},
		"past the end":              {members: second(offsetAt(400)), said: notAt(2, "EOF", 400), status: 3},
		"in a block past the end":   {members: second(offsetAt(100000)), said: notAt(2, "lseek", 98304), status: 3},
		"where thirty-two ones put it": {
			members: second(offsetAt(math.MaxUint32)),
			said:    notAt(2, "lseek", 4294959104),
			status:  3,
		},
		"at the end of a file of one block": {
			comment: strings.Repeat(" ", 8192-271), members: second(offsetAt(8192)),
			said: notAt(2, "lseek", 8192), status: 3,
		},
		"past the end, in the last block of two": {
			comment: strings.Repeat(" ", 10000-271), members: second(offsetAt(12000)),
			said: notAt(2, "EOF", 12000), status: 3,
		},
		"in the block after the last of two": {
			comment: strings.Repeat(" ", 10000-271), members: second(offsetAt(20000)),
			said: notAt(2, "lseek", 16384), status: 3,
		},
		"in the second block of two": {
			comment: strings.Repeat(" ", 10000-271), members: second(offsetAt(9000)),
			said: notAt(2, noSignature, 9000), status: 2,
		},
		"first, in a block past the end": {
			members: three(func(members []placed) { members[0].at = offsetAt(100000) }),
			said:    notAt(1, "lseek", 98304), status: 3,
		},
		"in two blocks past the end": {
			members: three(
				func(members []placed) { members[1].at, members[2].at = offsetAt(100000), offsetAt(200000) },
			),
			said:   notAt(2, "lseek", 98304) + notAt(3, "lseek", 196608),
			status: 3,
		},
		"another signature, then past the end": {
			members: three(
				func(members []placed) { members[1].signature, members[2].at = otherSignature, offsetAt(100000) },
			),
			said:   notAt(2, noSignature, 36) + notAt(3, "lseek", 98304),
			status: 3,
		},
		"a signature and the end": {comment: "PK\x03\x04", members: second(atComment), said: cutHeader, status: 51},
		"another signature, then a signature and the end": {
			comment: "PK\x03\x04",
			members: three(func(members []placed) { members[0].signature, members[2].at = otherSignature, atComment }),
			said:    notAt(1, noSignature, 0) + "file #3:  bad local header\n", status: 51,
		},
		"no extra field": {
			comment: string(inComment) + "b", members: second(atComment), said: cutField, status: 51,
		},
		"an extra field in part": {
			comment: string(inComment) + "b\x00\x00\x00", members: second(atComment), said: cutField, status: 2,
		},
		"no extra field after another name": {
			comment: string(inComment) + "n", members: second(atComment),
			said: "n:  bad extra field length (local)\n", status: 51,
		},
		"an extra field in part after another name": {
			comment: string(inComment) + "n\x00\x00\x00", members: second(atComment),
			said: "n:  bad extra field length (local)\n", status: 2,
		},
		"an encrypted member": {
			members: three(func(members []placed) {
				members[1] = placed{name: "b", data: "twelve bytesbbbb\n", flags: 1, signature: otherSignature}
			}),
			said: notAt(2, noSignature, 36), status: 2,
		},
		"a directory": {
			members: three(func(members []placed) {
				members[1] = placed{name: "d/", mode: 0o040755, signature: otherSignature}
			}),
			said: notAt(2, noSignature, 36), status: 2,
		},
		"a link": {
			members: three(func(members []placed) {
				members[1] = placed{name: "l", data: "a", mode: 0o120777, signature: otherSignature}
			}),
			said: notAt(2, noSignature, 36), status: 2,
		},
		"after a member skipped for its method": {
			members: three(func(members []placed) { members[0].method, members[1].signature = 99, otherSignature }),
			said:    notAt(1, noSignature, 36), status: 2,
		},
	}
}

// TestContractALocalHeaderThatDoesNotRead: a member whose local header is
// not where the central directory puts it, or not whole, is not read, and
// is said in Info-ZIP's line for it: the member's number among those worked
// on and the place where no signature is, or the block that place is in
// when the file ends before the block, or the place when it ends before the
// place; "bad local header" where it ends after the signature; and the
// extra field's length where it ends in that, under the name the local
// header has. The status is 2 for a signature or an extra field in part, 3
// for a place the file does not have, 51 for a file that ends in the
// header, and the highest of those when there are several. The line is
// alone: no line names the member, tested or extracted, and one skipped for
// its encryption is not said skipped. The other members are worked on.
func TestContractALocalHeaderThatDoesNotRead(t *testing.T) {
	t.Parallel()

	for name, tc := range misreads() {
		archive, dir := misplaced(t, tc.comment, tc.members...)

		status, stdout, stderr := run(t, "-tqq", archive)
		if status != tc.status || stdout != tc.said || stderr != "" {
			t.Errorf("%s, -tqq: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		status, _, stderr = run(t, "-p", archive)
		if status != tc.status || stderr != tc.said {
			t.Errorf("%s, -p: exit %d\nstderr %q", name, status, stderr)
		}

		status, _, stderr = run(t, "-oq", archive, "-d", filepath.Join(dir, "out"))
		if status != tc.status || stderr != tc.said {
			t.Errorf("%s, -oq: exit %d\nstderr %q", name, status, stderr)
		}
	}

	archive, _ := misplaced(t, "", three(func(members []placed) { members[1].signature = otherSignature })...)

	status, stdout, _ := run(t, "-t", archive)
	if want := "Archive:  " + archive + "\n" +
		"    testing: a                        OK\n" + notAt(2, noSignature, 36) +
		"    testing: c                        OK\n" +
		"At least one error was detected in " + archive + ".\n"; status != unzipcmd.ExitError || stdout != want {
		t.Errorf("-t: exit %d\nstdout %q", status, stdout)
	}
}

// TestContractAMemberIsNumberedAmongThoseWorkedOn: the number in the line
// is the member's among those the run works on, the ones the names given
// and the ones left out leave, without those skipped for their method,
// however many there are.
func TestContractAMemberIsNumberedAmongThoseWorkedOn(t *testing.T) {
	t.Parallel()

	archive, _ := misplaced(t, "", three(func(members []placed) {
		members[0].signature, members[2].signature = otherSignature, otherSignature
	})...)

	for _, tc := range []struct {
		args []string
		said string
	}{
		{[]string{"c"}, notAt(1, noSignature, 72)},
		{[]string{"c", "a"}, notAt(1, noSignature, 0) + notAt(2, noSignature, 72)},
		{[]string{"-x", "a"}, notAt(2, noSignature, 72)},
	} {
		args := append([]string{"-tqq", archive}, tc.args...)

		wantStatus, wantStdout, _ := theirs(t, args...)

		status, stdout, _ := run(t, args...)
		if status != unzipcmd.ExitError || stdout != tc.said || status != wantStatus || stdout != wantStdout {
			t.Errorf("%q: exit %d\nstdout %q\nInfo-ZIP: exit %d\nstdout %q",
				tc.args, status, stdout, wantStatus, wantStdout)
		}
	}

	many := make([]placed, 70)
	for number := range many {
		many[number] = placed{name: fmt.Sprintf("m%02d", number), data: fmt.Sprintf("%02d\n", number)}
	}

	many[2].signature, many[65].signature, many[69].signature = otherSignature, otherSignature, otherSignature

	archive, _ = misplaced(t, "", many...)

	wantStatus, wantStdout, _ := theirs(t, "-tqq", archive)

	status, stdout, _ := run(t, "-tqq", archive)
	if want := notAt(3, noSignature, 72) + notAt(66, noSignature, 2340) + notAt(70, noSignature, 2484); status !=
		unzipcmd.ExitError || stdout != want || status != wantStatus || stdout != wantStdout {
		t.Errorf("seventy: exit %d\nstdout %q\nInfo-ZIP: exit %d\nstdout %q", status, stdout, wantStatus, wantStdout)
	}
}

// TestContractAHeaderTheFileEndsIn: where the file ends in what Info-ZIP
// reads of a local header, Info-ZIP goes on with the bytes it read the time
// before, and this command does not. A signature of fewer than four bytes
// is no signature, where Info-ZIP finds one in the bytes of the signature
// before. A header that is not whole is "bad local header", as one of which
// nothing follows the signature is, where Info-ZIP reads the rest of it in
// the header before. A name that is not whole is "bad filename length",
// under the name the directory has for the member, where Info-ZIP says so
// under the name of the member before when none of the name is there, and
// takes a name there in part with the bytes that follow it in memory; and
// an extra field after no name is said under the directory's name too. A
// second member in a block past the end of the file is said as the first
// is, where Info-ZIP looks for it in the bytes it has, and finds the
// archive's first member at the block's first byte.
func TestContractAHeaderTheFileEndsIn(t *testing.T) {
	t.Parallel()

	whole := localBytes("PK\x03\x04", "bbbb\n", 1, 0, 0, 0)
	second := three(func(members []placed) { members[1].at = atComment })

	for name, tc := range map[string]struct {
		comment string
		members []placed
		said    string
		status  int
		theirs  string
	}{
		"one byte of a signature":    {"P", second, notAt(2, noSignature, 271), 2, cutHeader},
		"two bytes of a signature":   {"PK", second, notAt(2, noSignature, 271), 2, cutHeader},
		"three bytes of a signature": {"PK\x03", second, notAt(2, noSignature, 271), 2, cutHeader},
		"one byte of a header":       {string(whole[:5]), second, cutHeader, 51, ""},
		"ten bytes of a header":      {string(whole[:14]), second, cutHeader, 51, ""},
		"a header less a byte":       {string(whole[:29]), second, cutHeader, 51, ""},
		"no name": {
			string(whole), second, "b:  bad filename length (local)\n", 51, "a:  bad filename length (local)\n",
		},
		"a name in part": {
			string(localBytes("PK\x03\x04", "bbbb\n", 4, 0, 0, 0)) + "bb", second,
			"b:  bad filename length (local)\n", 51, "",
		},
		"a name in part and an extra field": {
			string(localBytes("PK\x03\x04", "bbbb\n", 4, 8, 0, 0)) + "bb", second,
			"b:  bad filename length (local)\n", 51, "",
		},
		"an extra field after no name": {
			string(localBytes("PK\x03\x04", "bbbb\n", 0, 8, 0, 0)), second,
			cutField, 51, "a:  bad extra field length (local)\n",
		},
		"two in a block past the end": {
			"", three(func(members []placed) { members[1].at, members[2].at = offsetAt(100000), offsetAt(100010) }),
			notAt(2, "lseek", 98304) + notAt(3, "lseek", 98304), 3,
			notAt(2, "lseek", 98304) + notAt(3, "EOF", 100010),
		},
		"two in a block past the end, one at its first byte": {
			"", three(func(members []placed) { members[1].at, members[2].at = offsetAt(100000), offsetAt(98304) }),
			notAt(2, "lseek", 98304) + notAt(3, "lseek", 98304), 3,
			notAt(2, "lseek", 98304) + misnamed("c", "a"),
		},
	} {
		archive, dir := misplaced(t, tc.comment, tc.members...)

		status, stdout, stderr := run(t, "-tqq", archive)
		if status != tc.status || stdout != tc.said || stderr != "" {
			t.Errorf("%s, -tqq: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		// The member after is extracted, but where it is the other one
		// past the end.
		made := []string{"a", "c"}
		if tc.comment == "" {
			made = made[:1]
		}

		status, _, stderr = run(t, "-oq", archive, "-d", filepath.Join(dir, "out"))
		if created := under(t, filepath.Join(dir, "out")); status != tc.status || stderr != tc.said ||
			!slices.Equal(created, made) {
			t.Errorf("%s, -oq: exit %d\nstderr %q\ncreated %q", name, status, stderr, created)
		}

		if _, theirStdout, _ := theirs(t, "-tqq", archive); tc.theirs != "" && theirStdout != tc.theirs {
			t.Errorf("%s: Info-ZIP says %q", name, theirStdout)
		}
	}
}

// TestContractTheStatusOfSeveralHeadersThatDoNotRead: the run ends with
// the highest status its members earned. Info-ZIP ends with the status of
// the last local header that did not read, a lower one than that of one
// before it too.
func TestContractTheStatusOfSeveralHeadersThatDoNotRead(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		comment        string
		members        []placed
		said           string
		status, theirs int
	}{
		"past the end, then another signature": {
			"", three(func(members []placed) { members[1].at, members[2].signature = offsetAt(100000), otherSignature }),
			notAt(2, "lseek", 98304) + notAt(3, noSignature, 72), 3, 2,
		},
		"a signature and the end, then another signature": {
			"PK\x03\x04",
			three(func(members []placed) { members[0].at, members[2].signature = atComment, otherSignature }),
			"file #1:  bad local header\n" + notAt(3, noSignature, 72), 51, 2,
		},
	} {
		archive, _ := misplaced(t, tc.comment, tc.members...)

		theirStatus, theirStdout, _ := theirs(t, "-tqq", archive)

		status, stdout, _ := run(t, "-tqq", archive)
		if status != tc.status || stdout != tc.said || theirStatus != tc.theirs || theirStdout != tc.said {
			t.Errorf("%s: exit %d\nstdout %q\nInfo-ZIP: exit %d\nstdout %q",
				name, status, stdout, theirStatus, theirStdout)
		}
	}
}

// TestContractALocalHeaderThatDoesNotReadAsInfoZIP: Info-ZIP tests each of
// those archives with the same status and the same lines, writes the same
// under -p, and extracts the same files with the same status and the same
// lines. Not quiet, an archive with a comment is left out: Info-ZIP writes
// the comment.
func TestContractALocalHeaderThatDoesNotReadAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, tc := range misreads() {
		for _, option := range []string{"-t", "-tq", "-tqq", "-p", "-o", "-oq"} {
			if tc.comment != "" && (option == "-t" || option == "-o") {
				continue
			}

			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				archive, dir := misplaced(t, tc.comment, tc.members...)
				out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")
				args, theirArgs := []string{option, archive}, []string{option, archive}

				if strings.HasPrefix(option, "-o") {
					args, theirArgs = append(args, "-d", out), append(theirArgs, "-d", theirOut)
				}

				wantStatus, wantStdout, wantStderr := theirs(t, theirArgs...)

				status, stdout, stderr := run(t, args...)
				if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout ||
					stderr != wantStderr {
					t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
						status, stdout, stderr, wantStatus, wantStdout, wantStderr)
				}

				if !strings.HasPrefix(option, "-o") {
					return
				}

				if created, wantCreated := under(t, out), under(t, theirOut); !slices.Equal(created, wantCreated) {
					t.Errorf("created %q, Info-ZIP %q", created, wantCreated)
				}
			})
		}
	}
}
