package unzipcmd_test

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/inflate"
	"github.com/forkcloser/go-compress/internal/inflate/inflatetest"
	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// deflate64 is the method of Deflate64.
const deflate64 = 9

// enhanced is a member of that content, written by Deflate64 as a stream
// of those bytes.
func enhanced(name, content string, stream []byte) raw {
	header := stored(name, content)
	header.Method = deflate64

	return raw{header: header, data: string(stream)}
}

// enhancedMembers are members written by Deflate64, each in another way:
// text in the format's own codes; zeros in codes of their own, as matches
// longer than Deflate has; bytes that repeat further back than Deflate
// reaches, in several blocks of both kinds; bytes in stored blocks; and two
// blocks that are more than the format's and that Info-ZIP reads, one that
// declares 288 literal and length codes, one whose distance codes are less
// than a whole code.
func enhancedMembers() (members []raw, contents map[string]string) {
	source := rand.New(rand.NewPCG(1, 2))
	noise := make([]byte, inflatetest.Farthest)

	for at := range noise {
		noise[at] = byte(source.UintN(256))
	}

	contents = map[string]string{
		"text":   strings.Repeat("Deflate64, as Info-ZIP reads it.\n", 40),
		"zeros":  strings.Repeat("\x00", 300000),
		"far":    string(slices.Concat(noise, noise[:40000], []byte("and"), noise[100:30000])),
		"stored": string(noise[:64000]),
		"wide":   "aba",
		"less":   "ababa",
	}

	tokens := func(name string) []inflatetest.Token {
		return inflatetest.Tokens([]byte(contents[name]), inflatetest.Longest, inflatetest.Farthest)
	}

	var text, zeros, far, kept inflatetest.Stream

	text.Format, zeros.Format, far.Format = inflate.Deflate64, inflate.Deflate64, inflate.Deflate64

	text.Fixed(tokens("text"), true)
	zeros.Dynamic(tokens("zeros"), true)

	const each = 3000

	all := tokens("far")
	for at := 0; at < len(all); at += each {
		block, last := all[at:min(at+each, len(all))], at+each >= len(all)

		if at/each%2 == 0 {
			far.Dynamic(block, last)
		} else {
			far.Fixed(block, last)
		}
	}

	kept.Stored([]byte(contents["stored"][:60000]), false)
	kept.Stored([]byte(contents["stored"][60000:]), true)

	four := map[int]int{'a': 2, 'b': 2, 256: 2, 257: 2}
	wide := inflatetest.Declared(288, 2, four, map[int]int{0: 1, 1: 1}).Symbols('a', 'b', 'a', 256)
	less := inflatetest.Declared(258, 2, four, map[int]int{0: 2, 1: 12}).Symbols('a', 'b', 257).Back(1).Symbols(256)

	for name, stream := range map[string][]byte{
		"text": text.Bytes(), "zeros": zeros.Bytes(), "far": far.Bytes(), "stored": kept.Bytes(),
		"wide": wide.Bytes(), "less": less.Bytes(),
	} {
		members = append(members, enhanced(name, contents[name], stream))
	}

	slices.SortFunc(members, func(one, other raw) int { return strings.Compare(one.header.Name, other.header.Name) })

	return members, contents
}

// TestContractADeflate64Member: a member written by Deflate64 is read, as
// Info-ZIP reads it: tested, written by -p, and extracted as one that
// inflates, to the bytes it holds.
func TestContractADeflate64Member(t *testing.T) {
	t.Parallel()

	members, contents := enhancedMembers()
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
		t.Errorf("unzip -p: exit %d, %d bytes of %d\nstderr %q", status, len(stdout), len(piped), stderr)
	}

	out := filepath.Join(t.TempDir(), "out")

	status, stdout, stderr = run(t, archive, "-d", out)
	if status != unzipcmd.ExitOK || stderr != "" || strings.Count(stdout, "  inflating: "+out) != len(members) {
		t.Errorf("unzip -d: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	for name, content := range contents {
		if got := readFile(t, filepath.Join(out, name)); got != content {
			t.Errorf("%s holds %d bytes, not the %d written", name, len(got), len(content))
		}
	}
}

// TestContractADeflate64MemberAsInfoZIP: such members are listed, tested,
// written by -p and extracted with Info-ZIP's status, standard output and
// standard error, to the files it writes.
func TestContractADeflate64MemberAsInfoZIP(t *testing.T) {
	t.Parallel()

	members, contents := enhancedMembers()
	dir := resolved(t, t.TempDir())
	archive := buildRaw(t, filepath.Join(dir, "a.zip"), members...)

	for _, option := range []string{"-l", "-t", "-tq", "-p"} {
		wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

		status, stdout, stderr := run(t, option, archive)
		if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
			t.Errorf("unzip %s: exit %d, %d bytes\nstderr %q\nInfo-ZIP: exit %d, %d bytes\nstderr %q",
				option, status, len(stdout), stderr, wantStatus, len(wantStdout), wantStderr)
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
		if readFile(t, filepath.Join(theirOut, name)) != content {
			t.Errorf("Info-ZIP's %s is not the %d bytes written", name, len(content))
		}
	}
}

