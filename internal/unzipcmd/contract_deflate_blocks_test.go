package unzipcmd_test

import (
	"archive/zip"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/inflate/inflatetest"
	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// deflatedAs is a member of that content, deflated as a stream of those
// bytes.
func deflatedAs(name, content string, stream []byte) raw {
	header := stored(name, content)
	header.Method = zip.Deflate

	return raw{header: header, data: string(stream)}
}

// beyondDeflate are deflated members of one block each that is more than
// Deflate, and that Info-ZIP reads: one that declares 31 distance codes,
// and one 32, the last of which no match is written in; one that declares
// 287 literal and length codes, and one 288; and two whose distance codes
// are less than a whole code, one code of two bits, and two codes of two
// and of twelve.
func beyondDeflate() (members []raw, contents map[string]string) {
	four := map[int]int{'a': 2, 'b': 2, 256: 2, 257: 2}
	seven := map[int]int{0: 3, 'a': 2, 'b': 3, 256: 3, 257: 3, 286: 3, 287: 3}
	two := map[int]int{0: 1, 1: 1}

	match := func(places int, backs map[int]int) []byte {
		return inflatetest.Declared(258, places, four, backs).Symbols('a', 'b', 257).Back(1).Symbols(256).Bytes()
	}

	plain := func(codes int, sizes map[int]int) []byte {
		return inflatetest.Declared(codes, 2, sizes, two).Symbols('a', 'b', 'a', 256).Bytes()
	}

	contents = map[string]string{}

	for name, stream := range map[string][]byte{
		"d31":  match(31, map[int]int{1: 1, 30: 1}),
		"d32":  match(32, map[int]int{1: 1, 31: 1}),
		"l287": plain(287, four),
		"l288": plain(288, seven),
		"less": match(2, map[int]int{0: 2, 1: 12}),
		"one":  match(3, map[int]int{1: 2}),
	} {
		contents[name] = "ababa"
		if strings.HasPrefix(name, "l2") {
			contents[name] = "aba"
		}

		members = append(members, deflatedAs(name, contents[name], stream))
	}

	slices.SortFunc(members, func(one, other raw) int { return strings.Compare(one.header.Name, other.header.Name) })

	return members, contents
}

// TestContractADeflatedBlockBeyondTheFormat: a deflated member whose block
// is more than Deflate in one of those ways is read, as Info-ZIP reads it:
// tested, written by -p, and extracted, to the bytes it holds.
func TestContractADeflatedBlockBeyondTheFormat(t *testing.T) {
	t.Parallel()

	members, contents := beyondDeflate()
	archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), members...)

	lines, piped := "", ""
	for _, member := range members {
		lines += "    testing: " + fmt.Sprintf("%-24s", member.header.Name) + " OK\n"
		piped += contents[member.header.Name]
	}

	status, stdout, stderr := run(t, "-t", archive)
	if want := "Archive:  " + archive + "\n" + lines + "No errors detected in compressed data of " + archive +
		".\n"; status != unzipcmd.ExitOK || stdout != want || stderr != "" {
		t.Errorf("unzip -t: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	status, stdout, stderr = run(t, "-p", archive)
	if status != unzipcmd.ExitOK || stdout != piped || stderr != "" {
		t.Errorf("unzip -p: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	out := filepath.Join(t.TempDir(), "out")

	status, stdout, stderr = run(t, archive, "-d", out)
	if status != unzipcmd.ExitOK || stderr != "" || strings.Count(stdout, "  inflating: "+out) != len(members) {
		t.Errorf("unzip -d: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	for name, content := range contents {
		if got := readFile(t, filepath.Join(out, name)); got != content {
			t.Errorf("%s holds %q, not %q", name, got, content)
		}
	}
}

// TestContractADeflatedBlockBeyondTheFormatAsInfoZIP: such members are
// tested, written by -p and extracted with Info-ZIP's status, standard
// output and standard error, to the files it writes.
func TestContractADeflatedBlockBeyondTheFormatAsInfoZIP(t *testing.T) {
	t.Parallel()

	members, contents := beyondDeflate()
	dir := resolved(t, t.TempDir())
	archive := buildRaw(t, filepath.Join(dir, "a.zip"), members...)

	for _, option := range []string{"-t", "-tq", "-p"} {
		wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

		status, stdout, stderr := run(t, option, archive)
		if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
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

	for name, content := range contents {
		if got := readFile(t, filepath.Join(theirOut, name)); got != content {
			t.Errorf("Info-ZIP's %s holds %q, not %q", name, got, content)
		}
	}
}

// TestContractADeflatedMatchInACodeDeflateHasNot: a deflated member with a
// match written in one of the two distance codes Deflate64 alone has does
// not inflate, to Info-ZIP either: its block may declare them, and no
// more.
func TestContractADeflatedMatchInACodeDeflateHasNot(t *testing.T) {
	t.Parallel()

	four := map[int]int{'a': 2, 'b': 2, 256: 2, 257: 2}

	for _, place := range []int{30, 31} {
		stream := inflatetest.Declared(258, 32, four, map[int]int{1: 1, place: 1}).
			Symbols('a', 'b', 257).Back(place).Bits(0, 14).Symbols(256).Bytes()
		archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), deflatedAs("g", "ababa", stream))

		for _, option := range []string{"-t", "-tq", "-p"} {
			wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

			status, stdout, stderr := run(t, option, archive)
			if status != unzipcmd.ExitError || !strings.Contains(stdout+stderr, "  error:  "+notInflating) ||
				status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("code %d, unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					place, option, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}
