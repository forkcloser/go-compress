package tarcmd

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/forkcloser/go-compress/bzip2"
	"github.com/forkcloser/go-compress/gzip"
	"github.com/forkcloser/go-compress/internal/codec"
	"github.com/forkcloser/go-compress/internal/constants"
	"github.com/forkcloser/go-compress/internal/gzipfile"
	"github.com/forkcloser/go-compress/lz4"
	"github.com/forkcloser/go-compress/xz"
	"github.com/forkcloser/go-compress/zstd"
)

var errUnknownCompression = errors.New("unknown compression")

// childError is a compression program that failed, in GNU tar's words. It
// is the whole of what tar says of the failure: Run prints it alone,
// whatever tar was doing with the archive when it met it.
type childError struct {
	words  string
	number int
}

func (c *childError) Error() string {
	return c.words + " " + strconv.Itoa(c.number)
}

// knownProgram is the codec an --use-compress-program names, by the
// program's base name: the compressors, their decompressing names and
// their parallel builds write and read the same streams as the codecs here.
func knownProgram(program string) (compression, bool) {
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(program)), ".exe")

	switch name {
	case "zstd", "zstdmt", "unzstd", "pzstd":
		return compressZstd, true
	case "gzip", "gunzip", "pigz", "unpigz":
		return compressGzip, true
	case "xz", "unxz", "pxz", "pixz":
		return compressXz, true
	case "bzip2", "bunzip2", "lbzip2", "pbzip2":
		return compressBzip2, true
	case "lz4", "unlz4":
		return compressLz4, true
	}

	return compressNone, false
}

// programWriter filters what is written through an external compressor
// into the archive; Close ends its input and waits for it.
type programWriter struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	waited bool
}

// Write reports a program that stopped reading by its exit status, as GNU
// tar does, rather than by the broken pipe it left.
func (p *programWriter) Write(data []byte) (int, error) {
	n, err := p.input.Write(data)
	if err != nil {
		_ = p.input.Close() // the program is gone: its status is the error

		p.waited = true

		if status := waitProgram(p.cmd); status != nil {
			return n, status
		}

		return n, fmt.Errorf("%s: %w", p.cmd.Path, err)
	}

	return n, nil
}

func (p *programWriter) Close() error {
	if p.waited {
		return nil
	}

	if err := p.input.Close(); err != nil {
		return fmt.Errorf("%s: %w", p.cmd.Path, err)
	}

	p.waited = true

	return waitProgram(p.cmd)
}

// programReader reads the archive through an external decompressor; Close
// waits for it, and for that its output is read to the end first: finish.
type programReader struct {
	cmd    *exec.Cmd
	output io.ReadCloser
}

func (p *programReader) Read(data []byte) (int, error) {
	return p.output.Read(data) //nolint:wrapcheck // io.EOF must reach the reader unwrapped
}

func (p *programReader) Close() error {
	return waitProgram(p.cmd)
}

// waitProgram is GNU tar's report of a filter that failed: its status, or
// the signal it died with, which has no status.
func waitProgram(cmd *exec.Cmd) error {
	err := cmd.Wait()

	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return &childError{words: "Child died with signal", number: int(status.Signal())}
		}

		return &childError{words: "Child returned status", number: exit.ExitCode()}
	}

	if err != nil {
		return fmt.Errorf("%s: %w", cmd.Path, err)
	}

	return nil
}

// command is the --use-compress-program as an exec.Cmd: the program and its
// arguments split on blanks, as GNU tar does, with -d appended to read.
func command(program string, decompress bool) *exec.Cmd {
	fields := strings.Fields(program)
	if decompress {
		fields = append(fields, "-d")
	}

	// The filter lives exactly as long as the command, which has no
	// cancellation to give it.
	// #nosec G204 -- the program is the command's own --use-compress-program
	cmd := exec.CommandContext(context.Background(), fields[0], fields[1:]...)
	cmd.Stderr = os.Stderr

	return cmd
}

func openProgramReader(program string, reader io.Reader) (io.ReadCloser, error) {
	cmd := command(program, true)
	cmd.Stdin = reader

	output, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", program, err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s: Cannot run: %w", program, errReason(err))
	}

	return &programReader{cmd: cmd, output: output}, nil
}

