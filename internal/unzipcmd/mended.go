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
	"strings"
)

// How the header at a place in a central directory reads.
const (
	wholeHeader = iota // all of it is there
	noHeader           // the signature is not a header's
	cutHeader          // the file ends in it
	cutComment         // the file ends in its comment, or right before it
	cutField           // the file ends in its extra field, or right before it
)

// block is how many members Info-ZIP reads the headers of before it works
// on them, counting those it can work on: what it says of a header is said
// before the members of its block.
const block = 16384

// header is how the header at a place in the file reads, with its fixed
// part, as much as the file has of it, and how long it is when it is
// whole: its signature, its fixed part, then the name, the extra field and
// the comment it says follow. Where the file has ended the header is cut;
// where it ends within the signature there is no header. A header the file
// ends in the comment of is as long as the file has it: Info-ZIP has read
// all it works on its member by. So is one the file ends in the extra
// field of, whose name Info-ZIP has read.
func header(file io.ReaderAt, place int64) (fixed []byte, length int64, how int) {
	fixed = make([]byte, headerLength)
	held, _ := file.ReadAt(fixed, place)

	switch {
	case held == 0:
		return fixed, 0, cutHeader
	case string(fixed[:min(held, 4)]) != headerSignature:
		return fixed, 0, noHeader
	case held < headerLength:
		return fixed, 0, cutHeader
	}

	before, comment := uncommented(fixed), int64(binary.LittleEndian.Uint16(fixed[commentField:]))

	if _, err := file.ReadAt(make([]byte, 1), place+before+comment-1); err == nil {
		return fixed, before + comment, wholeHeader
	}

	if _, err := file.ReadAt(make([]byte, 1), place+before-1); err != nil {
		named := headerLength + int64(binary.LittleEndian.Uint16(fixed[nameField:]))

		if _, err := file.ReadAt(make([]byte, 1), place+named-1); err != nil {
			return fixed, 0, cutHeader
		}

		held, _ = file.ReadAt(make([]byte, before-named), place+named)

		return fixed, named + int64(held), cutField
	}

	held, _ = file.ReadAt(make([]byte, comment), place+before)

	return fixed, before + int64(held), cutComment
}

// uncommented is how long a header is before its comment: its fixed part,
// its name and its extra field.
func uncommented(fixed []byte) int64 {
	return headerLength + int64(binary.LittleEndian.Uint16(fixed[nameField:])) +
		int64(binary.LittleEndian.Uint16(fixed[nameField+2:]))
}

