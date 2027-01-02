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

// longExtra is the archive whose last header says its extra field is longer
// than what is left of the file.
func longExtra(sound []byte) []byte {
	changed := bytes.Clone(sound)
	headers := headersOf(changed)

	binary.LittleEndian.PutUint16(changed[headers[len(headers)-1]+30:], 4000)

	return changed
}

// trailed is the archive with its directory after its end record, in the
// record's comment, where the file ends some bytes into the extra field of
// the last header, or after all of it. The record gives the directory ten
// bytes, so that it is found at its offset as written.
func trailed(into int) func([]byte) []byte {
	return func(sound []byte) []byte {
		headers := headersOf(sound)
		last := headers[len(headers)-1]
		named := last + 46 + int(binary.LittleEndian.Uint16(sound[last+28:]))
		directory := sound[headers[0] : named+min(into, int(binary.LittleEndian.Uint16(sound[last+30:])))]

		record := bytes.Clone(sound[endOf(sound):])
		binary.LittleEndian.PutUint32(record[lengthField:], 10)
		binary.LittleEndian.PutUint32(record[offsetField:], uint32(headers[0]+len(record)))
		binary.LittleEndian.PutUint16(record[20:], uint16(len(directory)))

		return slices.Concat(sound[:headers[0]], record, directory)
	}
}

// unnamed is the archive the file ends in the extra field of the last
// header of, three bytes in, whose name there has a NUL for its second
// byte.
func unnamed(sound []byte) []byte {
	changed := trailed(3)(sound)
	changed[bytes.LastIndex(changed, []byte("b.txt"))+1] = 0

	return changed
}

// nameless is that archive with no name in its last header.
func nameless(sound []byte) []byte {
	changed := trailed(3)(sound)
	name := bytes.LastIndex(changed, []byte("b.txt"))
	record := endOf(changed)

	binary.LittleEndian.PutUint16(changed[name-46+28:], 0)
	binary.LittleEndian.PutUint16(changed[record+20:], uint16(len(changed)-len("b.txt")-record-22))

	return slices.Delete(changed, name, name+len("b.txt"))
}

// fieldless are archives of two members whose last header the file ends in
// the extra field of, with the status that earns: an error when the file
// has some of the field, be it one byte, in an archive as written and in
// one whose directory is the last of the file; the status of a file that
// ends too soon when it has none of it.
func fieldless() map[string]int {
	return map[string]int{
		"long": unzipcmd.ExitError,
		"some": unzipcmd.ExitError,
		"one":  unzipcmd.ExitError,
		"none": unzipcmd.ExitEnd,
	}
}

// unfielded writes those archives, one whose header's name has a NUL, one
// whose header has no name, and one with all of the field, in a directory:
// the sound archive's name and theirs.
func unfielded(t *testing.T, dir string) (sound string, changed map[string]string) {
	t.Helper()

	return written(t, dir, []displaced{
		{name: "long", change: longExtra},
		{name: "none", change: trailed(0)},
		{name: "some", change: trailed(3)},
		{name: "one", change: trailed(1)},
		{name: "nul", change: unnamed},
		{name: "nameless", change: nameless},
		{name: "all", change: trailed(1 << 16)},
	})
}

// TestContractAHeaderTheFileEndsInTheExtraFieldOf: a header the file ends
// in the extra field of has no member, and the members before it are
// worked on. Info-ZIP's line for it, with its name, is said before them
// when the archive is tested, on standard output, and when it is piped or
// extracted, on standard error; a listing ends before it and says nothing.
// The status is 2, and 51 when the file has nothing of the field. The
// name said ends at its first NUL, and a header with no name has none
// said.
func TestContractAHeaderTheFileEndsInTheExtraFieldOf(t *testing.T) {
	t.Parallel()

	const line = "b.txt:  bad extra field length (central)\n"

	dir := t.TempDir()
	sound, changed := unfielded(t, dir)
	tested := strings.SplitAfter(mustRun(t, "-t", sound), "\n")
	listed := strings.SplitAfter(mustRun(t, "-qql", sound), "\n")

	for name, want := range fieldless() {
		archive := changed[name]

		status, stdout, stderr := run(t, "-t", archive)
		if status != want || stderr != "" ||
			!strings.HasSuffix(stdout, line+tested[1]+"At least one error was detected in "+archive+".\n") {
			t.Errorf("%s: unzip -t: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-p", archive)
		if status != want || stdout != "alpha\n" || !strings.HasSuffix(stderr, line) {
			t.Errorf("%s: unzip -p: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-qql", archive)
		if status != want || stdout != listed[0] || strings.Contains(stderr, line) {
			t.Errorf("%s: unzip -qql: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		out := filepath.Join(dir, name+".out")

		status, _, stderr = run(t, "-q", "-d", out, archive)
		if status != want || !strings.HasSuffix(stderr, line) || readFile(t, filepath.Join(out, "a.txt")) != "alpha\n" {
			t.Errorf("%s: unzip -q -d: exit %d\nstderr %q", name, status, stderr)
		}

		if _, err := os.Lstat(filepath.Join(out, "b.txt")); err == nil {
			t.Errorf("%s: unzip -q -d: b.txt is extracted", name)
		}
	}

	status, stdout, stderr := run(t, "-p", changed["nul"])
	if status != unzipcmd.ExitError || stdout != "alpha\n" ||
		!strings.HasSuffix(stderr, "\nb:  bad extra field length (central)\n") {
		t.Errorf("nul: unzip -p: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	status, stdout, stderr = run(t, "-p", changed["nameless"])
	if status != unzipcmd.ExitError || stdout != "alpha\n" ||
		!strings.HasSuffix(stderr, "\n:  bad extra field length (central)\n") {
		t.Errorf("nameless: unzip -p: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	if status, stdout, _ := run(t, "-p", changed["all"]); status != unzipcmd.ExitEnd || stdout != "alpha\nbravo\n" {
		t.Errorf("all: unzip -p: exit %d\nstdout %q", status, stdout)
	}
}

// TestContractAHeaderTheFileEndsInTheExtraFieldOfAsInfoZIP: those archives
// are listed, tested, piped and extracted with Info-ZIP's status, standard
// output and standard error, but the one whose header has no name, where
// Info-ZIP says the name of the header before.
func TestContractAHeaderTheFileEndsInTheExtraFieldOfAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, changed := unfielded(t, dir)

	for name, archive := range changed {
		if name == "nameless" {
			continue
		}

		out := filepath.Join(dir, name+".out")

		for _, args := range [][]string{
			{"-l", archive},
			{"-ql", archive},
			{"-t", archive},
			{"-qt", archive},
			{"-p", archive},
			{"-o", "-d", out, archive},
		} {
			wantStatus, wantStdout, wantStderr := theirs(t, args...)

			status, stdout, stderr := run(t, args...)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					name, args[0], status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}
