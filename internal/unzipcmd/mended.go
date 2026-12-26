package unzipcmd

// A central directory that archive/zip refuses, read header by header as
// Info-ZIP reads it, and given to archive/zip as far as it reads.

import (
	"archive/zip"
	"encoding/binary"
	"fmt"
	"io"
	"iter"
	"math"
	"slices"
)

// How the header at a place in a central directory reads.
const (
	wholeHeader = iota // all of it is there
	noHeader           // the signature is not a header's
	cutHeader          // the file ends in it
)

// block is how many members Info-ZIP reads the headers of before it works
// on them, counting those it can work on: what it says of a header is said
// before the members of its block.
const block = 16384

// header is how the header at a place in the file reads, and how long it
// is when it is whole: its signature, its fixed part, then the name, the
// extra field and the comment it says follow. Where the file has ended the
// header is cut; where it ends within the signature there is no header.
func header(file io.ReaderAt, place int64) (length int64, how int) {
	fixed := make([]byte, headerLength)
	held, _ := file.ReadAt(fixed, place)

	switch {
	case held == 0:
		return 0, cutHeader
	case string(fixed[:min(held, 4)]) != headerSignature:
		return 0, noHeader
	case held < headerLength:
		return 0, cutHeader
	}

	length = headerLength + int64(binary.LittleEndian.Uint16(fixed[28:])) +
		int64(binary.LittleEndian.Uint16(fixed[30:])) + int64(binary.LittleEndian.Uint16(fixed[32:]))

	if _, err := file.ReadAt(make([]byte, 1), place+length-1); err != nil {
		return 0, cutHeader
	}

	return length, wholeHeader
}

// headed reports whether a whole header of the central directory is at a
// place in the file.
func headed(file io.ReaderAt, place int64) bool {
	_, how := header(file, place)

	return how == wholeHeader
}

// signed reports whether a header's signature is at a place in the file.
func signed(file io.ReaderAt, place int64) bool {
	signature := make([]byte, len(headerSignature))
	_, err := file.ReadAt(signature, place)

	return err == nil && string(signature) == headerSignature
}

// fault is what stops a central directory before its end record's count is
// reached, or after it: the status that earns, none when nothing does, and
// the number of the header that does not read, the first being 1. A
// directory that nothing stops is unended when no end record follows it.
type fault struct {
	status  int
	number  uint64
	unended bool
}

// endNote is Info-ZIP's note for a directory that no end record follows.
const endNote = "\nnote:  didn't find end-of-central-dir signature at end of central dir.\n"

// noted is the status of a run on the members, once the note for a
// directory that no end record follows is written, after all else and with
// what Info-ZIP adds to it there: a warning, unless something else happened.
func (f fault) noted(out io.Writer, added string, status int) int {
	if !f.unended {
		return status
	}

	fmt.Fprint(out, endNote, added)

	return worse(status, ExitWarning)
}

// say writes Info-ZIP's words for a header whose signature is not there. A
// header the file ends in has none: Info-ZIP's then name whatever it read
// last.
func (f fault) say(out io.Writer) {
	if f.status == ExitFormat {
		fmt.Fprintf(out, "error:  expected central file header signature not found (file #%d).\n%s", f.number, report)
	}
}

// through is the members in the order Info-ZIP comes to them, the fault
// said on the way where Info-ZIP says it.
func (f fault) through(files []*zip.File, out io.Writer, aside func(*zip.File) error) iter.Seq[*zip.File] {
	return func(yield func(*zip.File) bool) {
		ordered, before := inBlocks(files, aside)

		for i, file := range ordered {
			if i == before {
				f.say(out)
			}

			if !yield(file) {
				return
			}
		}

		if before == len(ordered) {
			f.say(out)
		}
	}
}

