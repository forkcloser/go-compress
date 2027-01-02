package unzipcmd_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// needed is an archive of three members, a, another and c, where the
// second says it needs a version of the format to extract: in its central
// header and in its local one, each two bytes, ten times the version and
// the system needed. said is Info-ZIP's reason to skip that member, and
// nothing for one it works on. asks is a member Info-ZIP asks about before
// it writes it, unless it is told to replace files.
type needed struct {
	central, local uint16
	second         placed
	said           string
	asks           bool
}

// vms is the system byte of a version needed, for VMS.
const vms = 2 << 8

// versionsNeeded is such archives, by what their second member needs.
func versionsNeeded() map[string]needed {
	both := func(version uint16, said string) needed {
		return needed{central: version, local: version, said: said}
	}
	later := func(member placed) needed {
		return needed{central: 63, local: 63, second: member, said: "need PK compat. v6.3 (can do v4.5)"}
	}
	asked := func(version uint16) needed {
		return needed{central: version, local: version, asks: true}
	}

	return map[string]needed{
		"no version": both(0, ""),
		"1.0":        both(10, ""),
		"2.0":        both(20, ""),
		"4.5":        both(45, ""),
		"4.6":        both(46, "need PK compat. v4.6 (can do v4.5)"),
		"5.1":        both(51, "need PK compat. v5.1 (can do v4.5)"),
		"6.3":        both(63, "need PK compat. v6.3 (can do v4.5)"),
		"10.0":       both(100, "need PK compat. v10.0 (can do v4.5)"),
		"25.5":       both(255, "need PK compat. v25.5 (can do v4.5)"),

		"6.3 in the central header alone": {central: 63, local: 20, said: "need PK compat. v6.3 (can do v4.5)"},
		"6.3 in the local header alone":   {central: 20, local: 63},

		"4.5 and system 1":   both(45|1<<8, ""),
		"4.6 and system 1":   both(46|1<<8, "need PK compat. v4.6 (can do v4.5)"),
		"4.6 and system 3":   both(46|3<<8, "need PK compat. v4.6 (can do v4.5)"),
		"4.6 and system 255": both(46|255<<8, "need PK compat. v4.6 (can do v4.5)"),

		"2.0 and VMS": asked(20 | vms),
		"4.2 and VMS": asked(42 | vms),
		"4.3 and VMS": both(43|vms, "need VMS compat. v4.3 (can do v4.2)"),
		"4.5 and VMS": both(45|vms, "need VMS compat. v4.5 (can do v4.2)"),
		"6.3 and VMS": both(63|vms, "need VMS compat. v6.3 (can do v4.2)"),

		"4.3 and VMS in the central header alone": {
			central: 43 | vms, local: 20, said: "need VMS compat. v4.3 (can do v4.2)",
		},
		"6.3 and VMS in the local header alone": {central: 20, local: 63 | vms},

		"a method with no decompressor": later(placed{name: "b", data: "bbbb\n", method: 12}),
		"an encrypted member":           later(placed{name: "b", data: "123456789012bbbb\n", flags: 1}),
		"a directory":                   later(placed{name: "d/", mode: 0o040755}),
		"a name out of the directory":   later(placed{name: "../b", data: "bbbb\n"}),
	}
}

// archive writes the archive, and is its name, the directory it is in and
// the name of its second member.
func (n needed) archive(t *testing.T) (archive, dir, second string) {
	t.Helper()

	members := three(func(members []placed) {
		if n.second.name != "" {
			members[1] = n.second
		}
	})
	archive, dir = misplaced(t, "", members...)

	whole, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}

	local := 30 + len(members[0].name) + len(members[0].data)

	central := 46 + len(members[0].name)
	for _, member := range members {
		central += 30 + len(member.name) + len(member.data)
	}

	if !bytes.HasPrefix(whole[local:], []byte("PK\x03\x04")) ||
		!bytes.HasPrefix(whole[central:], []byte("PK\x01\x02")) {
		t.Fatalf("no header at %d or at %d", local, central)
	}

	binary.LittleEndian.PutUint16(whole[local+4:], n.local)
	binary.LittleEndian.PutUint16(whole[central+6:], n.central)

	if err := os.WriteFile(archive, whole, 0o644); err != nil {
		t.Fatal(err)
	}

	return archive, dir, members[1].name
}

