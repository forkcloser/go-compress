// Package strerror words an operating system's error as the C library does,
// which is how the tools these commands stand in for word it.
package strerror

import (
	"runtime"
	"strconv"
	"syscall"
)

// Of is err worded as strerror words it, when err is an error number: Go's
// text for one is strerror's with its first letter in lower case, and a
// number Go has no text for is worded as the system's C library words one
// it does not know. Any other error, one that wraps a number too, is
// returned as it is: its words are its own.
func Of(err error) error {
	number, ok := err.(syscall.Errno) //nolint:errorlint // err itself, as above
	if !ok {
		return err
	}

	return numberError{number}
}

// numberError is an error number under strerror's words: still the number
// to errors.Is and errors.As.
type numberError struct{ syscall.Errno }

func (n numberError) Error() string {
	text := n.Errno.Error()

	// Go's words for a number its table does not hold are its own, and not
	// strerror's with a letter changed.
	if number := strconv.Itoa(int(n.Errno)); text == "errno "+number {
		switch runtime.GOOS {
		case "darwin", "ios", "freebsd", "openbsd", "netbsd", "dragonfly":
			return "Unknown error: " + number
		case "illumos", "solaris":
			return "Unknown error"
		default:
			// glibc's. musl has one text for every such number, and
			// nothing here tells the two apart.
			return "Unknown error " + number
		}
	}

	if text == "" || text[0] < 'a' || text[0] > 'z' {
		return text
	}

	return string(text[0]-'a'+'A') + text[1:]
}

func (n numberError) Unwrap() error { return n.Errno }
