package xzcmd_test

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/filecodec"
	"github.com/forkcloser/go-compress/internal/reference"
)

// noStreams are inputs that are no xz stream, each by what is wrong
// with it.
func noStreams(t *testing.T) map[string]string {
	t.Helper()

	sound := mustRun(t, "xz", []byte(payload))

	return map[string]string{
		"words":                 "this is no stream at all, only words\n",
		"nothing":               "",
		"a header cut short":    sound[:8],
		"the magic, then words": sound[:6] + "and words where the rest of a header is\n",
	}
}

// cutStream is a stream of bytes that do not compress, cut at its half:
// a decoder gives the first of them before it meets the end.
func cutStream(t *testing.T) string {
	t.Helper()

	random := make([]byte, 1<<20)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}

	stream := mustRun(t, "xz", random)

	return stream[:len(stream)/2]
}

// TestContractNoStreamLeavesTheCounterpart: an input that is no stream is
// said to be none, and what holds its counterpart's name stays, under
// --force too: nothing is removed for a file that is not going to be
// written.
func TestContractNoStreamLeavesTheCounterpart(t *testing.T) {
	t.Parallel()

	for name, input := range noStreams(t) {
		for _, flags := range []string{"-d", "-df", "-dkf"} {
			dir := t.TempDir()
			packed, plain := filepath.Join(dir, "data.xz"), filepath.Join(dir, "data")

			writeFile(t, packed, input)
			writeFile(t, plain, "in the way")

			status, _, stderr := run(t, "xz", nil, flags, packed)
			if status != filecodec.ExitError || !strings.Contains(stderr, "data.xz: ") {
				t.Errorf("%s, %s: exit %d, stderr %q", name, flags, status, stderr)
			}

			if got := readFile(t, plain); got != "in the way" {
				t.Errorf("%s, %s: the counterpart's name holds %q", name, flags, got)
			}

			if got := readFile(t, packed); got != input {
				t.Errorf("%s, %s: the input holds %q", name, flags, got)
			}
		}
	}
}

// TestContractCounterpartMadeAtTheFirstByte: a decompressed counterpart is
// made when the stream gives its first bytes, and at its end when it holds
// none. A stream of nothing replaces, under --force, what held the name
// with the empty file; one cut past its first bytes had them written, so
// what held the name is gone and the counterpart with the failure. Without
// --force what holds the name is said once, and stays; so is a directory
// there under --force.
func TestContractCounterpartMadeAtTheFirstByte(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	packed, plain := filepath.Join(dir, "data.xz"), filepath.Join(dir, "data")

	writeFile(t, packed, mustRun(t, "xz", []byte{}))
	writeFile(t, plain, "in the way")

	mustRun(t, "xz", nil, "-df", packed)

	if got := readFile(t, plain); got != "" {
		t.Errorf("a stream of nothing: the counterpart holds %q", got)
	}

	if _, err := os.Lstat(packed); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a stream of nothing: the input: %v", err)
	}

	cut := cutStream(t)

	writeFile(t, packed, cut)
	writeFile(t, plain, "in the way")

	status, _, stderr := run(t, "xz", nil, "-df", packed)
	if status != filecodec.ExitError || !strings.Contains(stderr, "data.xz: ") {
		t.Errorf("a stream cut short: exit %d, stderr %q", status, stderr)
	}

	if _, err := os.Lstat(plain); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a stream cut short: the counterpart: %v", err)
	}

	if got := readFile(t, packed); got != cut {
		t.Errorf("a stream cut short: the input holds %d bytes", len(got))
	}

	for name, input := range map[string]string{
		"a sound stream":      mustRun(t, "xz", []byte(payload)),
		"a stream of nothing": mustRun(t, "xz", []byte{}),
		"a stream cut short":  cut,
	} {
		writeFile(t, packed, input)
		writeFile(t, plain, "in the way")

		status, _, stderr = run(t, "xz", nil, "-d", packed)
		if status == filecodec.ExitOK || strings.Count(stderr, "\n") != 1 || strings.Contains(stderr, "data.xz") {
			t.Errorf("%s, in the way: exit %d, stderr %q", name, status, stderr)
		}

		if got := readFile(t, plain); got != "in the way" {
			t.Errorf("%s, in the way: the counterpart's name holds %q", name, got)
		}

		if got := readFile(t, packed); got != input {
			t.Errorf("%s, in the way: the input holds %d bytes", name, len(got))
		}
	}

	// A directory at the name is not --force's to remove: said once too.
	if err := os.Remove(plain); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}

	writeFile(t, packed, mustRun(t, "xz", []byte(payload)))

	status, _, stderr = run(t, "xz", nil, "-df", packed)
	if status != filecodec.ExitError || strings.Count(stderr, "\n") != 1 || !strings.Contains(stderr, plain+": ") {
		t.Errorf("a directory in the way: exit %d, stderr %q", status, stderr)
	}

	if info, err := os.Lstat(plain); err != nil || !info.IsDir() {
		t.Errorf("a directory in the way: %v", err)
	}
}

// left is what a directory holds: each name with its content.
func left(t *testing.T, dir string) map[string]string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	out := map[string]string{}
	for _, entry := range entries {
		out[entry.Name()] = readFile(t, filepath.Join(dir, entry.Name()))
	}

	return out
}

// TestContractNoStreamAsXZUtils: over an input that is no stream, one cut
// short and one that holds nothing, with a file at the counterpart's name,
// this xz ends with XZ Utils' status and leaves what it leaves, --force or
// not. A header cut short is not compared: XZ Utils waits for the rest of
// it with the counterpart's name already vacated, and --force then loses
// the file that held it to an input that was never a stream.
func TestContractNoStreamAsXZUtils(t *testing.T) {
	t.Parallel()

	system := reference.Find(t, "xz", "-V")

	inputs := noStreams(t)
	delete(inputs, "a header cut short")

	inputs["a stream cut short"] = cutStream(t)
	inputs["a stream of nothing"] = mustRun(t, "xz", []byte{})

	for name, input := range inputs {
		for _, flags := range []string{"-d", "-df"} {
			theirs, ours := t.TempDir(), t.TempDir()

			for _, dir := range []string{theirs, ours} {
				writeFile(t, filepath.Join(dir, "data.xz"), input)
				writeFile(t, filepath.Join(dir, "data"), "in the way")
			}

			cmd := exec.CommandContext(t.Context(), system, flags, filepath.Join(theirs, "data.xz"))

			cmd.Env = append(os.Environ(), "LC_ALL=C", "XZ_DEFAULTS=", "XZ_OPT=")

			theirStatus := 0

			diag, err := cmd.CombinedOutput()
			if err != nil {
				theirStatus = cmd.ProcessState.ExitCode()
			}

			status, _, stderr := run(t, "xz", nil, flags, filepath.Join(ours, "data.xz"))
			if status != theirStatus || !maps.Equal(left(t, ours), left(t, theirs)) {
				t.Errorf(
					"xz %s, %s\n ours     exits %d, leaves %d files, says %q\n XZ Utils exits %d, leaves %d files, says %q",
					flags,
					name,
					status,
					len(left(t, ours)),
					stderr,
					theirStatus,
					len(left(t, theirs)),
					diag,
				)
			}
		}
	}
}
