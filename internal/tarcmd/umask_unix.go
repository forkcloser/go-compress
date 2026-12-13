//go:build unix

package tarcmd

import (
	"os"
	"syscall"
)

// umask is the process's file mode creation mask. Reading it takes setting
// it, for the whole process: it is read here, once, before anything runs
// that could create a file between the two calls.
var umask = func() os.FileMode { //nolint:gochecknoglobals // read once, at start; see above
	mask := syscall.Umask(0)
	syscall.Umask(mask)

	return os.FileMode(mask) & os.ModePerm // #nosec G115 -- masked to nine bits
}()
