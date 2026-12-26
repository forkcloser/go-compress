package unzipcmd_test

import (
	"bytes"
	"cmp"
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

// again is what Info-ZIP says when it looks for a local header a second
// time, the offsets moved another way.
const again = "  (attempting to re-compensate)\n"

// testedOK is the line of a member that tests well.
func testedOK(name string) string {
	return fmt.Sprintf("    testing: %-22s   OK\n", name)
}

// sought is an archive of three members, "a" at 0, "b" at 36 and "c" at
// 72, whose end record or first bytes are changed, each member's offset in
// the directory moved by a number: what Info-ZIP says of the end record,
// then of the members under -t, with NAME for the archive, and the status
// that earns. Where Info-ZIP ends with another, which is that of the last
// member it did not find, that one.
type sought struct {
	change func([]byte) []byte
	by     [3]int
	said   string
	lines  string
	status int
	last   int
}

// archive writes the archive.
func (s sought) archive(t *testing.T) string {
	t.Helper()

	archive, _ := misplaced(t, "", three(func(members []placed) {
		for at := range members {
			members[at].at = func(own, _ uint32) uint32 { return uint32(int(own) + s.by[at]) }
		}
	})...)

	if err := os.WriteFile(archive, s.change([]byte(readFile(t, archive))), 0o644); err != nil {
		t.Fatal(err)
	}

	return archive
}

// soughtAgain is archives whose end record puts the directory seven bytes
// from where it is, lower, higher, or lower for seven bytes that are
// before the archive, by where their members' offsets send.
func soughtAgain() map[string]sought {
	const sig = noSignature

	var (
		low  = field(offsetField, -7)
		high = field(offsetField, 7)
		lead = after("JUNKJUN")
		more = counted(extraBytes, "7 extra bytes")
		less = counted(missing, "7")
		all  = testedOK("a") + testedOK("b") + testedOK("c")
	)

	return map[string]sought{
		"low, the offsets right": {
			change: low, said: more, status: unzipcmd.ExitError,
			lines: notAt(1, sig, 7) + again + all,
		},
		"low, the second wrong": {
			change: low, by: [3]int{0, 3, 0}, said: more, status: unzipcmd.ExitFormat, last: unzipcmd.ExitError,
			lines: notAt(1, sig, 7) + again + testedOK("a") +
				notAt(2, sig, 39) + again + notAt(2, sig, 39) + notAt(3, sig, 79),
		},
		"low, the third wrong": {
			change: low, by: [3]int{0, 0, 3}, said: more, status: unzipcmd.ExitFormat,
			lines: notAt(1, sig, 7) + again + testedOK("a") + testedOK("b") +
				notAt(3, sig, 75) + again + notAt(3, sig, 75),
		},
		"low, the second as the end record has it": {
			change: low, by: [3]int{0, -7, 0}, said: more, status: unzipcmd.ExitError,
			lines: notAt(1, sig, 7) + again + testedOK("a") + notAt(2, sig, 29) + again + testedOK("b") +
				notAt(3, sig, 79),
		},
		"low, the second and the third as the end record has them": {
			change: low, by: [3]int{0, -7, -7}, said: more, status: unzipcmd.ExitError,
			lines: notAt(1, sig, 7) + again + testedOK("a") + notAt(2, sig, 29) + again + testedOK("b") + testedOK("c"),
		},
		"low, the first wrong": {
			change: low, by: [3]int{3, 0, 0}, said: more, status: unzipcmd.ExitFormat,
			lines: notAt(1, sig, 10) + again + notAt(1, sig, 10) + testedOK("b") + testedOK("c"),
		},
		"low, the second past the end when moved again": {
			change: low, by: [3]int{0, 232, 0}, said: more, status: unzipcmd.ExitFormat, last: unzipcmd.ExitError,
			lines: notAt(1, sig, 7) + again + testedOK("a") +
				notAt(2, sig, 268) + again + notAt(2, "EOF", 268) + notAt(3, sig, 79),
		},
		"low, the first past the end": {
			change: low, by: [3]int{100000, 0, 0}, said: more, status: unzipcmd.ExitFormat, last: unzipcmd.ExitError,
			lines: notAt(1, "lseek", 98304) + notAt(2, sig, 43) + notAt(3, sig, 79),
		},
		"bytes before, the offsets without them": {
			change: lead, said: more, status: unzipcmd.ExitWarning, lines: all,
		},
		"bytes before, the first with them": {
			change: lead, by: [3]int{7, 0, 0}, said: more, status: unzipcmd.ExitError,
			lines: notAt(1, sig, 14) + again + testedOK("a") +
				notAt(2, sig, 36) + again + testedOK("b") + testedOK("c"),
		},
		"bytes before, the offsets with them": {
			change: lead, by: [3]int{7, 7, 7}, said: more, status: unzipcmd.ExitError,
			lines: notAt(1, sig, 14) + again + all,
		},
		"bytes before, the second with them": {
			change: lead, by: [3]int{0, 7, 0}, said: more, status: unzipcmd.ExitError,
			lines: testedOK("a") + notAt(2, sig, 50) + testedOK("c"),
		},
		"high, the offsets right": {
			change: high, said: less, status: unzipcmd.ExitError,
			lines: beforeAll + again + all,
		},
		"high, the first as the end record has it": {
			change: high, by: [3]int{7, 0, 0}, said: less, status: unzipcmd.ExitError,
			lines: testedOK("a") + notAt(2, sig, 29) + notAt(3, sig, 65),
		},
		"high, the second wrong": {
			change: high, by: [3]int{0, 3, 0}, said: less, status: unzipcmd.ExitFormat, last: unzipcmd.ExitError,
			lines: beforeAll + again + testedOK("a") +
				notAt(2, sig, 39) + again + notAt(2, sig, 39) + notAt(3, sig, 65),
		},
		"high, the second before the file when moved again": {
			change: high, by: [3]int{0, -33, 0}, said: less, status: unzipcmd.ExitFormat, last: unzipcmd.ExitError,
			lines: beforeAll + again + testedOK("a") + notAt(2, sig, 3) + again + beforeAll + notAt(3, sig, 65),
		},
		"high, the second before the file": {
			change: high, by: [3]int{7, -33, 0}, said: less, status: unzipcmd.ExitFormat, last: unzipcmd.ExitError,
			lines: testedOK("a") + beforeAll + notAt(3, sig, 65),
		},
		"high, the first wrong": {
			change: high, by: [3]int{3, 0, 0}, said: less, status: unzipcmd.ExitFormat, last: unzipcmd.ExitError,
			lines: beforeAll + again + notAt(1, sig, 3) + again + beforeAll + notAt(2, sig, 29) + notAt(3, sig, 65),
		},
	}
}

// detected is the last line of a test of one of those archives that ends
// with that status: a warning is the end record's, and nothing is wrong
// with the members.
func detected(status int, archive string) string {
	if status == unzipcmd.ExitWarning {
		return "No errors detected in compressed data of " + archive + ".\n"
	}

	return "At least one error was detected in " + archive + ".\n"
}

// TestContractALocalHeaderIsLookedForAgain: where the end record does not
// put the directory where it is, every offset is moved by the difference,
// and Info-ZIP looks a second time for a local header that is not where
// that sends: with the offsets as they are written for the first member it
// works on, which the members after it then keep, and moved again for a
// later one, which the members after that one keep. It says so, an error,
// and reads the member where it finds it. A member it finds at neither
// place is status 3, and one it does not look for twice is the error it
// was. A place before the file's first byte is Info-ZIP's line for that,
// and looked for again like any other when the member is the first.
func TestContractALocalHeaderIsLookedForAgain(t *testing.T) {
	t.Parallel()

	for name, tc := range soughtAgain() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			archive := tc.archive(t)
			want := "Archive:  " + archive + "\n" + of(tc.said+tc.lines, "NAME", archive) + detected(tc.status, archive)

			status, stdout, stderr := run(t, "-t", archive)
			if status != tc.status || stdout != want || stderr != "" {
				t.Errorf("exit %d\nstdout %q\nstderr %q\nwant %d\nstdout %q", status, stdout, stderr, tc.status, want)
			}
		})
	}
}

