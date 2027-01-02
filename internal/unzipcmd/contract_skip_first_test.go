package unzipcmd_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// skippedLine is Info-ZIP's line for a member skipped for method 99.
func skippedLine(name string) string {
	return fmt.Sprintf("   skipping: %-22s  unsupported compression method 99\n", name)
}

// testedLine is its line for a member tested and found sound.
func testedLine(name string) string {
	return fmt.Sprintf("    testing: %-22s   OK\n", name)
}

// setAside is archives with members skipped for their method, by where and
// what those are: each with what -t writes before its summary, the status
// that ends with, and what extracting makes.
func setAside() map[string]struct {
	members []placed
	tested  string
	status  int
	made    []string
} {
	const unsupported = unzipcmd.ExitUnsupported

	odd := func(numbers ...int) func([]placed) {
		return func(members []placed) {
			for _, number := range numbers {
				members[number].method = 99
			}
		}
	}
	second := func(member placed) []placed {
		return three(func(members []placed) { members[1] = member })
	}
	rest := testedLine("a") + testedLine("c")

	return map[string]struct {
		members []placed
		tested  string
		status  int
		made    []string
	}{
		"the second": {three(odd(1)), skippedLine("b") + rest, unsupported, []string{"a", "c"}},
		"the first and the last": {
			three(odd(0, 2)), skippedLine("a") + skippedLine("c") + testedLine("b"), unsupported, []string{"b"},
		},
		"the last": {
			three(odd(2)), skippedLine("c") + testedLine("a") + testedLine("b"), unsupported, []string{"a", "b"},
		},
		"every one": {
			three(odd(0, 1, 2)), skippedLine("a") + skippedLine("b") + skippedLine("c"), unsupported, []string{},
		},
		"a directory": {
			second(placed{name: "d/", mode: 0o040755, method: 99}),
			skippedLine("d/") + rest, unsupported,
			[]string{"a", "c"},
		},
		"a link": {
			second(placed{name: "l", data: "a", mode: 0o120777, method: 99}),
			skippedLine("l") + rest, unsupported,
			[]string{"a", "c"},
		},
		"an absolute name": {
			second(placed{name: "/b", data: "bbbb\n", method: 99}),
			skippedLine("/b") + rest, unsupported,
			[]string{"a", "c"},
		},
		"a name that goes up": {
			second(placed{name: "../b", data: "bbbb\n", method: 99}),
			skippedLine("../b") + rest, unsupported,
			[]string{"a", "c"},
		},
		"an encrypted member": {
			second(placed{name: "b", data: "twelve bytesbbbb\n", method: 99, flags: 1}),
			skippedLine("b") + rest, unsupported,
			[]string{"a", "c"},
		},
		"after an encrypted member": {
			three(func(members []placed) {
				members[1] = placed{name: "b", data: "twelve bytesbbbb\n", flags: 1}
				members[2].method = 99
			}),
			skippedLine("c") + testedLine("a") + twoLengthsOf("b", "17", "5") +
				"   skipping: b                       unable to get password\n",
			unzipcmd.ExitPassword,
			[]string{"a"},
		},
		"before a member whose local header does not read": {
			three(func(members []placed) { members[0].signature, members[2].method = otherSignature, 99 }),
			skippedLine("c") + notAt(1, noSignature, 0) + testedLine("b"), unzipcmd.ExitError,
			[]string{"b"},
		},
	}
}

// twoLengthsOf is Info-ZIP's two lines for a stored member of that name
// whose local header gives those two lengths.
func twoLengthsOf(name, plain, held string) string {
	return strings.Replace(twoLengths(plain, held), "m:", name+":", 1)
}

