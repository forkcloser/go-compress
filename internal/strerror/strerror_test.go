package strerror_test

import (
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"syscall"
	"testing"

	"github.com/forkcloser/go-compress/internal/strerror"
)

// TestContractOfKeepsTheError: an error number worded is still that number
// to errors.Is and errors.As, and its words differ from Go's by their
// first letter alone. Any other error is returned as it is, one that wraps
// a number too, and no error as none.
func TestContractOfKeepsTheError(t *testing.T) {
	t.Parallel()

	worded := strerror.Of(syscall.ENOENT)

	number, ok := errors.AsType[syscall.Errno](worded)
	if !ok || number != syscall.ENOENT || !errors.Is(worded, syscall.ENOENT) || !errors.Is(worded, fs.ErrNotExist) {
		t.Errorf("Of(ENOENT) is no longer ENOENT: %#v", worded)
	}

	if got, plain := worded.Error(), syscall.ENOENT.Error(); got[1:] != plain[1:] {
		t.Errorf("Of(ENOENT) is %q, more than a letter from %q", got, plain)
	}

	// Every number Go has a text for: a first letter Go has in lower case
	// is in upper case, and no other text is touched.
	for number := syscall.Errno(1); number < 200; number++ {
		got, plain := strerror.Of(number).Error(), number.Error()
		if plain == "errno "+strconv.Itoa(int(number)) {
			continue
		}

		if lower := plain[0] >= 'a' && plain[0] <= 'z'; got[1:] != plain[1:] || lower && got[0] != plain[0]-'a'+'A' ||
			!lower && got[0] != plain[0] {
			t.Errorf("Of(%d) is %q for %q", int(number), got, plain)
		}
	}

	if strerror.Of(nil) != nil {
		t.Error("Of(nil) is an error")
	}

	own := errors.New("not a member")
	wrapping := fmt.Errorf("stat: %w", syscall.ENOENT)

	for _, err := range []error{own, wrapping, fs.ErrExist} {
		if got := strerror.Of(err); got != err { //nolint:errorlint // the same error, not one like it
			t.Errorf("Of(%v) is another error: %v", err, got)
		}
	}
}