// TestContractTheFirstMemberWorkedOnIsLookedForAgain: the member looked
// for again with the offsets as written is the first one worked on, which
// is the first of those asked for.
func TestContractTheFirstMemberWorkedOnIsLookedForAgain(t *testing.T) {
	t.Parallel()

	archive := soughtAgain()["low, the offsets right"].archive(t)
	want := "Archive:  " + archive + "\n" + of(counted(extraBytes, "7 extra bytes"), "NAME", archive) +
		notAt(1, noSignature, 43) + again + testedOK("b") + testedOK("c") + detected(unzipcmd.ExitError, archive)

	status, stdout, stderr := run(t, "-t", archive, "b", "c")
	if status != unzipcmd.ExitError || stdout != want || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nwant stdout %q", status, stdout, stderr, want)
	}

	wantStatus, wantStdout, wantStderr := theirs(t, "-t", archive, "b", "c")
	if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
		t.Errorf("Info-ZIP: exit %d\nstdout %q\nstderr %q", wantStatus, wantStdout, wantStderr)
	}
}

// TestContractAMemberFoundAgainIsExtracted: extracting, what is said of
// the local headers is on standard error, and a member found the second
// time is extracted as any other.
func TestContractAMemberFoundAgainIsExtracted(t *testing.T) {
	t.Parallel()

	tc := soughtAgain()["bytes before, the first with them"]
	archive := tc.archive(t)
	out := filepath.Join(t.TempDir(), "out")

	extracting := func(name string) string {
		return fmt.Sprintf(" extracting: %-22s  \n", filepath.Join(out, name))
	}

	status, stdout, stderr := run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitError || stderr != of(tc.said, "NAME", archive)+
		notAt(1, noSignature, 14)+again+notAt(2, noSignature, 36)+again ||
		stdout != "Archive:  "+archive+"\n"+extracting("a")+extracting("b")+extracting("c") {
		t.Errorf("exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	if got := readFile(t, filepath.Join(out, "a")) + readFile(t, filepath.Join(out, "b")) +
		readFile(t, filepath.Join(out, "c")); got != "aaaa\nbbbb\ncccc\n" {
		t.Errorf("extracted %q", got)
	}
}

// TestContractAMemberFoundAgainKeepsItsError: a warning its local header
// then earns a member found the second time, as a zip64 field that is too
// short does, is said and leaves the status the error it was. Info-ZIP
// writes the same.
func TestContractAMemberFoundAgainKeepsItsError(t *testing.T) {
	t.Parallel()

	archive, _ := shortFields(t)["of deflated data"].member.archive(t)
	if err := os.WriteFile(archive, field(offsetField, -7)([]byte(readFile(t, archive))), 0o644); err != nil {
		t.Fatal(err)
	}

	status, stdout, stderr := run(t, "-t", archive)
	if status != unzipcmd.ExitError || !strings.Contains(stdout, again+corruptField) || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	wantStatus, wantStdout, wantStderr := theirs(t, "-t", archive)
	if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
		t.Errorf("Info-ZIP: exit %d\nstdout %q\nstderr %q\nfound %q", wantStatus, wantStdout, wantStderr, stdout)
	}
}

// TestContractALocalHeaderLookedForAgainAsInfoZIP: Info-ZIP tests and
// extracts each of those archives with the same lines on both streams, and
// leaves the same files. Its status is the same but where a member it does
// not find follows one that earned a higher status: it ends with that of
// the last such member, and the run here with the highest.
func TestContractALocalHeaderLookedForAgainAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, tc := range soughtAgain() {
		for _, option := range []string{"-t", "-tq", "-o", "-oq"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				archive := tc.archive(t)
				out, theirOut := resolved(t, t.TempDir()), resolved(t, t.TempDir())

				wantStatus, wantStdout, wantStderr := theirs(t, option, archive, "-d", theirOut)

				if tc.last != 0 {
					if wantStatus != tc.last {
						t.Errorf("Info-ZIP: exit %d, not %d", wantStatus, tc.last)
					}

					wantStatus = tc.status
				}

				status, stdout, stderr := run(t, option, archive, "-d", out)
				if status != wantStatus || stdout != strings.ReplaceAll(wantStdout, theirOut, out) ||
					stderr != strings.ReplaceAll(wantStderr, theirOut, out) {
					t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
						status, stdout, stderr, wantStatus, wantStdout, wantStderr)
				}

				if created, wantCreated := under(t, out), under(t, theirOut); !slices.Equal(created, wantCreated) {
					t.Errorf("created %q, Info-ZIP %q", created, wantCreated)
				}
			})
		}
	}
}