// TestContractAMemberSkippedForItsMethodIsSetAsideFirst: a member skipped
// for its method is skipped before the other members are worked on, as
// Info-ZIP sets it aside when it reads the headers: its line comes before
// theirs, wherever it is in the archive. It is skipped by its header
// alone: a directory is not made, a name is not warned of, and one that is
// encrypted too is not said to want a password.
func TestContractAMemberSkippedForItsMethodIsSetAsideFirst(t *testing.T) {
	t.Parallel()

	for name, tc := range setAside() {
		archive, dir := misplaced(t, "", tc.members...)

		status, stdout, stderr := run(t, "-t", archive)
		if !strings.HasPrefix(stdout, "Archive:  "+archive+"\n"+tc.tested) || status != tc.status || stderr != "" {
			t.Errorf("%s, -t: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		// What -t writes before the first member it tests is what
		// extracting writes first, on standard error.
		out := filepath.Join(dir, "out")
		skips, _, _ := strings.Cut(tc.tested, "    testing:")

		status, stdout, stderr = run(t, "-o", archive, "-d", out)
		if status != tc.status || !strings.HasPrefix(stderr, skips) || strings.Contains(stderr+stdout, "warning") {
			t.Errorf("%s, -o: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		if created := under(t, out); !slices.Equal(created, tc.made) {
			t.Errorf("%s, -o: created %q", name, created)
		}
	}
}

// TestContractMembersAreSetAsideByBlock: Info-ZIP reads headers until it
// has 16384 members to work on, then works on those, and goes on: a member
// skipped for its method comes before the others whose headers are read
// with its own, and after those of the block before.
func TestContractMembersAreSetAsideByBlock(t *testing.T) {
	t.Parallel()

	members := make([]placed, 0, 16388)
	members = append(members, placed{name: "first", method: 99})

	for number := range 16384 {
		members = append(members, placed{name: fmt.Sprintf("m%05d", number)})
	}

	members = append(members,
		placed{name: "next", method: 99}, placed{name: "one"}, placed{name: "last", method: 99})

	archive, _ := misplaced(t, "", members...)

	wantStatus, wantStdout, _ := theirs(t, "-t", archive)

	status, stdout, _ := run(t, "-t", archive)
	if status != wantStatus || stdout != wantStdout {
		t.Errorf("exit %d, Info-ZIP %d; standard output is Info-ZIP's: %t", status, wantStatus, stdout == wantStdout)
	}

	begins := "Archive:  " + archive + "\n" + skippedLine("first") + testedLine("m00000")
	ends := testedLine("m16383") + skippedLine("next") + skippedLine("last") + testedLine("one")

	if !strings.HasPrefix(stdout, begins) || !strings.Contains(stdout, ends) {
		t.Errorf("the lines are not in the blocks' order: %q ... %q",
			stdout[:min(len(stdout), 200)], stdout[max(len(stdout)-400, 0):])
	}
}

// TestContractMembersAreSetAsideBeforeADirectoryStops: what stops a central
// directory is said where Info-ZIP reads the header that stops it, after
// the members it has set aside on the way and before the others. Info-ZIP
// says the same but for the header's number.
func TestContractMembersAreSetAsideBeforeADirectoryStops(t *testing.T) {
	t.Parallel()

	archive, _ := misplaced(t, "",
		placed{name: "a", data: "aaaa\n"}, placed{name: "b", data: "bbbb\n", method: 99},
		placed{name: "c", data: "cccc\n"}, placed{name: "d", data: "dddd\n"})

	sound, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}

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

	stopped := strings.ReplaceAll(noHeader, "COUNT", "4")

	want := "Archive:  " + archive + "\n" + skippedLine("b") + stopped + testedLine("a") + testedLine("c")
	if !strings.HasPrefix(stdout, want) {
		t.Errorf("stdout %q", stdout)
	}
}

// TestContractMembersSetAsideAsInfoZIP: Info-ZIP tests each of those
// archives with the same status and the same lines, writes the same under
// -p, and extracts the same files with the same status and the same lines.
func TestContractMembersSetAsideAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, tc := range setAside() {
		for _, option := range []string{"-t", "-tq", "-tqq", "-p", "-o", "-oq"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				archive, dir := misplaced(t, "", tc.members...)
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
