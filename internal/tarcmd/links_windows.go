package tarcmd

import (
	"os"
	"syscall"
)

// identity is what tells the file from every other, and whether it has
// more names than one; false when the system does not say. It says so of
// an open file only: content, which is nil for what is not read.
func identity(_ os.FileInfo, content *os.File) (file fileID, several, ok bool) {
	if content == nil {
		return fileID{}, false, false
	}

	var data syscall.ByHandleFileInformation

	if err := syscall.GetFileInformationByHandle(syscall.Handle(content.Fd()), &data); err != nil {
		return fileID{}, false, false
	}

	index := [2]uint32{data.FileIndexHigh, data.FileIndexLow}

	return fileID{volume: data.VolumeSerialNumber, file: index}, data.NumberOfLinks > 1, true
}
