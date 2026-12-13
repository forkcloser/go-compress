//go:build !unix

package tarcmd

import "os"

// umask is none where the system has no such mask.
const umask os.FileMode = 0
