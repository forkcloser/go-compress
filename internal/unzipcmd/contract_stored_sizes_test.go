package unzipcmd_test

import (
	"hash/crc32"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// twoLengths is Info-ZIP's two lines for a stored member "m" whose local
// header gives those two lengths.
func twoLengths(plain, held string) string {
	return "m:  ucsize " + plain + " <> csize " + held + " for STORED entry\n" +
		"         continuing with \"compressed\" size value\n"
}

// ofTwoLengths is a member by what its headers say of its lengths, with the
// two that Info-ZIP's lines name, or none where it writes no such lines,
// and whether the member is one it then skips as encrypted.
type ofTwoLengths struct {
	member      twoHeaded
	plain, held string
	encrypted   bool
}

func storedSizes(t *testing.T) map[string]ofTwoLengths {
	t.Helper()

	const (
		data  = "data\n"
		keyed = "twelve bytes" + data
	)

	wide := func(r *reading) { r.packed, r.plain = math.MaxUint32, math.MaxUint32 }
	encrypted := func(r *reading) { r.flags = 1; r.plain = 5 }

	return map[string]ofTwoLengths{
		"alike": {member: twoHeaded{data: data}},
		"larger": {
			member: twoHeaded{data: data, local: func(r *reading) { r.plain = 8 }},
			plain:  "8", held: "5",
		},
		"smaller": {
			member: twoHeaded{data: data, local: func(r *reading) { r.plain = 3 }},
			plain:  "3", held: "5",
		},
		"none": {
			member: twoHeaded{data: data, local: func(r *reading) { r.plain = 0 }},
			plain:  "0", held: "5",
		},
		"larger in the directory alone": {
			member: twoHeaded{data: data, central: func(r *reading) { r.plain = 8 }},
		},
		"left to the end": {
			member: twoHeaded{data: data, local: func(r *reading) { r.flags, r.crc, r.packed, r.plain = 8, 0, 0, 8 }},
		},
		"left to the end, and larger in the directory": {
			member: twoHeaded{
				data:    data,
				central: func(r *reading) { r.plain = 8 },
				local:   func(r *reading) { r.flags, r.crc, r.packed, r.plain = 8, 0, 0, 0 },
			},
			plain: "8", held: "5",
		},
		"left to the end in the directory alone": {
			member: twoHeaded{
				data:    data,
				central: func(r *reading) { r.flags = 8 },
				local:   func(r *reading) { r.plain = 8 },
			},
			plain: "8", held: "5",
		},
		"wide": {
			member: twoHeaded{data: data, local: wide, extra: wideSizes(8, 5)},
			plain:  "8", held: "5",
		},
		"wide and alike": {member: twoHeaded{data: data, local: wide, extra: wideSizes(5, 5)}},
		"its own length wide": {
			member: twoHeaded{data: data, local: func(r *reading) { r.plain = math.MaxUint32 }, extra: wideSizes(8)},
			plain:  "8", held: "5",
		},
		"its own length past sixty-three bits": {
			member: twoHeaded{
				data:  data,
				local: func(r *reading) { r.plain = math.MaxUint32 },
				extra: wideSizes(1 << 63),
			},
			plain: "9223372036854775808", held: "5",
		},
		"stored by the local header alone": {
			member: twoHeaded{
				data:    data,
				central: func(r *reading) { r.method = 8 },
				local:   func(r *reading) { r.plain = 8 },
			},
			plain: "8", held: "5",
		},
		"deflated by the local header alone": {
			member: twoHeaded{
				data:    deflated(t, data),
				central: func(r *reading) { r.crc, r.plain = crc32.ChecksumIEEE([]byte(data)), 5 },
				local:   func(r *reading) { r.method, r.crc, r.plain = 8, crc32.ChecksumIEEE([]byte(data)), 5 },
			},
		},
		"encrypted": {
			member:    twoHeaded{data: keyed, central: encrypted, local: encrypted},
			encrypted: true,
		},
		"encrypted, and larger": {
			member: twoHeaded{
				data:    keyed,
				central: encrypted,
				local:   func(r *reading) { r.flags, r.plain = 1, 8 },
			},
			plain: "8", held: "5", encrypted: true,
		},
		"encrypted, and shorter than a key": {
			member: twoHeaded{
				data:    data,
				central: func(r *reading) { r.flags = 1 },
				local:   func(r *reading) { r.flags = 1 },
			},
			plain: "5", held: "18446744073709551609", encrypted: true,
		},
		"encrypted by the local header alone": {
			member: twoHeaded{data: data, local: func(r *reading) { r.flags, r.plain = 1, 8 }},
			plain:  "8", held: "5",
		},
		"a link": {
			member: twoHeaded{data: "ok", mode: 0o120777, local: func(r *reading) { r.plain = 8 }},
			plain:  "8", held: "2",
		},
	}
}

// TestContractAStoredMemberOfTwoLengths: a member its local header gives as
// stored, and of another length than its data has, is Info-ZIP's two lines
// and status 1, before the member's own line, where nothing was said: on
// standard output under -t, quiet or not, and on standard error under -p.
// The lengths are the ones the member is read by, the directory's when the
// local flags leave them to the end and a zip64 field's when that holds
// them, and an encrypted member's data is twelve bytes shorter, below
// nothing when it has fewer.
func TestContractAStoredMemberOfTwoLengths(t *testing.T) {
	t.Parallel()

	for name, tc := range storedSizes(t) {
		archive, _ := tc.member.archive(t)

		said, status := "", unzipcmd.ExitOK
		if tc.plain != "" {
			said, status = twoLengths(tc.plain, tc.held), unzipcmd.ExitWarning
		}

		line := "    testing: m                        OK\n"
		if tc.encrypted {
			line, status = "   skipping: m                       unable to get password\n", unzipcmd.ExitPassword
		}

		closing := "At least one error was detected in " + archive + ".\n"

		switch status {
		case unzipcmd.ExitOK:
			closing = "No errors detected in compressed data of " + archive + ".\n"
		case unzipcmd.ExitWarning:
			closing = "At least one warning-error was detected in " + archive + ".\n"
		}

		want := "Archive:  " + archive + "\n" + said + line + closing

		got, stdout, stderr := run(t, "-t", archive)
		if got != status || stdout != want || stderr != "" {
			t.Errorf("%s, -t: exit %d\nstdout %q\nstderr %q\nwant %q", name, got, stdout, stderr, want)
		}

		got, stdout, _ = run(t, "-tqq", archive)
		if !strings.HasPrefix(stdout, said) || got != status || said == "" && strings.Contains(stdout, "STORED") {
			t.Errorf("%s, -tqq: exit %d\nstdout %q", name, got, stdout)
		}

		got, _, stderr = run(t, "-p", archive)
		if !strings.HasPrefix(stderr, said) || got != status || said == "" && strings.Contains(stderr, "STORED") {
			t.Errorf("%s, -p: exit %d\nstderr %q", name, got, stderr)
		}
	}
}

// TestContractTwoLengthsAfterTwoNames: the lines for the lengths come after
// those for a local name that differs, as Info-ZIP writes them, and a
// member skipped for its method gets neither.
func TestContractTwoLengthsAfterTwoNames(t *testing.T) {
	t.Parallel()

	archive, _ := twoHeaded{
		data: "data\n", localName: "n", local: func(r *reading) { r.plain = 8 },
	}.archive(t)

	status, stdout, stderr := run(t, "-tq", archive)
	if want := misnamed("m", "n") + twoLengths("8", "5") +
		"At least one warning-error was detected in " + archive + ".\n"; status != unzipcmd.ExitWarning ||
		stdout != want || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	archive, _ = twoHeaded{
		data: "data\n", central: func(r *reading) { r.method = 99 }, local: func(r *reading) { r.plain = 8 },
	}.archive(t)

	status, stdout, stderr = run(t, "-tqq", archive)
	if status != unzipcmd.ExitUnsupported || stdout != "" || stderr != "" {
		t.Errorf("skipped: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// TestContractAStoredMemberOfTwoLengthsAsInfoZIP: Info-ZIP tests each of
// those members with the same status and the same lines, and writes the
// same under -p; extracting, it ends with the same status, writes the same
// on both streams and leaves the same files. Quiet, its build for macOS
// names a damaged file by another path, and standard error is not
// compared.
func TestContractAStoredMemberOfTwoLengthsAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, tc := range storedSizes(t) {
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
					option == "-o" && strings.ReplaceAll(stderr, out, theirOut) != wantStderr {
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
