package unzipcmd_test

import (
	"archive/zip"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/inflate/inflatetest"
	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// incompleteNote is what Info-ZIP writes, where it is not quiet, before
// its words for data whose block has literal and length codes that are
// less than a whole code.
const incompleteNote = "(incomplete l-tree)  "

// alone is a block whose 258 code lengths come in a first alphabet of one
// code, for a length of that many bits: each length written as the bit
// that is the code, or as the other.
func alone(size int, bit uint64) []byte {
	stream := inflatetest.Alone(size)

	for range 258 {
		stream.Bits(bit, 1)
	}

	// What Info-ZIP reads past the lengths before it looks at them.
	stream.Bits(0, 64)

	return stream.Bytes()
}

// lacking are members "g" of both methods whose one block has such codes,
// by what they are: none at all, three codes of two bits, the same of 288
// declared, and none at all or 257 of nine bits where the lengths come in
// a first alphabet of one code.
func lacking() map[string]raw {
	two := map[int]int{0: 1, 1: 1}
	three := map[int]int{'a': 2, 'b': 2, 256: 2}

	members := map[string]raw{}

	for kind, stream := range map[string][]byte{
		"no code at all":           inflatetest.Declared(257, 2, nil, two).Bytes(),
		"three codes of two bits":  inflatetest.Declared(257, 2, three, two).Symbols('a', 'b', 'a', 256).Bytes(),
		"as many, of 288 declared": inflatetest.Declared(288, 2, three, two).Symbols('a', 'b', 'a', 256).Bytes(),
		"none, by one first code":  alone(0, 0),
		"nine bits each, by one":   alone(9, 0),
	} {
		members[kind+", deflated"] = deflatedAs("g", "aba", stream)
		members[kind+", by Deflate64"] = enhanced("g", "aba", stream)
	}

	return members
}

// TestContractTheNoteOfAnIncompleteCode: such a member does not inflate,
// and where the member's line is written Info-ZIP's note ends it, before
// the words: under -t and when extracting, and not when quiet, nor under
// -p.
func TestContractTheNoteOfAnIncompleteCode(t *testing.T) {
	t.Parallel()

	for kind, member := range lacking() {
		archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), member)
		words := "  error:  " + notInflating
		ending := "At least one error was detected in " + archive + ".\n"

		status, stdout, stderr := run(t, "-t", archive)
		if want := "Archive:  " + archive + "\n    testing: g                       " + incompleteNote + "\n" +
			words + "\n" + ending; status != unzipcmd.ExitError || stdout != want || stderr != "" {
			t.Errorf("%s, unzip -t: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-tq", archive)
		if status != unzipcmd.ExitError || stdout != words+" g\n"+ending || stderr != "" {
			t.Errorf("%s, unzip -tq: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-p", archive)
		if status != unzipcmd.ExitError || stdout != "" || stderr != words+" g\n" {
			t.Errorf("%s, unzip -p: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}

		out := filepath.Join(t.TempDir(), "out")

		status, stdout, stderr = run(t, archive, "-d", out)
		if status != unzipcmd.ExitError || !strings.HasSuffix(stdout, "  inflating: "+filepath.Join(out, "g")+"  ") ||
			stderr != incompleteNote+"\n"+words+"\n" {
			t.Errorf("%s, unzip -d: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-q", "-o", archive, "-d", out)
		if status != unzipcmd.ExitError || stdout != "" || stderr != words+" "+filepath.Join(out, "g")+"\n" {
			t.Errorf("%s, unzip -q: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}
	}
}

// TestContractTheNoteOfAnIncompleteCodeAsInfoZIP: Info-ZIP tests such a
// member and writes it under -p with the same status, standard output and
// standard error, and extracts it with the same status and standard
// output. What it writes on standard error then begins with the same: the
// build macOS ships adds a line for the CRC.
func TestContractTheNoteOfAnIncompleteCodeAsInfoZIP(t *testing.T) {
	t.Parallel()

	for kind, member := range lacking() {
		dir := resolved(t, t.TempDir())
		archive := buildRaw(t, filepath.Join(dir, "a.zip"), member)

		for _, option := range []string{"-t", "-tq", "-tqq", "-p"} {
			wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

			status, stdout, stderr := run(t, option, archive)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s, unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					kind, option, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}

		for _, quiet := range []string{"-o", "-qo"} {
			out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

			wantStatus, wantStdout, wantStderr := theirs(t, quiet, archive, "-d", theirOut)
			wantStderr = strings.ReplaceAll(wantStderr, theirOut, out)

			status, stdout, stderr := run(t, quiet, archive, "-d", out)
			if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout ||
				!strings.HasPrefix(wantStderr, stderr) {
				t.Errorf("%s, unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					kind, quiet, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}

// TestContractTheNoteOfAnIncompleteCodeInALink: a symbolic link whose
// target is such data gets the note too, before the words and the warning
// that no link was made, as with Info-ZIP.
func TestContractTheNoteOfAnIncompleteCodeInALink(t *testing.T) {
	t.Parallel()

	three := map[int]int{'a': 2, 'b': 2, 256: 2}
	stream := inflatetest.Declared(257, 2, three, map[int]int{0: 1, 1: 1}).Symbols('a', 'b', 'a', 256).Bytes()

	header := linked("l", "aba")
	header.Method = zip.Deflate

	dir := resolved(t, t.TempDir())
	archive := buildRaw(t, filepath.Join(dir, "a.zip"), raw{header: header, data: string(stream)})
	out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

	wantStatus, wantStdout, wantStderr := theirs(t, archive, "-d", theirOut)

	status, stdout, stderr := run(t, archive, "-d", out)
	if want := incompleteNote + "\n  error:  " + notInflating + "\nwarning:  symbolic link (" +
		filepath.Join(out, "l") + ") failed\n"; status != unzipcmd.ExitError || stderr != want ||
		status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout ||
		!strings.HasPrefix(strings.ReplaceAll(wantStderr, theirOut, out), stderr) {
		t.Errorf("unzip -d: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
			status, stdout, stderr, wantStatus, wantStdout, wantStderr)
	}
}

// TestContractNoNoteForOtherDataThatDoesNotInflate: the note is for those
// codes alone. Too many of them, one code of one bit with a bit after it
// that is none, and distance codes that are too many get the words without
// it, as with Info-ZIP.
func TestContractNoNoteForOtherDataThatDoesNotInflate(t *testing.T) {
	t.Parallel()

	two := map[int]int{0: 1, 1: 1}
	four := map[int]int{'a': 2, 'b': 2, 256: 2, 257: 2}

	for kind, stream := range map[string][]byte{
		"too many codes": inflatetest.Declared(257, 2, map[int]int{'a': 1, 'b': 1, 256: 1}, two).Bytes(),
		"one code of one bit, and a bit that is none": inflatetest.Declared(257, 2, map[int]int{'a': 1}, two).
			Symbols('a').Bits(1, 1).Bytes(),
		"too many distance codes":         inflatetest.Declared(258, 3, four, map[int]int{0: 1, 1: 1, 2: 1}).Bytes(),
		"one bit each, by one first code": alone(1, 0),
	} {
		for _, member := range []raw{deflatedAs("g", "aba", stream), enhanced("g", "aba", stream)} {
			archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), member)

			wantStatus, wantStdout, wantStderr := theirs(t, "-t", archive)

			status, stdout, stderr := run(t, "-t", archive)
			if status != unzipcmd.ExitError || strings.Contains(stdout, "incomplete") ||
				!strings.Contains(stdout, "    testing: g                       \n  error:  "+notInflating+"\n") ||
				status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s, method %d: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					kind, member.header.Method, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}

// TestContractNoNoteForALengthInNoCode: a block whose code lengths are
// written in the bit that is no code of a first alphabet of one code does
// not inflate, and gets no note. Info-ZIP reads that bit as the one code,
// and so comes to the note of the lengths it then has: the status and the
// words are the same.
func TestContractNoNoteForALengthInNoCode(t *testing.T) {
	t.Parallel()

	for size, stream := range map[int][]byte{0: alone(0, 1), 9: alone(9, 1)} {
		for _, member := range []raw{deflatedAs("g", "aba", stream), enhanced("g", "aba", stream)} {
			archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), member)

			status, stdout, stderr := run(t, "-t", archive)
			if want := "Archive:  " + archive + "\n    testing: g                       \n  error:  " + notInflating +
				"\nAt least one error was detected in " + archive + ".\n"; status != unzipcmd.ExitError ||
				stdout != want || stderr != "" {
				t.Errorf("lengths of %d, method %d: exit %d\nstdout %q\nstderr %q",
					size, member.header.Method, status, stdout, stderr)
			}
		}
	}
}
