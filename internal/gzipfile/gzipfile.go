// Package gzipfile reads a gzip file as gzip does: one member after
// another, zeros after the last taken for padding, and anything else there
// for trailing garbage.
package gzipfile

import (
	"bufio"
	"io"

	kgzip "github.com/klauspost/compress/gzip"
)

// A member begins with magic and the byte of its format: gzip's own, or one
// of the four older ones gzip reads.
const (
	magic    = 0x1f
	deflate  = 0x8b
	oldGzip  = 0x9e
	pack     = 0x1e
	compress = 0x9d
	lzh      = 0xa0
)

// begins reports whether head, the next bytes of the input, begins a member:
// gzip's two bytes, or those of its old format, pack, compress or lzh, which
// are not read here and are left to the decoder to refuse. The first byte
// where the input ends begins one too, cut short there.
func begins(head []byte) bool {
	if len(head) == 0 || head[0] != magic {
		return false
	}

	if len(head) == 1 {
		return true
	}

	switch head[1] {
	case deflate, oldGzip, pack, compress, lzh:
		return true
	default:
		return false
	}
}

// members is a gzip file read one member at a time: what follows the last
// and does not begin another is trailing garbage, where a reader of the
// whole file takes it for a member that fails.
type members struct {
	source  *bufio.Reader
	member  *kgzip.Reader
	garbage error
}

// NewReader reads r's members one after another. Once the last is read,
// Read answers io.EOF where the input ends, after zeros or not, and
// garbage where it goes on with anything else: the data read stands
// either way, and what garbage is worth is the caller's to say: a nil one
// ends the reading as the input's end does. The error is the first member's
// header's.
func NewReader(r io.Reader, garbage error) (io.ReadCloser, error) {
	// A nil error from next would be a member to read, and there is none.
	if garbage == nil {
		garbage = io.EOF
	}

	// One buffer under every member: a member's own would take the bytes
	// after it along.
	source := bufio.NewReader(r)

	member, err := kgzip.NewReader(source)
	if err != nil {
		return nil, err //nolint:wrapcheck // the decoder's words are the diagnostic
	}

	member.Multistream(false)

	return &members{source: source, member: member, garbage: garbage}, nil
}

func (m *members) Read(p []byte) (int, error) {
	for {
		n, err := m.member.Read(p)
		if n > 0 {
			// The member keeps an error it had with these bytes for the
			// next read.
			return n, nil
		}

		// A member ends with io.EOF itself: an error that wraps it is the
		// failure of what was read.
		if err != io.EOF { //nolint:errorlint // by identity, as above
			return 0, err //nolint:wrapcheck // the decoder's words are the diagnostic
		}

		if err := m.next(); err != nil {
			return 0, err
		}
	}
}

func (m *members) Close() error {
	return m.member.Close() //nolint:wrapcheck // the decoder's words are the diagnostic
}

// next starts the member the input goes on with. It answers io.EOF where
// the input ends, after zeros or not: gzip takes zeros after a member for
// padding, of a tape's block say, and says nothing of them. It answers
// garbage where the input goes on with bytes no member begins with, the
// first of a member's two before a byte that is not the second among them,
// or with anything at all after zeros: padding ends the members.
func (m *members) next() error {
	head, err := m.source.Peek(2)
	if len(head) == 0 {
		return err //nolint:wrapcheck // io.EOF is the reader's contract
	}

	if head[0] == 0 {
		for {
			padding, err := m.source.ReadByte()
			if err != nil {
				return err //nolint:wrapcheck // io.EOF is the reader's contract
			}

			if padding != 0 {
				return m.garbage
			}
		}
	}

	if !begins(head) {
		return m.garbage
	}

	if err := m.member.Reset(m.source); err != nil {
		return err //nolint:wrapcheck // the decoder's words are the diagnostic
	}

	m.member.Multistream(false)

	return nil
}