func openProgramWriter(program string, writer io.Writer) (io.WriteCloser, error) {
	cmd := command(program, false)
	cmd.Stdout = writer

	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", program, err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s: Cannot run: %w", program, errReason(err))
	}

	return &programWriter{cmd: cmd, input: input}, nil
}

// readBufferSize amortizes the archive's reads for every decoder.
const readBufferSize = 256 * constants.KiB

// magics are the leading bytes of each compressed stream, longest first so a
// prefix of another never wins.
func magics() []struct {
	compression compression
	magic       []byte
} {
	return []struct {
		compression compression
		magic       []byte
	}{
		{compressXz, []byte{0xFD, 0x37, 0x7A, 0x58, 0x5A, 0x00}},
		{compressZstd, []byte{0x28, 0xB5, 0x2F, 0xFD}},
		{compressLz4, []byte{0x04, 0x22, 0x4D, 0x18}},
		{compressBzip2, []byte{0x42, 0x5A, 0x68}},
		{compressGzip, []byte{0x1F, 0x8B}},
	}
}

const magicPeek = 6

// notWritten is a compression an archive name asks -a for that tar knows
// by name alone, from the suffixes GNU tar gives it, and "" for any other
// name. Z is compress in upper case only: z and taz are gzip.
func notWritten(name string) string {
	if strings.HasSuffix(name, ".Z") || strings.HasSuffix(name, ".taZ") {
		return "compress"
	}

	lower := strings.ToLower(name)

	for _, candidate := range []struct{ suffix, kind string }{
		{".lz", "lzip"},
		{".lzma", "lzma"},
		{".tlz", "lzma"},
		{".lzo", "lzop"},
		{".tzo", "lzop"},
	} {
		if strings.HasSuffix(lower, candidate.suffix) {
			return candidate.kind
		}
	}

	return ""
}

// bySuffix is -a's rule: the compression an archive name implies, none for a
// name without a known suffix.
func bySuffix(name string) compression {
	lower := strings.ToLower(name)

	for _, candidate := range []struct {
		suffix      string
		compression compression
	}{
		{".tar.gz", compressGzip},
		{".tgz", compressGzip},
		{".taz", compressGzip},
		{".gz", compressGzip},
		{".z", compressGzip},
		{".tar.xz", compressXz},
		{".txz", compressXz},
		{".xz", compressXz},
		{".tar.bz2", compressBzip2},
		{".tbz2", compressBzip2},
		{".tbz", compressBzip2},
		{".tz2", compressBzip2},
		{".bz2", compressBzip2},
		{".tar.zst", compressZstd},
		{".tzst", compressZstd},
		{".zst", compressZstd},
		{".tar.lz4", compressLz4},
		{".lz4", compressLz4},
	} {
		if strings.HasSuffix(lower, candidate.suffix) {
			return candidate.compression
		}
	}

	return compressNone
}

// openReader wraps the archive's reader in the decompressor the options
// name, or the one the stream's magic names when they name none; a stream
// with no known magic is a plain archive.
func openReader(wrap compression, program string, zstdWindow uint64, reader io.Reader) (io.ReadCloser, error) {
	if wrap == compressProgram {
		return openProgramReader(program, reader)
	}

	buffered := bufio.NewReaderSize(reader, readBufferSize)

	if wrap == compressAuto {
		wrap = compressNone

		header, _ := buffered.Peek(magicPeek) // a short stream is a plain archive's problem, reported as such
		for _, m := range magics() {
			if bytes.HasPrefix(header, m.magic) {
				wrap = m.compression

				break
			}
		}
	}

	switch wrap {
	case compressNone, compressAuto:
		return plain{buffered}, nil
	case compressGzip:
		return codec.Reader(gzipMembers, buffered)
	case compressXz:
		return xz.NewReader(buffered)
	case compressBzip2:
		return bzip2.NewReader(buffered)
	case compressZstd:
		if zstdWindow == 0 {
			zstdWindow = codec.ZstdWindow
		}

		return codec.Reader(codec.ZstdWithin(zstdWindow), buffered)
	case compressLz4:
		return lz4.NewReader(buffered)
	case compressProgram:
	}

	return nil, fmt.Errorf("%w: %d", errUnknownCompression, wrap)
}

