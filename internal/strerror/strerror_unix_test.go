//go:build unix

package strerror_test

import (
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
