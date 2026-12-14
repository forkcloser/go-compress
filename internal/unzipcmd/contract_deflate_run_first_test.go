package unzipcmd_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/inflate"
	"github.com/forkcloser/go-compress/internal/inflate/inflatetest"
	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// runFirst are members of both methods whose blocks, one or two, carry
// code lengths that begin with runs of the length before, where none is:
// three of them, and the 32 no byte of the content has a code in. No
// writer of the format writes such a block, and Info-ZIP reads it.
func runFirst() (members []raw, content string) {
	content = strings.Repeat("a run of the length before the first one; ", 30)

	for _, lead := range []int{3, ' '} {
		for blocks := 1; blocks <= 2; blocks++ {
			for method, format := range map[string]inflate.Format{"d": inflate.Deflate, "e": inflate.Deflate64} {
				stream := inflatetest.Stream{Format: format, Lead: lead}
				tokens := inflatetest.Tokens([]byte(content), inflatetest.DeflateLongest, inflatetest.DeflateFarthest)

				//nolint:nilaway // no tokens at all are halved as any are
				half, rest := tokens[:len(tokens)/2], tokens[len(tokens)/2:]

				if blocks == 1 {
					stream.Dynamic(tokens, true)
				} else {
					stream.Dynamic(half, false)
					stream.Dynamic(rest, true)
				}

				name := fmt.Sprintf("%s%d-%d", method, lead, blocks)
				if format == inflate.Deflate {
					members = append(members, deflatedAs(name, content, stream.Bytes()))
				} else {
					members = append(members, enhanced(name, content, stream.Bytes()))
				}
			}
		}
	}

	return members, content
}

// TestContractCodeLengthsThatBeginWithARun: a member whose code lengths
// begin with a run of the length before is read, those lengths being of
// no code: tested, written by -p, and extracted, to the bytes it holds.
func TestContractCodeLengthsThatBeginWithARun(t *testing.T) {
	t.Parallel()

	members, content := runFirst()

	for _, member := range members {
		name := member.header.Name
		archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), member)

		status, stdout, stderr := run(t, "-t", archive)
		if want := "Archive:  " + archive + "\n    testing: " + fmt.Sprintf("%-24s", name) +
			" OK\nNo errors detected in compressed data of " + archive + ".\n"; status != unzipcmd.ExitOK ||
			stdout != want || stderr != "" {
			t.Errorf("%s, unzip -t: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-p", archive)
		if status != unzipcmd.ExitOK || stdout != content || stderr != "" {
			t.Errorf("%s, unzip -p: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		out := filepath.Join(t.TempDir(), "out")

		status, _, stderr = run(t, archive, "-d", out)
		if got := readFile(t, filepath.Join(out, name)); status != unzipcmd.ExitOK || stderr != "" || got != content {
			t.Errorf("%s, unzip -d: exit %d\nstderr %q\nthe file holds %q", name, status, stderr, got)
		}
	}
}

// TestContractCodeLengthsThatBeginWithARunAsInfoZIP: such members are
// tested, written by -p and extracted with Info-ZIP's status, standard
// output and standard error, to the files it writes.
func TestContractCodeLengthsThatBeginWithARunAsInfoZIP(t *testing.T) {
	t.Parallel()

	members, content := runFirst()
	dir := resolved(t, t.TempDir())
	archive := buildRaw(t, filepath.Join(dir, "a.zip"), members...)

	for _, option := range []string{"-t", "-tq", "-p"} {
		wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

		status, stdout, stderr := run(t, option, archive)
		if status != unzipcmd.ExitOK || status != wantStatus || stdout != wantStdout || stderr != wantStderr {
			t.Errorf("unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				option, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}
	}

	out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

	wantStatus, wantStdout, wantStderr := theirs(t, archive, "-d", theirOut)

	status, stdout, stderr := run(t, archive, "-d", out)
	if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout || stderr != wantStderr {
		t.Errorf("unzip -d: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
			status, stdout, stderr, wantStatus, wantStdout, wantStderr)
	}

	for _, member := range members {
		if got := readFile(t, filepath.Join(theirOut, member.header.Name)); got != content {
			t.Errorf("Info-ZIP's %s holds %q", member.header.Name, got)
		}
	}
}
