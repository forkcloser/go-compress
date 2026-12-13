//go:build unix

package tarcmd

import (
	"path"
	"time"

	"golang.org/x/sys/unix"
)

// linkTime dates the symbolic link at name, not what it points to: the
// root's Chtimes follows a link. The link's directory is opened through
// the root and the link named in it by its last element, which nothing
// follows.
func (e *extractor) linkTime(name string, when time.Time) error {
	dir, err := e.root.Open(path.Dir(name))
	if err != nil {
		return err //nolint:wrapcheck // worded by the caller
	}

	defer func() { _ = dir.Close() }()

	stamp, err := unix.TimeToTimespec(when)
	if err != nil {
		return err //nolint:wrapcheck // worded by the caller
	}

	//nolint:wrapcheck // worded by the caller
	return unix.UtimesNanoAt(int(dir.Fd()), path.Base(name), []unix.Timespec{stamp, stamp}, unix.AT_SYMLINK_NOFOLLOW)
}
