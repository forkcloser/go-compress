//go:build !unix

package unzipcmd

import (
	"io/fs"
	"syscall"
)

// unlink deletes what is at name, and leaves a directory where it is: the
// root's Remove removes an empty one.
func (e *extractor) unlink(name string) error {
	if info, err := e.root.Lstat(name); err == nil && info.IsDir() {
		return &fs.PathError{Op: "unlink", Path: name, Err: syscall.EISDIR}
	}

	return e.root.Remove(name) //nolint:wrapcheck // worded by the caller
}
