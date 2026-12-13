package zstdcmd_test

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/filecodec"
)

// noStreams are inputs that are no zstd stream, each by what is wrong
// with it.
func noStreams(t *testing.T) map[string]string {
	t.Helper()

	sound := mustRun(t, "zstd", []byte(payload))

	return map[string]string{
		"words":                 "this is no stream at all, only words\n",
		"nothing":               "",
		"a header cut short":    sound[:3],
		"the magic, then words": sound[:4] + "and words where the rest of a header is\n",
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

	stream := mustRun(t, "zstd", random)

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
			packed, plain := filepath.Join(dir, "data.zst"), filepath.Join(dir, "data")

			writeFile(t, packed, input)
			writeFile(t, plain, "in the way")

			status, _, stderr := run(t, "zstd", nil, flags, packed)
			if status != filecodec.ExitError || !strings.Contains(stderr, "data.zst: ") {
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
	packed, plain := filepath.Join(dir, "data.zst"), filepath.Join(dir, "data")

	writeFile(t, packed, mustRun(t, "zstd", []byte{}))
	writeFile(t, plain, "in the way")

	mustRun(t, "zstd", nil, "-df", "--rm", packed)

	if got := readFile(t, plain); got != "" {
		t.Errorf("a stream of nothing: the counterpart holds %q", got)
	}

	if _, err := os.Lstat(packed); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a stream of nothing: the input: %v", err)
	}

	cut := cutStream(t)

	writeFile(t, packed, cut)
	writeFile(t, plain, "in the way")

	status, _, stderr := run(t, "zstd", nil, "-df", packed)
	if status != filecodec.ExitError || !strings.Contains(stderr, "data.zst: ") {
		t.Errorf("a stream cut short: exit %d, stderr %q", status, stderr)
	}

	if _, err := os.Lstat(plain); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a stream cut short: the counterpart: %v", err)
	}

	if got := readFile(t, packed); got != cut {
		t.Errorf("a stream cut short: the input holds %d bytes", len(got))
	}

	for name, input := range map[string]string{
		"a sound stream":      mustRun(t, "zstd", []byte(payload)),
		"a stream of nothing": mustRun(t, "zstd", []byte{}),
		"a stream cut short":  cut,
	} {
		writeFile(t, packed, input)
		writeFile(t, plain, "in the way")

		status, _, stderr = run(t, "zstd", nil, "-d", packed)
		if status == filecodec.ExitOK || strings.Count(stderr, "\n") != 1 || strings.Contains(stderr, "data.zst") {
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

	writeFile(t, packed, mustRun(t, "zstd", []byte(payload)))

	status, _, stderr = run(t, "zstd", nil, "-df", packed)
	if status != filecodec.ExitError || strings.Count(stderr, "\n") != 1 || !strings.Contains(stderr, plain+": ") {
		t.Errorf("a directory in the way: exit %d, stderr %q", status, stderr)
	}

	if info, err := os.Lstat(plain); err != nil || !info.IsDir() {
		t.Errorf("a directory in the way: %v", err)
	}
}