// TestContractAMemberThatNeedsALaterVersion: a member whose central header
// says it needs a later version of the format to extract than 4.5 is
// skipped in Info-ZIP's line for it, before the other members, and counted
// among those skipped, status 81; so is one that needs VMS and a later
// version than 4.2. The local header's version is not looked at. The
// member is skipped for its version before its method, whatever it is and
// whatever its name, and with no word of a password.
func TestContractAMemberThatNeedsALaterVersion(t *testing.T) {
	t.Parallel()

	for name, tc := range versionsNeeded() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			archive, dir, second := tc.archive(t)
			out := filepath.Join(dir, "out")

			line := fmt.Sprintf("   skipping: %-22s  %s\n", second, tc.said)
			tested := line + testedLine("a") + testedLine("c") + "No errors detected in " + archive +
				" for the 2 files tested.\n1 file skipped because of unsupported compression or encoding.\n"
			wantStatus, made := unzipcmd.ExitUnsupported, []string{"a", "c"}

			if tc.said == "" {
				line, wantStatus, made = "", unzipcmd.ExitOK, []string{"a", "b", "c"}
				tested = testedLine("a") + testedLine("b") + testedLine("c") +
					"No errors detected in compressed data of " + archive + ".\n"
			}

			status, stdout, stderr := run(t, "-t", archive)
			if status != wantStatus || stdout != "Archive:  "+archive+"\n"+tested || stderr != "" {
				t.Errorf("-t: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
			}

			status, _, stderr = run(t, "-o", archive, "-d", out)
			if created := under(t, out); status != wantStatus || stderr != line || !slices.Equal(created, made) {
				t.Errorf("-o: exit %d\nstderr %q\ncreated %q", status, stderr, created)
			}
		})
	}
}

// TestContractAMemberThatNeedsALaterVersionQuietly: the line is dropped
// where the one for a method is, by -q with -t and when extracting, and
// under -p, which writes the other members' data.
func TestContractAMemberThatNeedsALaterVersionQuietly(t *testing.T) {
	t.Parallel()

	archive, dir, _ := versionsNeeded()["6.3"].archive(t)
	summary := "No errors detected in " + archive + " for the 2 files tested.\n" +
		"1 file skipped because of unsupported compression or encoding.\n"

	for _, tc := range []struct {
		args   []string
		stdout string
	}{
		{[]string{"-tq", archive}, summary},
		{[]string{"-tqq", archive}, ""},
		{[]string{"-oq", archive, "-d", filepath.Join(dir, "out")}, ""},
		{[]string{"-p", archive}, "aaaa\ncccc\n"},
	} {
		status, stdout, stderr := run(t, tc.args...)
		if status != unzipcmd.ExitUnsupported || stdout != tc.stdout || stderr != "" {
			t.Errorf("%s: exit %d\nstdout %q\nstderr %q", tc.args[0], status, stdout, stderr)
		}
	}
}

// TestContractAMemberThatNeedsALaterVersionBeforeADirectoryStops: what
// stops a central directory is said after the line of a member set aside
// for its version on the way, as after one set aside for its method.
// Info-ZIP says the same but for the header's number.
func TestContractAMemberThatNeedsALaterVersionBeforeADirectoryStops(t *testing.T) {
	t.Parallel()

	archive, _ := misplaced(t, "",
		placed{name: "a", data: "aaaa\n"}, placed{name: "b", data: "bbbb\n"},
		placed{name: "c", data: "cccc\n"}, placed{name: "d", data: "dddd\n"})

	sound, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}

	// The second of four headers of 47 bytes, after four members of 36.
	const second = 4*36 + 47
	if !bytes.HasPrefix(sound[second:], []byte("PK\x01\x02")) {
		t.Fatalf("no header at %d", second)
	}

	binary.LittleEndian.PutUint16(sound[second+6:], 63)

	if err := os.WriteFile(archive, unsigned(3)(sound), 0o644); err != nil {
		t.Fatal(err)
	}

	wantStatus, wantStdout, wantStderr := theirs(t, "-t", archive)

	// The header is numbered as it stands in the directory, where Info-ZIP
	// counts the members it works on: the one set aside is not one.
	wantStdout = strings.Replace(wantStdout, "(file #3)", "(file #4)", 1)

	status, stdout, stderr := run(t, "-t", archive)
	if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
			status, stdout, stderr, wantStatus, wantStdout, wantStderr)
	}

	want := "Archive:  " + archive + "\n" +
		"   skipping: b                       need PK compat. v6.3 (can do v4.5)\n" +
		strings.ReplaceAll(noHeader, "COUNT", "4") + testedLine("a") + testedLine("c")
	if !strings.HasPrefix(stdout, want) {
		t.Errorf("stdout %q", stdout)
	}
}

// TestContractAMemberThatNeedsALaterVersionAsInfoZIP: Info-ZIP tests each
// of those archives with the same status and the same lines, writes the
// same under -p, and extracts the same files with the same status and the
// same lines. A member that needs VMS and no later version is left out
// under -p: Info-ZIP asks whether to write it.
func TestContractAMemberThatNeedsALaterVersionAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, tc := range versionsNeeded() {
		for _, option := range []string{"-t", "-tq", "-tqq", "-p", "-o", "-oq"} {
			if tc.asks && option == "-p" {
				continue
			}

			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				archive, dir, _ := tc.archive(t)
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
