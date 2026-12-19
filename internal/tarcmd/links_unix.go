//go:build unix

package tarcmd

import (
	"os"
	"syscall"
)

// identity is what tells the file from every other, and whether it has
// more names than one; false when the system does not say.
func identity(info os.FileInfo, _ *os.File) (file fileID, several, ok bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false, false
	}

	return fileID{volume: stat.Dev, file: stat.Ino}, stat.Nlink > 1, true
}
