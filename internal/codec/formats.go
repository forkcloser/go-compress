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

package codec

import (
	gobzip2 "compress/bzip2"
	"errors"
	"fmt"
	"io"
	"sync/atomic"

	kgzip "github.com/klauspost/compress/gzip"
	kzstd "github.com/klauspost/compress/zstd"
	plz4 "github.com/pierrec/lz4/v4"

	uxz "github.com/forkcloser/go-xz/v2"

	"github.com/forkcloser/go-compress/internal/constants"
	"github.com/forkcloser/go-compress/internal/gzipfile"
)

// The raw constructors: each format's decoder or encoder as its library
// builds it, errors as the library reports them, for Reader and Writer to
// class. The decoders that are serial read ahead of their consumer.

// errTrailingGarbage is what follows a gzip file's last member and is
// neither padding nor a member.
var errTrailingGarbage = errors.New("gzip: trailing garbage")

// Gzip is the gzip decoder: a file's members one after another, and zeros
// after the last for the padding gzip takes them for, where the decoder
// alone takes them for a member that fails.
func Gzip(r io.Reader) (io.ReadCloser, error) {
	decoder, err := gzipfile.NewReader(r, errTrailingGarbage)
	if err != nil {
		// No byte at all is the decoder's io.EOF: a stream cut short like
		// any other, and no end of anything.
		if err == io.EOF { //nolint:errorlint // the decoder's own io.EOF, which it does not wrap
			err = io.ErrUnexpectedEOF
		}

		return nil, fmt.Errorf("gzip decoder: %w", err)
	}

	return ReadAhead(decoder), nil
}

// GzipWriter is the gzip encoder.
func GzipWriter(w io.Writer) (io.WriteCloser, error) {
	return kgzip.NewWriter(w), nil
}

// Xz is the xz decoder.
func Xz(r io.Reader) (io.ReadCloser, error) {
	decoder, err := uxz.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("xz decoder: %w", err)
	}

	return ReadAhead(io.NopCloser(decoder)), nil
}

// XzAt is the xz decoder over a seekable input of known size: the block
// index at the stream's end lets it decode blocks in parallel, on every
// CPU, so it reads no further ahead of its consumer than it already does.
func XzAt(r io.ReaderAt, size int64) (io.ReadCloser, error) {
	decoder, err := uxz.NewReader(io.NewSectionReader(r, 0, size), uxz.WithWorkers(0))
	if err != nil {
		return nil, fmt.Errorf("xz decoder: %w", err)
	}

	return decoder, nil
}

// XzWriter is the xz encoder.
func XzWriter(w io.Writer) (io.WriteCloser, error) {
	encoder, err := uxz.NewWriter(w)
	if err != nil {
		return nil, fmt.Errorf("xz encoder: %w", err)
	}

	return encoder, nil
}

// Bzip2 is the bzip2 decoder; Go has no encoder.
func Bzip2(r io.Reader) (io.ReadCloser, error) {
	return ReadAhead(io.NopCloser(gobzip2.NewReader(r))), nil
}

// Lz4 is the lz4 decoder, decoding in order and read ahead of its consumer
// as the other serial decoders are. Not on several goroutines, which the
// library offers: a reader left before its end keeps them parked with
// their block buffers, and the library's Reset, which lets them go,
// returns while one of them may still read the source.
func Lz4(r io.Reader) (io.ReadCloser, error) {
	return ReadAhead(io.NopCloser(plz4.NewReader(r))), nil
}

// Lz4Writer is the lz4 encoder.
func Lz4Writer(w io.Writer) (io.WriteCloser, error) {
	return plz4.NewWriter(w), nil
}

// ZstdWindow is the largest window a zstd frame may declare to the commands
// unless --long allows more: the zstd tool's own limit. The decoder
// allocates the window a frame declares before it decodes a byte of it.
const ZstdWindow = 128 * constants.MiB

// ErrZstdWindow is in the chain of the error a frame over the limit is
// refused with.
var ErrZstdWindow = kzstd.ErrWindowSizeExceeded

// Zstd is the zstd decoder for a frame of any window the decoder takes:
// 512 MiB at most.
func Zstd(r io.Reader) (io.ReadCloser, error) {
	return ZstdWithin(kzstd.MaxWindowSize)(r)
}

// ZstdWithin is Zstd for frames whose window is at most window bytes. The
// decoder is read ahead of its consumer though it decodes concurrently on
// its own: its Close and its Read are not safe together, and reading ahead
// is what keeps a Close from another goroutine off a Read in flight.
func ZstdWithin(window uint64) func(io.Reader) (io.ReadCloser, error) {
	return func(r io.Reader) (io.ReadCloser, error) {
		source := &given{reader: r}

		decoder, err := kzstd.NewReader(source, kzstd.WithDecoderMaxWindow(window))
		if err != nil {
			return nil, fmt.Errorf("zstd decoder: %w", err)
		}

		return ReadAhead(&zstdReader{decoder: decoder, source: source}), nil
	}
}

// ZstdWriter is the zstd encoder.
func ZstdWriter(w io.Writer) (io.WriteCloser, error) {
	encoder, err := kzstd.NewWriter(w)
	if err != nil {
		return nil, fmt.Errorf("zstd encoder: %w", err)
	}

	return encoder, nil
}

// given is a reader that says whether it gave a byte; the decoder reads it
// on a goroutine of its own.
type given struct {
	reader io.Reader
	any    atomic.Bool
}

func (g *given) Read(p []byte) (int, error) {
	n, err := g.reader.Read(p)
	if n > 0 {
		g.any.Store(true)
	}

	return n, err //nolint:wrapcheck // the source's own error, for the decoder to report
}

// zstdReader adapts the zstd decoder to io.ReadCloser.
type zstdReader struct {
	decoder *kzstd.Decoder
	source  *given
}

func (r *zstdReader) Read(p []byte) (int, error) {
	n, err := r.decoder.Read(p)

	// The decoder takes no byte at all for a stream of nothing; a zstd
	// stream is one frame at least, and the zstd tool refuses the same.
	if err == io.EOF && !r.source.any.Load() { //nolint:errorlint // the decoder's own io.EOF, which it does not wrap
		err = io.ErrUnexpectedEOF
	}

	return n, err
}

func (r *zstdReader) Close() error {
	r.decoder.Close()

	return nil
}