// TestContractALocalHeaderIsLookedForAgainInALaterBlock: how the offsets
// are moved is kept from one member to the next through the whole archive,
// past the sixty-four members Info-ZIP reads the directory by: of seventy
// members whose end record is seven bytes low, the first is looked for
// again as written, and the sixty-seventh, whose offset is as the end
// record has it, again as moved. The three after it, whose offsets are
// right, are then looked for as moved, and not found. Info-ZIP writes the
// same.
func TestContractALocalHeaderIsLookedForAgainInALaterBlock(t *testing.T) {
	t.Parallel()

	const later = 66

	members := make([]placed, 70)
	for at := range members {
		members[at] = placed{name: fmt.Sprintf("m%03d", at), data: "data\n"}
	}

	members[later].at = func(own, _ uint32) uint32 { return own - 7 }

	archive, _ := misplaced(t, "", members...)
	if err := os.WriteFile(archive, field(offsetField, -7)([]byte(readFile(t, archive))), 0o644); err != nil {
		t.Fatal(err)
	}

	// Each member is thirty-nine bytes: a header, a name of four, five of data.
	want := "Archive:  " + archive + "\n" + of(counted(extraBytes, "7 extra bytes"), "NAME", archive) +
		notAt(1, noSignature, 7) + again

	for at, member := range members {
		switch {
		case at == later:
			want += notAt(at+1, noSignature, int64(39*at-7)) + again + testedOK(member.name)
		case at > later:
			want += notAt(at+1, noSignature, int64(39*at+7))
		default:
			want += testedOK(member.name)
		}
	}

	want += detected(unzipcmd.ExitError, archive)

	status, stdout, stderr := run(t, "-t", archive)
	if status != unzipcmd.ExitError || stdout != want || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nwant stdout %q", status, stdout, stderr, want)
	}

	wantStatus, wantStdout, wantStderr := theirs(t, "-t", archive)
	if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
		t.Errorf("Info-ZIP: exit %d\nstdout %q\nstderr %q", wantStatus, wantStdout, wantStderr)
	}
}

