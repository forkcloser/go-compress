//go:build unix

package tarcmd_test

import (
	"archive/tar"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"

	"github.com/forkcloser/go-compress/internal/constants"
	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// extractUnderFileLimit names the directory a child of this test binary
// extracts into, under a file size limit: no file there can grow past it.
const extractUnderFileLimit = "TARCMD_TEST_EXTRACT_UNDER_FILE_LIMIT"

// fileLimit is that limit, in bytes.
const fileLimit = 8 * constants.KiB

// extractUnderLimit is the child: it extracts a small file and two over the
// limit, and prints the status and the diagnostics. The first of the two is
// read whole, its end with it, before the write that fails; the second is
// still being read. The limit is the process's, which is why this is a
// process of its own.
func extractUnderLimit(dir string) {
	var archive bytes.Buffer

	writer := tar.NewWriter(&archive)

	for _, file := range []struct {
		name string
		size int
	}{{"small.txt", 6}, {"whole.bin", 2 * fileLimit}, {"large.bin", 16 * fileLimit}} {
		_ = writer.WriteHeader(&tar.Header{Name: file.name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(file.size)})
		_, _ = writer.Write(make([]byte, file.size))
	}

	_ = writer.Close()

	// The signal that comes with the limit would end the process before the
	// write returns its error.
	signal.Ignore(syscall.SIGXFSZ)

	var limit syscall.Rlimit

	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		fmt.Println(err)

		return
	}

	lowered := limit
	lowered.Cur = fileLimit

	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &lowered); err != nil {
		fmt.Println(err)

		return
	}

	var out, diag bytes.Buffer

	status := tarcmd.Run([]string{"-x", "-C", dir}, &archive, &out, &diag, "test")

	_ = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit)

	fmt.Printf("status=%d\n%s", status, diag.String())
}

// TestContractWriteThatFails: a member whose content the filesystem refuses
// part of is that member's failure, "NAME: Cannot write: REASON", and not
// the archive's: the archive is read on, the members after it are
// extracted or fail on their own, and the run ends with status 2.
func TestContractWriteThatFails(t *testing.T) {
	if dir := os.Getenv(extractUnderFileLimit); dir != "" {
		extractUnderLimit(dir)

		return
	}

	t.Parallel()

	dir := t.TempDir()

	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestContractWriteThatFails$")

	child.Env = append(os.Environ(), extractUnderFileLimit+"="+dir)

	out, err := child.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	var said []string

	for line := range strings.Lines(string(out)) {
		if strings.HasPrefix(line, "status=") || strings.HasPrefix(line, "tar: ") {
			// The reason is the system's, in its words.
			if at := strings.Index(line, ": Cannot write: "); at >= 0 {
				line = line[:at] + ": Cannot write: REASON\n"
			}

			said = append(said, line)
		}
	}

	want := "status=2\n" +
		"tar: whole.bin: Cannot write: REASON\n" +
		"tar: large.bin: Cannot write: REASON\n" +
		"tar: Exiting with failure status due to previous errors\n"
	if got := strings.Join(said, ""); got != want {
		t.Fatalf(
			"extraction under a file size limit of %d bytes said %q; want %q\nall of it: %s",
			fileLimit,
			got,
			want,
			out,
		)
	}

	if got := readFile(t, dir+"/small.txt"); len(got) != 6 {
		t.Fatalf("the member before the ones that failed is %d bytes long; want 6", len(got))
	}
}