// unreadable64 are Deflate64 members whose data does not inflate, by what
// is wrong with it: no stream, one cut short, none at all, one whose
// stored blocks stop being blocks after 100000 bytes, one with the code
// after the last length code, and one with a distance that is no code of
// its block's; with what the member would hold.
func unreadable64() map[string]raw {
	text := unpacked(12000)

	whole := inflatetest.Stream{Format: inflate.Deflate64}

	whole.Dynamic(inflatetest.Tokens([]byte(text), inflatetest.Longest, inflatetest.Farthest), true)

	var past inflatetest.Stream

	past.Begin(1, true)
	past.Code(0xc6, 8)

	four := map[int]int{'a': 2, 'b': 2, 256: 2, 257: 2}
	stray := inflatetest.Declared(258, 2, four, map[int]int{1: 2}).Symbols('a', 'b', 257).Bits(3, 2).Symbols(256)

	return map[string]raw{
		"a code past the last":  enhanced("g", text, past.Bytes()),
		"a distance of no code": enhanced("g", text, stray.Bytes()),
		"no stream":             enhanced("g", text, []byte("\xff\xff\xff\xff")),
		"a stream cut short":    enhanced("g", text, whole.Bytes()[:len(whole.Bytes())/2]),
		"no data":               enhanced("g", text, nil),
		"blocks that stop":      enhanced("g", text, []byte(spoiledBlocks(text, 20000, 5))),
	}
}

// TestContractDeflate64DataThatDoesNotInflate: data of Deflate64 that does
// not inflate is what deflated data that does not is: Info-ZIP's words
// for it, status 2, and the windows of 65536 bytes that were whole.
func TestContractDeflate64DataThatDoesNotInflate(t *testing.T) {
	t.Parallel()

	text := unpacked(12000)

	for kind, member := range unreadable64() {
		archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), member)

		const window = 65536

		status, stdout, stderr := run(t, "-p", archive)
		if status != unzipcmd.ExitError || !strings.HasPrefix(text, stdout) || len(stdout)%window != 0 ||
			kind == "blocks that stop" && len(stdout) != window || stderr != "  error:  "+notInflating+" g\n" {
			t.Errorf("%s, unzip -p: exit %d, %d bytes\nstderr %q", kind, status, len(stdout), stderr)
		}

		status, stdout, _ = run(t, "-tq", archive)
		if want := "  error:  " + notInflating + " g\nAt least one error was detected in " + archive +
			".\n"; status != unzipcmd.ExitError || stdout != want {
			t.Errorf("%s, unzip -tq: exit %d\nstdout %q", kind, status, stdout)
		}
	}
}

// TestContractDeflate64DataThatDoesNotInflateAsInfoZIP: Info-ZIP tests
// such a member with the same status and the same lines, writes the same
// under -p, and extracting leaves the same file. What it writes on
// standard error when it extracts is not compared: the build macOS ships
// adds a line for the CRC.
func TestContractDeflate64DataThatDoesNotInflateAsInfoZIP(t *testing.T) {
	t.Parallel()

	for kind, member := range unreadable64() {
		dir := t.TempDir()
		archive := buildRaw(t, filepath.Join(dir, "a.zip"), member)

		for _, option := range []string{"-t", "-tq", "-tqq", "-p"} {
			wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

			status, stdout, stderr := run(t, option, archive)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s, unzip %s: exit %d, %d bytes\nstderr %q\nInfo-ZIP: exit %d, %d bytes\nstderr %q",
					kind, option, status, len(stdout), stderr, wantStatus, len(wantStdout), wantStderr)
			}
		}

		out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

		wantStatus, wantStdout, _ := theirs(t, "-o", archive, "-d", theirOut)

		status, stdout, _ := run(t, "-o", archive, "-d", out)
		if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout {
			t.Errorf("%s, unzip -o: exit %d\nstdout %q\nInfo-ZIP: exit %d\nstdout %q",
				kind, status, stdout, wantStatus, wantStdout)
		}

		left, want := readFile(t, filepath.Join(out, "g")), readFile(t, filepath.Join(theirOut, "g"))
		if left != want {
			t.Errorf("%s: the file left holds %d bytes, Info-ZIP's %d", kind, len(left), len(want))
		}
	}
}

// TestContractADeflate64MemberNamedByItsLocalHeaderAlone: the method a
// member is read by is its local header's, so one the central directory
// gives as deflated is read by Deflate64 when its local header says so.
func TestContractADeflate64MemberNamedByItsLocalHeaderAlone(t *testing.T) {
	t.Parallel()

	content := strings.Repeat("a", 1000)

	stream := inflatetest.Stream{Format: inflate.Deflate64}

	stream.Fixed(inflatetest.Tokens([]byte(content), inflatetest.Longest, inflatetest.Farthest), true)

	archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), enhanced("m", content, stream.Bytes()))

	// The method of the central header alone: the second place the archive
	// has the member's header in.
	changed := []byte(readFile(t, archive))
	central := bytes.LastIndex(changed, []byte("PK\x01\x02"))
	changed[central+10] = 8

	if err := os.WriteFile(archive, changed, 0o644); err != nil {
		t.Fatal(err)
	}

	wantStatus, wantStdout, _ := theirs(t, "-p", archive)

	status, stdout, stderr := run(t, "-p", archive)
	if status != unzipcmd.ExitOK || stdout != content || stderr != "" || wantStatus != status || wantStdout != stdout {
		t.Errorf("unzip -p: exit %d, %d bytes\nstderr %q\nInfo-ZIP: exit %d, %d bytes",
			status, len(stdout), stderr, wantStatus, len(wantStdout))
	}
}
