//go:build !unix

package tarcmd

import "time"

// linkTime leaves a symbolic link the time it was made at: nothing here
// sets a link's own time through the root.
func (*extractor) linkTime(string, time.Time) error {
	return nil
}
