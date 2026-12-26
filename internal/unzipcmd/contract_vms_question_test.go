package unzipcmd_test

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// forVMS writes an archive of those members, where the central header of
// each of those numbered says the member needs that version and VMS to
// extract, and is the archive's name and the directory it is in.
func forVMS(t *testing.T, version uint16, members []placed, numbers ...int) (archive, dir string) {
	t.Helper()

	archive, dir = misplaced(t, "", members...)

	whole, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}

	header := 0
	for _, member := range members {
		header += 30 + len(member.name) + len(member.data)
	}

	for number, member := range members {
		if slices.Contains(numbers, number) {
			if !bytes.HasPrefix(whole[header:], []byte("PK\x01\x02")) {
				t.Fatalf("no header at %d", header)
			}

			binary.LittleEndian.PutUint16(whole[header+6:], version|vms)
		}

		header += 46 + len(member.name)
	}

	if err := os.WriteFile(archive, whole, 0o644); err != nil {
		t.Fatal(err)
	}

	return archive, dir
}

// question is what Info-ZIP asks before it writes a member that needs VMS.
func question(name string) string {
	return "\n" + name + ":  stored in VMS format.  Extract anyway? (y/n) "
}

// askedAbout is archives with members that need VMS to extract, and no
// later version than Info-ZIP can do: each with what is asked before a
// member is written, and the files extracting makes then.
func askedAbout() map[string]struct {
	version uint16
	members []placed
	numbers []int
	asked   string
	made    []string
} {
	second := func(member placed) []placed {
		return three(func(members []placed) { members[1] = member })
	}
	same := func([]placed) {}
	first := func(members []placed) { members[0].method = 99 }
	last := func(members []placed) { members[2].method = 99 }
	one := []int{1}

	return map[string]struct {
		version uint16
		members []placed
		numbers []int
		asked   string
		made    []string
	}{
		"the second":             {20, three(same), one, question("b"), []string{"a", "c"}},
		"no version":             {0, three(same), one, question("b"), []string{"a", "c"}},
		"4.2":                    {42, three(same), one, question("b"), []string{"a", "c"}},
		"every one":              {20, three(same), []int{0, 1, 2}, question("a") + question("b") + question("c"), nil},
		"the first and the last": {20, three(same), []int{0, 2}, question("a") + question("c"), []string{"b"}},
		"after a member skipped": {
			20, three(first), one, skippedLine("a") + question("b"), []string{"c"},
		},
		"before a member skipped": {
			20, three(last), one, question("b") + skippedLine("c"), []string{"a"},
		},
		"of a method with no decompressor": {
			20, second(placed{name: "b", data: "bbbb\n", method: 99}), one, question("b"), []string{"a", "c"},
		},
		"encrypted": {
			20, second(placed{name: "b", data: "123456789012bbbb\n", flags: 1}), one, question("b"), []string{"a", "c"},
		},
		"a directory": {
			20, second(placed{name: "d/", mode: 0o040755}), one, question("d/"), []string{"a", "c"},
		},
		"a link": {
			20, second(placed{name: "l", data: "a", mode: 0o120777}), one, question("l"), []string{"a", "c"},
		},
		"a name out of the directory": {
			20, second(placed{name: "../b", data: "bbbb\n"}), one, question("../b"), []string{"a", "c"},
		},
	}
}

// TestContractAMemberThatNeedsVMSIsAskedAbout: before it extracts a member
// whose central header says it needs VMS, or writes it under -p, Info-ZIP
// asks, and sets the member aside when nothing answers, status 81. This
// command writes the question and takes no answer. The question is written
// where a member is set aside, before any member is worked on, on standard
// error and however quiet the run; it comes before the member's method is
// looked at, and whatever the member is. Quiet drops the line of a member
// skipped for its method, and not the question.
func TestContractAMemberThatNeedsVMSIsAskedAbout(t *testing.T) {
	t.Parallel()

	for name, tc := range askedAbout() {
		for _, options := range [][]string{nil, {"-n"}, {"-q"}, {"-qq"}} {
			archive, dir := forVMS(t, tc.version, tc.members, tc.numbers...)
			out := filepath.Join(dir, "out")

			asked := tc.asked
			if slices.Contains(options, "-q") || slices.Contains(options, "-qq") {
				asked = strings.NewReplacer(skippedLine("a"), "", skippedLine("c"), "").Replace(asked)
			}

			status, _, stderr := run(t, append(slices.Clone(options), archive, "-d", out)...)
			if created := under(t, out); status != unzipcmd.ExitUnsupported || stderr != asked ||
				!slices.Equal(created, tc.made) {
				t.Errorf("%s, %q: exit %d\nstderr %q\ncreated %q", name, options, status, stderr, created)
			}
		}
	}
}