// plain is the reader of an archive that is not compressed.
type plain struct{ io.Reader }

func (plain) Close() error { return nil }

// finish ends the reading of an archive whose last entry was read: it reads
// a compressed archive's stream to its end, and closes the reader. The
// stream keeps its check after the archive's last block, and a decoder that
// was not asked for it has checked nothing. Nothing after a plain archive's
// end is the archive's.
func finish(opts *options, reader io.ReadCloser) error {
	if _, ok := reader.(plain); !ok {
		if _, err := io.Copy(io.Discard, reader); err != nil {
			return archiveError(archiveName(opts), false, err)
		}
	}

	if err := reader.Close(); err != nil && !isEOF(err) {
		return fmt.Errorf("%s: %w", archiveName(opts), err)
	}

	return nil
}

// isEOF is whether err is io.EOF itself: the end of what was being read.
// Never errors.Is: an error that wraps io.EOF is its reader's failure, and
// taken for the end it makes a whole archive of the part that was read.
func isEOF(err error) bool {
	return err == io.EOF //nolint:errorlint // by identity, as above
}

// gzipMembers is the gzip decoder of an archive read: gzip's own reading of
// a file, which takes zeros after the stream for padding, where the
// library's takes them for a member that fails.
func gzipMembers(r io.Reader) (io.ReadCloser, error) {
	reader, err := gzipfile.NewReader(r, errTrailingGarbage)
	if err != nil {
		return nil, fmt.Errorf("gzip decoder: %w", err)
	}

	return codec.ReadAhead(reader), nil
}

var (
	errTrailingGarbage = errors.New("trailing garbage")
	errUnexpectedEOF   = errors.New("Unexpected EOF in archive")
	errNotAnArchive    = errors.New("This does not look like a tar archive")
	errInvalidHeader   = errors.New("Invalid header in archive")
)

// archiveError words an error of the archive's reader, as GNU tar does
// where it has words for it: name is the archive, and first whether no
// entry was read before. A zstd frame whose window is over the limit is
// said to be that, with what allows it: the decoder's own words name
// neither. Only an archive that ends early is an unexpected EOF: a header
// that is none, a stream its decoder refuses and a read that failed are
// each said as what they are.
func archiveError(name string, first bool, err error) error {
	switch {
	case errors.Is(err, codec.ErrZstdWindow):
		return fmt.Errorf(
			"zstd window over the limit (--use-compress-program 'unzstd --long=N' allows 2^N bytes): %w",
			err,
		)
	case errors.Is(err, io.ErrUnexpectedEOF):
		return errUnexpectedEOF
	case errors.Is(err, tar.ErrHeader) && first:
		return errNotAnArchive
	case errors.Is(err, tar.ErrHeader):
		return errInvalidHeader
	case errors.Is(err, codec.ErrCorrupt):
		return fmt.Errorf("%s: %w", name, err)
	default:
		return fmt.Errorf("%s: Cannot read: %w", name, errReason(err))
	}
}

// archiveName is the archive as a diagnostic names it: "-" is standard
// input, which is also what no -f reads.
func archiveName(opts *options) string {
	if opts.archive == "" {
		return "-"
	}

	return opts.archive
}

// nopWriteCloser is a plain archive's writer: the file is closed by the caller.
type nopWriteCloser struct {
	io.Writer
}

func (nopWriteCloser) Close() error {
	return nil
}

// openWriter wraps the archive's writer in the compressor the options name.
func openWriter(wrap compression, program string, writer io.Writer) (io.WriteCloser, error) {
	switch wrap {
	case compressProgram:
		return openProgramWriter(program, writer)
	case compressNone, compressAuto:
		return nopWriteCloser{writer}, nil
	case compressGzip:
		return gzip.NewWriter(writer)
	case compressXz:
		return xz.NewWriter(writer)
	case compressZstd:
		return zstd.NewWriter(writer)
	case compressLz4:
		return lz4.NewWriter(writer)
	case compressBzip2:
		// Refused with the options, before the archive was opened.
	}

	return nil, fmt.Errorf("%w: %d", errUnknownCompression, wrap)
}