// inBlocks is the members in the order Info-ZIP comes to them, and how many
// of them come before it says what stops the directory. It reads the
// headers of a block first, and sets aside there a member it skips for its
// version or its method; then it works on the others. So the members
// skipped come before the others of their block, and what stops the
// directory after them, in the block it stops in: one of no member when
// the block before it is full.
func inBlocks(files []*zip.File, aside func(*zip.File) error) (ordered []*zip.File, before int) {
	ordered = make([]*zip.File, 0, len(files))

	for {
		read, kept := 0, 0
		for ; read < len(files) && kept < block; read++ {
			if aside(files[read]) == nil {
				kept++
			}
		}

		before = len(ordered) + read - kept
		ordered = append(ordered, files[:read]...)

		slices.SortStableFunc(ordered[len(ordered)-read:], func(one, other *zip.File) int {
			switch worked, too := aside(one) == nil, aside(other) == nil; {
			case worked == too:
				return 0
			case too:
				return -1
			default:
				return 1
			}
		})

		if kept < block {
			return ordered, before
		}

		files = files[read:]
	}
}

// mended is an archive's file as far as the headers of its directory read,
// then end records that describe those headers: what archive/zip is given
// in place of a file it refuses.
type mended struct {
	file io.ReaderAt
	cut  int64
	end  []byte
}

func (m mended) ReadAt(buf []byte, place int64) (int, error) {
	done := 0

	if place < m.cut {
		part := buf[:min(int64(len(buf)), m.cut-place)]

		held, err := m.file.ReadAt(part, place)
		if held < len(part) {
			return held, err //nolint:wrapcheck // an io.ReaderAt gives the error of what it reads
		}

		done, place = held, m.cut
	}

	done += copy(buf[done:], m.end[min(place-m.cut, int64(len(m.end))):])
	if done < len(buf) {
		return done, io.EOF
	}

	return done, nil
}

// salvage reads the directory of an archive that archive/zip refuses, from
// where it was found: its headers one by one while they read, as Info-ZIP
// goes through them. It gives the members of those headers, and what
// stopped the reading when that was not the end the end record counts to:
// a header the file ends in, or a signature that is no header's before or
// after the count is reached. An error is archive/zip's, of headers it
// still refuses.
func (e ending) salvage(file io.ReaderAt, found located) (*zip.Reader, fault, error) {
	var count uint64

	end, how := found.at, noHeader

	for !e.empty() {
		length, read := header(file, end)
		if how = read; how != wholeHeader {
			break
		}

		count++
		end += length
	}

	stopped := e.ended(file, count, end)
	if how == cutHeader {
		stopped = fault{status: ExitEnd, number: count + 1}
	}

	view := mended{file: file, cut: end}

	// #nosec G115 -- a length in the file and two places in it: none is negative
	length, offset, place := uint64(end-found.at), uint64(found.at-found.shift), uint64(end)

	// A zip64 end record, whatever the numbers: it holds them all.
	view.end = append(view.end, end64Signature...)
	view.end = binary.LittleEndian.AppendUint64(view.end, end64Length-end64Lead)
	view.end = binary.LittleEndian.AppendUint16(view.end, zip64Version)
	view.end = binary.LittleEndian.AppendUint16(view.end, zip64Version)
	view.end = binary.LittleEndian.AppendUint32(view.end, 0)
	view.end = binary.LittleEndian.AppendUint32(view.end, 0)
	view.end = binary.LittleEndian.AppendUint64(view.end, count)
	view.end = binary.LittleEndian.AppendUint64(view.end, count)
	view.end = binary.LittleEndian.AppendUint64(view.end, length)
	view.end = binary.LittleEndian.AppendUint64(view.end, offset)

	view.end = append(view.end, locatorSignature...)
	view.end = binary.LittleEndian.AppendUint32(view.end, 0)
	view.end = binary.LittleEndian.AppendUint64(view.end, place)
	view.end = binary.LittleEndian.AppendUint32(view.end, 1)

	view.end = append(view.end, endSignature...)
	view.end = binary.LittleEndian.AppendUint32(view.end, 0)
	view.end = binary.LittleEndian.AppendUint16(view.end, math.MaxUint16)
	view.end = binary.LittleEndian.AppendUint16(view.end, math.MaxUint16)
	view.end = binary.LittleEndian.AppendUint32(view.end, math.MaxUint32)
	view.end = binary.LittleEndian.AppendUint32(view.end, math.MaxUint32)
	view.end = binary.LittleEndian.AppendUint16(view.end, 0)

	reader, err := newReader(view, end+int64(len(view.end)))
	if err != nil {
		return nil, fault{}, err // the caller says what is wrong with the archive
	}

	return reader, stopped, nil
}