// TestContractAMemberThatNeedsVMSWhenNothingIsAsked: Info-ZIP asks nothing
// when it is told to replace files, by -o without -n, and when it tests.
// The member is then worked on like any other. Under -p it asks as it does
// when extracting, and the other members' data is written.
func TestContractAMemberThatNeedsVMSWhenNothingIsAsked(t *testing.T) {
	t.Parallel()

	archive, dir := forVMS(t, 20, three(func([]placed) {}), 1)
	caution := "caution:  both -n and -o specified; ignoring -o\n"

	for _, tc := range []struct {
		options []string
		status  int
		stdout  string
		stderr  string
	}{
		{[]string{"-p"}, unzipcmd.ExitUnsupported, "aaaa\ncccc\n", question("b")},
		{[]string{"-p", "-n"}, unzipcmd.ExitUnsupported, "aaaa\ncccc\n", question("b")},
		{[]string{"-p", "-o"}, unzipcmd.ExitOK, "aaaa\nbbbb\ncccc\n", ""},
		{[]string{"-p", "-o", "-n"}, unzipcmd.ExitUnsupported, "aaaa\ncccc\n", caution + question("b")},
		{[]string{"-tq"}, unzipcmd.ExitOK, "No errors detected in compressed data of " + archive + ".\n", ""},
	} {
		status, stdout, stderr := run(t, append(slices.Clone(tc.options), archive)...)
		if status != tc.status || stdout != tc.stdout || stderr != tc.stderr {
			t.Errorf("%q: exit %d\nstdout %q\nstderr %q", tc.options, status, stdout, stderr)
		}
	}

	for _, tc := range []struct {
		options []string
		status  int
		stderr  string
		made    []string
	}{
		{[]string{"-o"}, unzipcmd.ExitOK, "", []string{"a", "b", "c"}},
		{[]string{"-oq"}, unzipcmd.ExitOK, "", []string{"a", "b", "c"}},
		{[]string{"-o", "-n"}, unzipcmd.ExitUnsupported, caution + question("b"), []string{"a", "c"}},
	} {
		out := filepath.Join(dir, strings.Join(tc.options, ""))

		status, _, stderr := run(t, append(slices.Clone(tc.options), archive, "-d", out)...)
		if created := under(t, out); status != tc.status || stderr != tc.stderr || !slices.Equal(created, tc.made) {
			t.Errorf("%q: exit %d\nstderr %q\ncreated %q", tc.options, status, stderr, created)
		}
	}
}

// TestContractAMemberThatNeedsVMSInItsLocalHeaderAlone: the local header's
// version is not looked at, and nothing is asked.
func TestContractAMemberThatNeedsVMSInItsLocalHeaderAlone(t *testing.T) {
	t.Parallel()

	archive, dir, _ := needed{central: 20, local: 20 | vms}.archive(t)
	out := filepath.Join(dir, "out")

	status, _, stderr := run(t, archive, "-d", out)
	if created := under(t, out); status != unzipcmd.ExitOK || stderr != "" ||
		!slices.Equal(created, []string{"a", "b", "c"}) {
		t.Errorf("exit %d\nstderr %q\ncreated %q", status, stderr, created)
	}
}

// TestContractAMemberThatNeedsVMSBeforeADirectoryStops: what stops a
// central directory is said after the question of a member asked about on
// the way, as after the line of a member set aside. Info-ZIP says the same
// but for the header's number.
func TestContractAMemberThatNeedsVMSBeforeADirectoryStops(t *testing.T) {
	t.Parallel()

	archive, dir := forVMS(t, 20, []placed{
		{name: "a", data: "aaaa\n"},
		{name: "b", data: "bbbb\n"},
		{name: "c", data: "cccc\n"},
		{name: "d", data: "dddd\n"},
	}, 1)
	out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

	sound, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(archive, unsigned(3)(sound), 0o644); err != nil {
		t.Fatal(err)
	}

	wantStatus, wantStdout, wantStderr := theirs(t, archive, "-d", theirOut)

	// The header is numbered as it stands in the directory, where Info-ZIP
	// counts the members it works on: the one set aside is not one.
	wantStderr = strings.Replace(wantStderr, "(file #3)", "(file #4)", 1)

	status, stdout, stderr := run(t, archive, "-d", out)
	if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout || stderr != wantStderr {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
			status, stdout, stderr, wantStatus, wantStdout, wantStderr)
	}

	if want := question("b") + strings.ReplaceAll(noHeader, "COUNT", "4"); !strings.HasPrefix(stderr, want) {
		t.Errorf("stderr %q", stderr)
	}

	if created := under(t, out); !slices.Equal(created, []string{"a", "c"}) {
		t.Errorf("created %q", created)
	}
}

// TestContractAMemberThatNeedsVMSAsInfoZIP: Info-ZIP, with nothing to
// answer it, writes the same on both streams for each of those archives,
// ends with the same status and makes the same files, asking or not. A
// directory it makes when it asks nothing is left out: Apple's build says
// that in other words, which another test holds.
func TestContractAMemberThatNeedsVMSAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, tc := range askedAbout() {
		for _, options := range []string{"", "-n", "-q", "-qq", "-o -n", "-o", "-oq", "-p", "-p -n", "-p -o", "-t", "-tq"} {
			if name == "a directory" && (options == "-o" || options == "-oq") {
				continue
			}

			t.Run(name+" "+options, func(t *testing.T) {
				t.Parallel()

				archive, dir := forVMS(t, tc.version, tc.members, tc.numbers...)
				out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

				args := append(strings.Fields(options), archive)
				theirArgs := slices.Clone(args)

				extracting := !strings.Contains(options, "-p") && !strings.Contains(options, "-t")
				if extracting {
					args, theirArgs = append(args, "-d", out), append(theirArgs, "-d", theirOut)
				}

				wantStatus, wantStdout, wantStderr := theirs(t, theirArgs...)

				status, stdout, stderr := run(t, args...)
				if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout ||
					stderr != wantStderr {
					t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
						status, stdout, stderr, wantStatus, wantStdout, wantStderr)
				}

				if !extracting {
					return
				}

				if created, wantCreated := under(t, out), under(t, theirOut); !slices.Equal(created, wantCreated) {
					t.Errorf("created %q, Info-ZIP %q", created, wantCreated)
				}
			})
		}
	}
}
