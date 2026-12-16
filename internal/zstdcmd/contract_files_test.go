package zstdcmd_test

// The file-by-file clauses no other test runs: a directory named as a
// file, a stream damaged past its start, the tar suffix, the mode and time
// a result takes, several files in one run.

import (
	"bytes"
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/forkcloser/go-compress/internal/filecodec"
)

// noise is text that does not compress away: a stream of it is long enough
// to damage in its middle.
func noise() string {
	source := rand.New(rand.NewPCG(1, 2))
	text := make([]byte, 200_000)

	for i := range text {
		text[i] = byte('a' + source.IntN(26))
	}

	return string(text)
}

// holds is the names in dir, in order.
func holds(t *testing.T, dir string) string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}

	return strings.Join(names, " ")
}

// TestContractDirectoryIsNotAFile: a directory named as a file is a
// warning and zstd's status for one, 1; --quiet keeps the status and says
// nothing.
func TestContractDirectoryIsNotAFile(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "sub")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	want := "zstd: " + dir + ": not a regular file -- ignored\n"

	status, stdout, stderr := run(t, "zstd", nil, dir)
	if status != filecodec.ExitError || stdout != "" || stderr != want {
		t.Errorf("exit %d, stdout %q, stderr %q, want %q", status, stdout, stderr, want)
	}

	status, stdout, stderr = run(t, "zstd", nil, "-q", dir)
	if status != filecodec.ExitError || stdout != "" || stderr != "" {
		t.Errorf("-q: exit %d, stdout %q, stderr %q, want nothing said", status, stdout, stderr)
	}

	if got := holds(t, filepath.Dir(dir)); got != "sub" {
		t.Errorf("beside the directory: %q", got)
	}
}

// TestContractDamagedPastItsStart: a stream that is one at its start and
// damaged further on is an error, status 1: the input stays as it was, and
// what was written of the result is removed.
func TestContractDamagedPastItsStart(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := filepath.Join(dir, "big")
	writeFile(t, file, noise())
	mustRun(t, "zstd", nil, "--rm", file)

	packed := file + ".zst"
	damaged := []byte(readFile(t, packed))

	for i := len(damaged) / 2; i < len(damaged)/2+64; i++ {
		damaged[i] ^= 0xff
	}

	if err := os.WriteFile(packed, damaged, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, flags := range []string{"-d", "-dk", "-df"} {
		status, stdout, stderr := run(t, "zstd", nil, flags, packed)
		if status != filecodec.ExitError || stdout != "" || !strings.HasPrefix(stderr, "zstd: "+packed+": ") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", flags, status, stdout, stderr)
		}

		if got := holds(t, dir); got != "big.zst" {
			t.Errorf("%s: the directory holds %q, want the input alone", flags, got)
		}

		if !bytes.Equal([]byte(readFile(t, packed)), damaged) {
			t.Errorf("%s: the input changed", flags)
		}
	}
}

// TestContractTarSuffixComesBackAsTar: a ".tzst" is decompressed to the
// same name with ".tar".
func TestContractTarSuffixComesBackAsTar(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := filepath.Join(dir, "a.tar")
	writeFile(t, file, payload)
	mustRun(t, "zstd", nil, "--rm", file)

	if err := os.Rename(file+".zst", filepath.Join(dir, "a.tzst")); err != nil {
		t.Fatal(err)
	}

	mustRun(t, "zstd", nil, "-d", "--rm", filepath.Join(dir, "a.tzst"))

	if got := holds(t, dir); got != "a.tar" {
		t.Errorf("the directory holds %q, want a.tar alone", got)
	}

	if got := readFile(t, file); got != payload {
		t.Errorf("a.tar holds %q", got)
	}
}

// TestContractResultTakesModeAndTime: the result has the mode and the
// modification time of the file it was made from, compressed or
// decompressed. The modes are ones a umask would cut.
func TestContractResultTakesModeAndTime(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "data")
	packed := file + ".zst"

	stamp := func(path string, mode fs.FileMode, when time.Time) {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}

		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}

	check := func(path string, mode fs.FileMode, when time.Time) {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}

		// Windows has no permission bits to carry over.
		if (runtime.GOOS != "windows" && info.Mode().Perm() != mode) || !info.ModTime().Equal(when) {
			t.Errorf("%s: mode %v, time %v", filepath.Base(path), info.Mode(), info.ModTime())
		}
	}

	then := time.Date(2020, time.January, 2, 3, 4, 5, 0, time.UTC)
	later := time.Date(2023, time.June, 7, 8, 9, 10, 0, time.UTC)

	writeFile(t, file, payload)
	stamp(file, 0o660, then)
	mustRun(t, "zstd", nil, "--rm", file)
	check(packed, 0o660, then)

	stamp(packed, 0o620, later)
	mustRun(t, "zstd", nil, "-d", "--rm", packed)
	check(file, 0o620, later)
}

// TestContractSeveralFiles: each file named is worked on in turn, and one
// that is missing is an error that does not stop the rest.
func TestContractSeveralFiles(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	one, two, missing := filepath.Join(dir, "one"), filepath.Join(dir, "two"), filepath.Join(dir, "missing")
	writeFile(t, one, "1\n")
	writeFile(t, two, "2\n")

	mustRun(t, "zstd", nil, "--rm", one, two)

	if got := holds(t, dir); got != "one.zst two.zst" {
		t.Errorf("compressed: the directory holds %q", got)
	}

	said := "zstd: " + missing + ".zst: "

	status, _, stderr := run(t, "zstd", nil, "-d", "--rm", one+".zst", missing+".zst", two+".zst")
	if status != filecodec.ExitError || !strings.HasPrefix(stderr, said) || strings.Count(stderr, "\n") != 1 {
		t.Errorf("decompressed: exit %d, stderr %q", status, stderr)
	}

	if got := holds(t, dir); got != "one two" {
		t.Errorf("decompressed: the directory holds %q", got)
	}

	if _, err := os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the missing file's result: %v", err)
	}

	if got := readFile(t, one) + readFile(t, two); got != "1\n2\n" {
		t.Errorf("decompressed %q", got)
	}
}

// TestContractLevelsDiffer: the level asked for is the level used: the
// lowest and the highest write different streams of the same data.
func TestContractLevelsDiffer(t *testing.T) {
	t.Parallel()

	text := strings.Repeat(noise()[:4000], 40)
	low, high := mustRun(t, "zstd", []byte(text), "-1"), mustRun(t, "zstd", []byte(text), "-19")

	if low == high {
		t.Fatal("-1 and -19 write the same stream")
	}

	if len(high) >= len(low) {
		t.Errorf("-19 writes %d bytes, -1 writes %d", len(high), len(low))
	}

	if decode(t, []byte(low)) != text || decode(t, []byte(high)) != text {
		t.Error("a level's stream does not decode to the data")
	}
}
