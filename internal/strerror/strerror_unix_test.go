//go:build unix

package strerror_test

import (
	"errors"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
	"testing"

	"github.com/forkcloser/go-compress/internal/strerror"
)

// TestContractOfWordsANumberAsStrerror: an error number is worded as the C
// library words it.
func TestContractOfWordsANumberAsStrerror(t *testing.T) {
	t.Parallel()

	for number, want := range map[syscall.Errno]string{
		syscall.ENOENT:  "No such file or directory",
		syscall.EACCES:  "Permission denied",
		syscall.EISDIR:  "Is a directory",
		syscall.ENOTDIR: "Not a directory",
		syscall.EEXIST:  "File exists",
		syscall.ENOSPC:  "No space left on device",
		syscall.EIO:     "Input/output error",
	} {
		if got := strerror.Of(number).Error(); got != want {
			t.Errorf("Of(%d) is %q; want %q", int(number), got, want)
		}
	}
}

// unknown is a number no system's table holds.
const unknown = syscall.Errno(4000)

// TestContractOfWordsAnUnknownNumber: a number Go has no text for is not
// worded "Errno N", which no C library says: it is "Unknown error N" on
// Linux, glibc's words, and "Unknown error: N" on macOS. It is still the
// number. Another system's words are held against its own C library, below.
func TestContractOfWordsAnUnknownNumber(t *testing.T) {
	t.Parallel()

	worded := strerror.Of(unknown)

	want := map[string]string{"linux": "Unknown error 4000", "darwin": "Unknown error: 4000"}[runtime.GOOS]
	if got := worded.Error(); want != "" && got != want {
		t.Errorf("Of(%d) is %q; want %q", int(unknown), got, want)
	}

	if got := worded.Error(); got == strerror.Of(syscall.ENOENT).Error() || got == "Errno 4000" {
		t.Errorf("Of(%d) is %q", int(unknown), got)
	}

	if !errors.Is(worded, unknown) {
		t.Errorf("Of(%d) is no longer the number: %#v", int(unknown), worded)
	}
}

// TestContractOfWordsAnUnknownNumberAsTheSystem: the words are those of
// this system's C library, asked through Python where there is one. musl
// has a single text for every number it does not know, and nothing tells
// this code which C library it runs beside: it is not compared.
func TestContractOfWordsAnUnknownNumberAsTheSystem(t *testing.T) {
	t.Parallel()

	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3 to ask the C library through")
	}

	ask := "import os, sys; sys.stdout.write(os.strerror(int(sys.argv[1])))"

	for _, number := range []syscall.Errno{syscall.ENOENT, unknown} {
		theirs, err := exec.CommandContext(t.Context(), python, "-I", "-c", ask, strconv.Itoa(int(number))).Output()
		if err != nil {
			t.Skipf("python3 did not answer: %v", err)
		}

		if string(theirs) == "No error information" {
			t.Skip("the C library is musl")
		}

		if got := strerror.Of(number).Error(); got != string(theirs) {
			t.Errorf("Of(%d) is %q; the C library says %q", int(number), got, theirs)
		}
	}
}
