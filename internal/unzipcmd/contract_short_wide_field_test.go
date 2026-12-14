package unzipcmd_test

import (
	"encoding/binary"
	"hash/crc32"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// corruptField is Info-ZIP's line for a zip64 field that ends before a
// length its header leaves to it.
const corruptField = "warning:  extra field (type: 0x0001) corrupt.  Continuing...\n"

// extraField is one extra field: its tag, its length, and what it holds.
func extraField(tag uint16, held ...byte) []byte {
	field := binary.LittleEndian.AppendUint16(nil, tag)
	field = binary.LittleEndian.AppendUint16(field, uint16(len(held)))

	return append(field, held...)
}

// shortFields is members whose local header has a zip64 field, by what is
// short or not about it, and whether Info-ZIP's line is due.
func shortFields(t *testing.T) map[string]struct {
	member twoHeaded
	warned bool
} {
	t.Helper()

	const data = "data\n"

	packed := deflated(t, data)
	sum := crc32.ChecksumIEEE([]byte(data))
	both := func(r *reading) { r.packed, r.plain = math.MaxUint32, math.MaxUint32 }
	own := func(r *reading) { r.plain = math.MaxUint32 }
	held := func(r *reading) { r.packed = math.MaxUint32 }
	inflates := func(r *reading) { r.method, r.crc, r.plain = 8, sum, uint32(len(data)) }
	inflating := func(r *reading) { inflates(r); r.plain = math.MaxUint32 }
	four := []byte{5, 0, 0, 0}

	return map[string]struct {
		member twoHeaded
		warned bool
	}{
		"one length of two": {twoHeaded{data: data, local: both, extra: wideSizes(5)}, true},
		"no length of two":  {twoHeaded{data: data, local: both, extra: wideSizes()}, true},
		"one length and half of the next": {
			twoHeaded{data: data, local: both, extra: extraField(1, append(wideSizes(5)[4:], four...)...)}, true,
		},
		"no length of one":   {twoHeaded{data: data, local: own, extra: wideSizes()}, true},
		"half a length":      {twoHeaded{data: data, local: own, extra: extraField(1, four...)}, true},
		"half the other one": {twoHeaded{data: data, local: held, extra: extraField(1, four...)}, true},
		"after another field": {
			twoHeaded{data: data, local: both, extra: append(extraField(0x6666, 1, 2), wideSizes(5)...)}, true,
		},
		"of deflated data": {
			twoHeaded{data: packed, central: inflates, local: inflating, extra: wideSizes()}, true,
		},
		"of an encrypted member": {
			twoHeaded{
				data:    "twelve bytes" + data,
				central: func(r *reading) { r.flags, r.plain = 1, 5 },
				local:   func(r *reading) { both(r); r.flags = 1 },
				extra:   wideSizes(5),
			},
			true,
		},
		"of a member of two names": {
			twoHeaded{data: data, localName: "n", local: own, extra: wideSizes()}, true,
		},
		"both lengths": {twoHeaded{data: data, local: both, extra: wideSizes(5, 5)}, false},
		"the one length": {
			twoHeaded{data: packed, central: inflates, local: inflating, extra: wideSizes(5)}, false,
		},
		"no field":                 {twoHeaded{data: data, local: both}, false},
		"nothing left to it":       {twoHeaded{data: data, extra: wideSizes()}, false},
		"nothing left to its half": {twoHeaded{data: data, extra: extraField(1, four...)}, false},
		"lengths left to the end": {
			twoHeaded{data: data, local: func(r *reading) { both(r); r.flags = 8 }, extra: wideSizes(5)}, false,
		},
		"a field longer than what is left": {
			twoHeaded{data: data, local: both, extra: append([]byte{1, 0, 40, 0}, wideSizes(5)[4:]...)}, false,
		},
		"two bytes after it": {twoHeaded{data: data, local: both, extra: append(wideSizes(5, 5), 1, 0)}, false},
		"of a member skipped for its method": {
			twoHeaded{data: data, central: func(r *reading) { r.method = 99 }, local: both, extra: wideSizes(5)}, false,
		},
	}
}

// TestContractALocalZip64FieldThatIsTooShort: a local header that leaves a
// length to a zip64 field which ends before it is Info-ZIP's warning for
// the field, before anything else is said of the member, and status 1 when
// nothing worse follows: on standard output under -t and on standard error
// under -p, quiet or not. The length stays the thirty-two ones the header
// has. No such line where the header leaves nothing to the field, where it
// has none, or where its flags leave the lengths to the end.
func TestContractALocalZip64FieldThatIsTooShort(t *testing.T) {
	t.Parallel()

	for name, tc := range shortFields(t) {
		archive, _ := tc.member.archive(t)

		status, stdout, stderr := run(t, "-tqq", archive)
		if strings.HasPrefix(stdout, corruptField) != tc.warned || strings.Count(stdout, "corrupt") > 1 ||
			tc.warned && status == unzipcmd.ExitOK || stderr != "" {
			t.Errorf("%s, -tqq: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		status, stdout, _ = run(t, "-t", archive)
		if strings.HasPrefix(stdout, "Archive:  "+archive+"\n"+corruptField) != tc.warned ||
			tc.warned && status == unzipcmd.ExitOK {
			t.Errorf("%s, -t: exit %d\nstdout %q", name, status, stdout)
		}

		status, _, stderr = run(t, "-p", archive)
		if strings.HasPrefix(stderr, corruptField) != tc.warned || tc.warned && status == unzipcmd.ExitOK {
			t.Errorf("%s, -p: exit %d\nstderr %q", name, status, stderr)
		}
	}

	archive, _ := shortFields(t)["of deflated data"].member.archive(t)

	status, stdout, stderr := run(t, "-p", archive)
	if status != unzipcmd.ExitWarning || stdout != "data\n" || stderr != corruptField {
		t.Errorf("the warning alone: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	archive, _ = shortFields(t)["of a member of two names"].member.archive(t)

	status, stdout, _ = run(t, "-tqq", archive)
	if want := corruptField + misnamed("m", "n") + twoLengths("4294967295", "5"); status != unzipcmd.ExitWarning ||
		stdout != want {
		t.Errorf("before the other lines: exit %d\nstdout %q", status, stdout)
	}
}

// TestContractAZip64FieldIsItsOwnBytes: a length the field is too short
// for is not read from the bytes after the field, those of the next extra
// field or of a second zip64 one. Info-ZIP reads it there, as a length of
// some billions of bytes, and has no warning for the field; the status it
// ends with is the same.
func TestContractAZip64FieldIsItsOwnBytes(t *testing.T) {
	t.Parallel()

	const data = "data\n"

	both := func(r *reading) { r.packed, r.plain = math.MaxUint32, math.MaxUint32 }
	other := extraField(0x6666, 5, 0, 0, 0, 0, 0, 0, 0, 9, 9)

	for name, tc := range map[string]struct {
		member twoHeaded
		said   string
	}{
		"another field after it": {
			twoHeaded{data: data, local: both, extra: append(wideSizes(5), other...)},
			twoLengths("5", "4294967295"),
		},
		"a second zip64 field after it": {
			twoHeaded{data: data, local: both, extra: append(wideSizes(5), wideSizes(5)...)},
			twoLengths("5", "4294967295"),
		},
		"another field after an empty one": {
			twoHeaded{data: data, local: func(r *reading) { r.plain = math.MaxUint32 }, extra: append(wideSizes(), other...)},
			twoLengths("4294967295", "5"),
		},
	} {
		archive, _ := tc.member.archive(t)

		wantStatus, theirStdout, _ := theirs(t, "-tqq", archive)

		status, stdout, stderr := run(t, "-tqq", archive)
		if status != wantStatus || !strings.HasPrefix(stdout, corruptField+tc.said) || stderr != "" ||
			strings.Contains(theirStdout, corruptField) || strings.HasPrefix(theirStdout, tc.said) {
			t.Errorf("%s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q",
				name, status, stdout, stderr, wantStatus, theirStdout)
		}
	}
}

// TestContractALocalZip64FieldThatIsTooShortAsInfoZIP: Info-ZIP tests each
// of those members with the same status and the same lines, and writes the
// same under -p; extracting, it ends with the same status, writes the same
// on standard output and leaves the same files, and not quiet writes the
// same on standard error where the data inflates.
func TestContractALocalZip64FieldThatIsTooShortAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, tc := range shortFields(t) {
		for _, option := range []string{"-t", "-tq", "-tqq", "-p"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				archive, _ := tc.member.archive(t)

				wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

				status, stdout, stderr := run(t, option, archive)
				if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
					t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
						status, stdout, stderr, wantStatus, wantStdout, wantStderr)
				}
			})
		}

		for _, option := range []string{"-o", "-oq"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				archive, dir := tc.member.archive(t)
				out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

				wantStatus, wantStdout, wantStderr := theirs(t, option, archive, "-d", theirOut)

				status, stdout, stderr := run(t, option, archive, "-d", out)
				if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout ||
					strings.HasPrefix(stderr, corruptField) != strings.HasPrefix(wantStderr, corruptField) {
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
