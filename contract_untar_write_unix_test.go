//go:build unix

package compress_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"

	"github.com/forkcloser/go-compress"
	"github.com/forkcloser/go-compress/internal/constants"
)

// untarUnderFileLimit names the directory a child of this test binary
// extracts into, under a file size limit: no file there can grow past it.
const untarUnderFileLimit = "COMPRESS_TEST_UNTAR_UNDER_FILE_LIMIT"

// fileLimit is that limit, in bytes.
const fileLimit = 8 * constants.KiB

// untarUnderLimit is the child: it extracts a small file and one over the
// limit, and prints what Untar made of the write that failed. The limit is
// the process's, which is why this is a process of its own.
func untarUnderLimit(dir string) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		fmt.Println(err)

		return
	}

	defer func() { _ = root.Close() }()

	var archive bytes.Buffer

	writer := tar.NewWriter(&archive)

	for _, file := range []struct {
		name string
		size int
	}{{"small.txt", 6}, {"large.bin", 8 * fileLimit}} {
		_ = writer.WriteHeader(&tar.Header{Name: file.name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(file.size)})
		_, _ = writer.Write(make([]byte, file.size))
	}

	_ = writer.Close()

	// The signal that comes with the limit would end the process before the
	// write returns its error.
	signal.Ignore(syscall.SIGXFSZ)

	var limit syscall.Rlimit

	if err = syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		fmt.Println(err)

		return
	}

	lowered := limit
	lowered.Cur = fileLimit

	if err = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &lowered); err != nil {
		fmt.Println(err)

		return
	}

	err = compress.Untar(&archive, root)

	_ = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit)

	fmt.Printf("destination=%v toolarge=%v other=%v\n",
		errors.Is(err, compress.ErrDestination), errors.Is(err, syscall.EFBIG),
		errors.Is(err, compress.ErrSource) || errors.Is(err, compress.ErrCorrupt))
}

// TestContractUntarWriteThatFails: a file whose content the filesystem
// refuses part of is the destination's failure, ErrDestination with the
// write's error in the chain, and the part that was written is removed:
// nothing is left that a later run would take for the entry.
func TestContractUntarWriteThatFails(t *testing.T) {
	if dir := os.Getenv(untarUnderFileLimit); dir != "" {
		untarUnderLimit(dir)

		return
	}

	t.Parallel()

	dir := t.TempDir()

	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestContractUntarWriteThatFails$")

	child.Env = append(os.Environ(), untarUnderFileLimit+"="+dir)

	out, err := child.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	if !strings.Contains(string(out), "destination=true toolarge=true other=false") {
		t.Fatalf("Untar under a file size limit of %d bytes: %s", fileLimit, out)
	}

	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	if len(left) != 1 || left[0].Name() != "small.txt" {
		t.Fatalf(
			"%d entries in the root; want the file extracted before the one that failed, and no part of that one",
			len(left),
		)
	}
}