// beforeTheFile is an archive of "a", "b" and "c" where that member's
// offset is in its zip64 field and is that one, its sixty-fourth bit set,
// which is a negative offset to Info-ZIP, the end record then changed.
func beforeTheFile(t *testing.T, member int, offset uint64, change func([]byte) []byte) string {
	t.Helper()

	members := []twoNames{
		{central: "a", local: "a", data: "aaaa\n"},
		{central: "b", local: "b", data: "bbbb\n"},
		{central: "c", local: "c", data: "cccc\n"},
	}
	members[member].wide = 1

	archive, _ := handwritten(t, 0, members...)
	content := []byte(readFile(t, archive))

	// The one zip64 field of the archive: its tag, its length, the offset.
	field := bytes.LastIndex(content, []byte{1, 0, 8, 0})
	if field < 0 {
		t.Fatal("no zip64 field")
	}

	binary.LittleEndian.PutUint64(content[field+4:], offset)

	if err := os.WriteFile(archive, change(content), 0o644); err != nil {
		t.Fatal(err)
	}

	return archive
}

// TestContractAnOffsetBeforeTheFile: a member whose offset is negative, as
// one with its sixty-fourth bit set is, has Info-ZIP's line for a place
// before the file, status 3, and the members after it are read. Where the
// offsets are moved up it is looked for again as written when it is the
// first member, and is no more there. Moved down, it is a place past the
// end of any file. Info-ZIP writes the same, but of an offset that has a
// bit set in its sixth byte, which it leaves out: three bytes before the
// file, moved up by seven, is the fifth byte of the file here.
func TestContractAnOffsetBeforeTheFile(t *testing.T) {
	t.Parallel()

	const (
		sig     = noSignature
		far     = 1 << 63
		threeTo = math.MaxUint64 - 2
	)

	low := field(offsetField, -7)
	more := counted(extraBytes, "7 extra bytes")

	for name, tc := range map[string]struct {
		member  int
		offset  uint64
		change  func([]byte) []byte
		lines   string
		last    int
		misread bool
	}{
		"the first":  {0, far, bytes.Clone, beforeAll + testedOK("b") + testedOK("c"), 0, false},
		"the second": {1, far, bytes.Clone, testedOK("a") + beforeAll + testedOK("c"), 0, false},
		"the first, the end record low": {
			0, far, low, more + beforeAll + again + beforeAll + testedOK("b") + testedOK("c"), 0, false,
		},
		"the first, the end record high": {
			0, far, field(offsetField, 7),
			counted(missing, "7") + notAt(1, "lseek", 9223372036854767616) + notAt(2, sig, 29) + notAt(3, sig, 65),
			unzipcmd.ExitError, false,
		},
		"three bytes before, the first, the end record low": {
			0, threeTo, low, more + notAt(1, sig, 4) + again + beforeAll + testedOK("b") + testedOK("c"), 0, true,
		},
		"three bytes before, the second, the end record low": {
			1, threeTo, low, more + notAt(1, sig, 7) + again + testedOK("a") + beforeAll + testedOK("c"), 0, true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			archive := beforeTheFile(t, tc.member, tc.offset, tc.change)
			want := "Archive:  " + archive + "\n" + of(tc.lines, "NAME", archive) +
				detected(unzipcmd.ExitFormat, archive)

			status, stdout, stderr := run(t, "-t", archive)
			if status != unzipcmd.ExitFormat || stdout != want || stderr != "" {
				t.Errorf("exit %d\nstdout %q\nstderr %q\nwant stdout %q", status, stdout, stderr, want)
			}

			if tc.misread {
				return
			}

			wantStatus, wantStdout, wantStderr := theirs(t, "-t", archive)
			if wantStatus != cmp.Or(tc.last, unzipcmd.ExitFormat) || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("Info-ZIP: exit %d\nstdout %q\nstderr %q", wantStatus, wantStdout, wantStderr)
			}
		})
	}
}
