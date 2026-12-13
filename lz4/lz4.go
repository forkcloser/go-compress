/*
   Copyright Mycophonic.
   Copyright Forkcloser.

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
*/

package lz4

import (
	"io"

	"github.com/forkcloser/go-compress"
	"github.com/forkcloser/go-compress/internal/codec"
)

//nolint:gochecknoinits // Registration pattern requires init.
func init() {
	compress.Register("lz4", []byte{0x04, 0x22, 0x4D, 0x18}, codec.Lz4)
}

// NewReader returns a reader that decompresses the lz4 stream r holds. Its
// errors are compress's classes: ErrCorrupt for a stream the decoder refuses
// or cut short, ErrSource for a failure of r, ErrClosed for a Read after
// Close. A stream of no bytes is one of no frames, and reads as nothing: so
// does the lz4 tool.
func NewReader(r io.Reader) (io.ReadCloser, error) {
	return codec.Reader(codec.Lz4, r)
}

// NewWriter returns a writer that compresses to w as lz4; Close ends the
// stream and must be called. Its errors are compress's classes:
// ErrDestination for a failure of w, ErrClosed for a Write after Close.
func NewWriter(w io.Writer) (io.WriteCloser, error) {
	return codec.Writer(codec.Lz4Writer, w)
}
