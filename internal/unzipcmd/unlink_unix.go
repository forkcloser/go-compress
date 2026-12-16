//go:build unix

package unzipcmd

import (
	"io/fs"
	"path"

	"golang.org/x/sys/unix"
)

// unlink deletes what is at name as unlink does, which leaves a directory
// where it is and says why: the root's Remove goes on to remove an empty
// one. The name's directory is opened through the root and the name
// deleted in it by its last element, which nothing follows.
func (e *extractor) unlink(name string) error {
	dir, err := e.root.Open(path.Dir(name))
	if err != nil {
		return err //nolint:wrapcheck // worded by the caller
	}

	defer func() { _ = dir.Close() }() // read-only: a close error carries nothing

	if err := unix.Unlinkat(int(dir.Fd()), path.Base(name), 0); err != nil {
		return &fs.PathError{Op: "unlinkat", Path: name, Err: err}
	}

	return nil
}