// headed reports whether a whole header of the central directory is at a
// place in the file.
func headed(file io.ReaderAt, place int64) bool {
	_, _, how := header(file, place)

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
// One the file ends in the comment of a header stops after that header,
// whose member is worked on. One the file ends in the extra field of a
// header stops at that header, which has a name and no member.
type fault struct {
	status  int
	number  uint64
	unended bool
	comment bool
	field   bool
	name    string
}

// unfielded is what stops a directory at a header the file ends in the
// extra field of, by the header's fixed part and the length the file has
// of it: an error when the file has some of the field, and the status of a
// file that ends too soon when it has none, as Info-ZIP tells them apart.
// Its name ends at its first NUL, as Info-ZIP's does.
func unfielded(file io.ReaderAt, place int64, fixed []byte, length int64) fault {
	name := make([]byte, binary.LittleEndian.Uint16(fixed[nameField:]))
	_, _ = file.ReadAt(name, place+headerLength)

	status := ExitEnd
	if length > headerLength+int64(len(name)) {
		status = ExitError
	}

	named, _, _ := strings.Cut(string(name), "\x00")

	return fault{status: status, field: true, name: named}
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

// say writes Info-ZIP's words for a header whose signature is not there,
// and for one the file ends in the extra field of, by its name, which
// Info-ZIP does not say when it lists. A header the file ends in before
// that has none: Info-ZIP's then name whatever it read last.
func (f fault) say(out io.Writer, listing bool) {
	switch {
	case f.status == ExitFormat:
		fmt.Fprintf(out, "error:  expected central file header signature not found (file #%d).\n%s", f.number, report)
	case f.field && !listing:
		fmt.Fprintf(out, "%s:  bad extra field length (central)\n", f.name)
	}
}

// through is those of the archive's members, which are in its order, in
// the order Info-ZIP comes to them, with what it says of the directory on
// the way, where it says it. It reads the headers of a block first, those
// of members nobody asked for too: there it says of a header that its
// zip64 field is too short, a warning, and sets aside a member it skips
// for its version or its method; then it works on the others. So the
// members skipped come before the others of their block, and what stops
// the directory after them, in the block it stops in: one of no member
// when the block before it is full.
func (a *archive) through(files []*zip.File, out io.Writer, status *int) iter.Seq[*zip.File] {
	return func(yield func(*zip.File) bool) {
		headers := &reading{headers: a.File, asked: files, short: a.short}

		for last := false; !last; {
			kept, going := headers.block(a.aside, out, status, yield)
			if !going {
				return
			}

			if last = len(kept) < block; last {
				a.fault.say(out, false)
			}

			for _, member := range kept {
				if !yield(member) {
					return
				}
			}
		}
	}
}

// reading is how far Info-ZIP has read the headers of a directory: what
// it has not come to, of the members asked for, which are in the
// directory's order, and of the headers whose zip64 field is too short, and
// how many headers it has read.
type reading struct {
	headers []*zip.File
	asked   []*zip.File
	short   []int
	read    int
}

// done reports whether every header is read.
func (r *reading) done() bool {
	return r.read == len(r.headers)
}

// block reads the headers of a block: until those of 16384 members to
// work on are read, which it gives, or to the last. A member that is set
// aside is yielded there, and the walk is over when that says so; what a
// header earns raises the status.
func (r *reading) block(
	aside func(*zip.File) error, out io.Writer, status *int, yield func(*zip.File) bool,
) (kept []*zip.File, going bool) {
	for !r.done() && len(kept) < block {
		member, earned := r.next(out)
		*status = worse(*status, earned)

		switch {
		case member == nil:
		case aside(member) == nil:
			kept = append(kept, member)
		case !yield(member):
			return nil, false
		}
	}

	return kept, true
}

// next reads a header: it says of one whose zip64 field is too short what
// Info-ZIP says, and gives the status that earns, a warning, with the
// header's member when that one was asked for.
func (r *reading) next(out io.Writer) (member *zip.File, status int) {
	if len(r.short) > 0 && r.short[0] == r.read {
		fmt.Fprint(out, shortField)

		r.short, status = r.short[1:], ExitWarning
	}

	if len(r.asked) > 0 && r.asked[0] == r.headers[r.read] {
		member, r.asked = r.asked[0], r.asked[1:]
	}

	r.read++

	return member, status
}

// mended is an archive's file as far as the headers of its directory read,
// then end records that describe those headers: what archive/zip is given
// in place of a file it refuses. It refuses a header whose zip64 field is
// too short for what the header leaves to it: the headers at those places,
// which are in order, leave it nothing here, and their numbers are read
// apart. It refuses a header the file ends in the comment of: the header
// at that place says here that its comment is as long as the file has it.
type mended struct {
	file io.ReaderAt
	cut  int64
	end  []byte
	wide []int64
	last int64
	held []byte
}

func (m mended) ReadAt(buf []byte, place int64) (int, error) {
	done := 0

	if place < m.cut {
		part := buf[:min(int64(len(buf)), m.cut-place)]

		held, err := m.file.ReadAt(part, place)
		m.blank(part[:held], place)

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

// blank writes zeros over the two lengths and the offset of the headers
// that leave one to a zip64 field, in what was read at a place, and the
// length the file has of its comment over the one the last header gives,
// when the file ends in that comment.
func (m mended) blank(buf []byte, place int64) {
	for index, value := range m.held {
		if at := m.last + commentField + int64(index) - place; at >= 0 && at < int64(len(buf)) {
			buf[at] = value
		}
	}

	first, _ := slices.BinarySearch(m.wide, place-headerLength)

	for _, header := range m.wide[first:] {
		if header >= place+int64(len(buf)) {
			return
		}

		for _, numbers := range [][2]int64{{20, 28}, {42, 46}} {
			from, to := max(header+numbers[0], place), min(header+numbers[1], place+int64(len(buf)))
			if from < to {
				clear(buf[from-place : to-place])
			}
		}
	}
}

// salvage reads the directory of an archive that archive/zip refuses, from
// where it was found: its headers one by one while they read, as Info-ZIP
// goes through them. It gives the members of those headers, and what
// stopped the reading when that was not the end the end record counts to:
// a header the file ends in, named when it ends in its extra field, or a
// signature that is no header's before or after the count is reached. The
// header the file ends in the comment of is the last one read, and its
// member is one of them. An error is archive/zip's, of headers it still
// refuses.
func (e ending) salvage(file io.ReaderAt, found located) (*zip.Reader, fault, error) {
	var (
		count uint64
		field fault
	)

	view := mended{file: file}
	end, how := found.at, noHeader

	for !e.empty() && how != cutComment {
		fixed, length, read := header(file, end)
		if how = read; how == cutField {
			field = unfielded(file, end, fixed, length)
		}

		if how != wholeHeader && how != cutComment {
			break
		}

		if wide(fixed) {
			view.wide = append(view.wide, end)
		}

		if how == cutComment {
			// #nosec G115 -- less than the sixteen bits the header gives its comment
			view.last, view.held = end, binary.LittleEndian.AppendUint16(nil, uint16(length-uncommented(fixed)))
		}

		count++
		end += length
	}

	stopped := e.ended(file, count, end)

	switch how {
	case cutHeader, cutComment:
		stopped = fault{status: ExitEnd, number: count + 1, comment: how == cutComment}
	case cutField:
		stopped = field
	}

	view.cut = end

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
