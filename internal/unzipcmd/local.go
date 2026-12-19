package unzipcmd

// A member's local header, which Info-ZIP reads the member by and
// archive/zip keeps to itself.

import (
	"archive/zip"
	"bufio"
	"cmp"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"iter"
	"math"
	"strings"
)

// A local header: its signature, and how long it is before its name; the
// zip64 field of a header; and the flag of a header whose CRC and sizes
// follow the data.
const (
	localSignature = "PK\x03\x04"
	localLength    = 30
	zip64Field     = 1
	descriptorFlag = 0x8
)

// mismatched is Info-ZIP's two lines for a member whose local header has
// another name than its header in the central directory.
const mismatched = "%s:  mismatching \"local\" filename (%s),\n" +
	"         continuing with \"central\" filename version\n"

// unequal is Info-ZIP's two lines for a stored member whose local header
// gives its data another length than the data has.
const unequal = "%s:  ucsize %d <> csize %d for STORED entry\n" +
	"         continuing with \"compressed\" size value\n"

// keyLength is how many bytes of an encrypted member's data are not its
// own.
const keyLength = 12

// shortField is Info-ZIP's line for a local header whose zip64 field ends
// before a length the header leaves to it.
const shortField = "warning:  extra field (type: 0x0001) corrupt.  Continuing...\n"

// What Info-ZIP says of a member whose local header does not read: where it
// is not found, after the member's number among those worked on; and of a
// name or an extra field the file ends in, with a name.
const (
	misplaced = "bad zipfile offset (%s):  %d"
	headless  = "bad local header"
	overlong  = "%s:  bad %s length (local)"
)

// unread is a local header that does not read: Info-ZIP's line for it,
// which follows the member's number when it is numbered, and the status it
// earns.
type unread struct {
	line     string
	numbered bool
	status   int
}

func (u *unread) Error() string {
	return u.line
}

// errUnknown is Info-ZIP's words for a member whose local header names a
// method there is no decompressor for, where the central directory names
// one there is.
var errUnknown = errors.New("unknown compression method")

// errInflate is Info-ZIP's words for deflated data that is no deflate
// stream, or not a whole one.
var errInflate = errors.New("invalid compressed data to inflate")

// uninflated is Info-ZIP's line for such data after the line that names
// its member, which it ends; uninflatedQuietly, the line where none named
// it: the words, then the name.
const (
	uninflated        = "\n  error:  %v\n"
	uninflatedQuietly = "  error:  %v %s\n"
)

// window is how much of a member's data Info-ZIP holds before it writes
// it.
const window = 1 << 16

// localHeader is what a member's local header says of it: its name, its
// method, the CRC of its data, how many bytes of the archive hold that
// data and how many it is once read, and where it begins; and whether its
// zip64 field ends before a length the header leaves to it.
type localHeader struct {
	name   string
	method uint16
	crc    uint32
	packed uint64
	plain  uint64
	data   int64
	short  bool
}

// local reads a member's local header, where the central directory puts
// it. The CRC and the two lengths are the central directory's when the
// local header's own flags leave them to what follows the data, as
// Info-ZIP takes them; a length of thirty-two ones is in the header's
// zip64 field, the data's own first, and stays what it is from the first
// one that field is too short for. The field is its own bytes: Info-ZIP
// goes on into those of the field after it.
func (a *archive) local(member *zip.File) (localHeader, error) {
	if a.places == nil {
		a.places = a.locals()
	}

	place, known := a.places[member]
	if !known {
		return localHeader{}, zip.ErrFormat
	}

	fixed, rest, err := a.header(member, place)
	if err != nil {
		return localHeader{}, err
	}

	name := int(binary.LittleEndian.Uint16(fixed[26:]))
	read := localHeader{
		name:   string(rest[:name]),
		method: binary.LittleEndian.Uint16(fixed[8:]),
		crc:    binary.LittleEndian.Uint32(fixed[14:]),
		packed: uint64(binary.LittleEndian.Uint32(fixed[18:])),
		plain:  uint64(binary.LittleEndian.Uint32(fixed[22:])),
		data:   place + localLength + int64(len(rest)),
	}

	if binary.LittleEndian.Uint16(fixed[6:])&descriptorFlag != 0 {
		read.crc, read.packed, read.plain = member.CRC32, member.CompressedSize64, member.UncompressedSize64

		return read, nil
	}

	field, found := wideField(rest[name:])

	for _, length := range []*uint64{&read.plain, &read.packed} {
		if *length != math.MaxUint32 || !found {
			continue
		}

		if len(field) < 8 {
			read.short = true

			break
		}

		*length, field = binary.LittleEndian.Uint64(field), field[8:]
	}

	return read, nil
}

// header reads a member's local header at its place: the thirty bytes
// every one has, then its name and its extra field. One that is not there,
// or not whole, is unread, in the words Info-ZIP has for where its own
// reading stops: a place in a block of the file that is past its end, a
// place past its end, no signature, and a file that ends in the header, in
// the name or in the extra field.
//
// Where the file ends in what it reads, Info-ZIP goes on with the bytes it
// read last time: it finds a signature in the three bytes of one, reads
// what is missing of a header from the one before, and names the member
// before. None of that is followed.
func (a *archive) header(member *zip.File, place int64) (fixed, rest []byte, err error) {
	switch block := place &^ (sought - 1); {
	case place < 0:
		return nil, nil, zip.ErrFormat
	case block >= a.length:
		return nil, nil, &unread{fmt.Sprintf(misplaced, "lseek", block), true, ExitFormat}
	case place >= a.length:
		return nil, nil, &unread{fmt.Sprintf(misplaced, "EOF", place), true, ExitFormat}
	}

	fixed = make([]byte, localLength)

	there, err := a.file.ReadAt(fixed, place)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, err //nolint:wrapcheck // worded by the caller
	}

	// Fewer than four bytes of one are none: what was not read is zeros.
	if string(fixed[:len(localSignature)]) != localSignature {
		return nil, nil, &unread{fmt.Sprintf(misplaced, "local header sig", place), true, ExitError}
	}

	if there < localLength {
		return nil, nil, &unread{headless, true, ExitEnd}
	}

	name := int(binary.LittleEndian.Uint16(fixed[26:]))
	rest = make([]byte, name+int(binary.LittleEndian.Uint16(fixed[28:])))

	there, err = a.file.ReadAt(rest, place+localLength)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, err //nolint:wrapcheck // worded by the caller
	}

	switch {
	case there < name:
		return nil, nil, &unread{fmt.Sprintf(overlong, member.Name, "filename"), false, ExitEnd}
	case there == len(rest):
		return fixed, rest, nil
	}

	// The field is said of the name the local header has, and a field that
	// is there in part is another status than one of which nothing is.
	status := ExitError
	if there == name {
		status = ExitEnd
	}

	local, _, _ := strings.Cut(string(rest[:name]), "\x00")

	return nil, nil, &unread{fmt.Sprintf(overlong, cmp.Or(local, member.Name), "extra field"), false, status}
}

// read is those of the members whose local header reads, each after what
// Info-ZIP says of its header, and of the others, on that stream; the
// status is raised to what that earns.
func (a *archive) read(members iter.Seq[*zip.File], out io.Writer, status *int) iter.Seq[*zip.File] {
	return func(yield func(*zip.File) bool) {
		for member := range members {
			earned, readable := a.checked(member, out)
			*status = worse(*status, earned)

			if readable && !yield(member) {
				return
			}
		}
	}
}

// checked says what Info-ZIP says of a member's local header before it
// reads the member's data, and is the status that earns, and whether there
// is data to read. A local header that does not read is an error in the
// line Info-ZIP has for it, and the end of the member: its data is not
// looked for, whatever the member is. Of one that reads, the lines are for
// its zip64 field, its name and then its lengths, a warning for any of the
// three. Nothing is said of a member set aside by its central header, whose
// local header Info-ZIP does not read, and which it does not count: the
// number in a line is the member's among the others.
func (a *archive) checked(member *zip.File, out io.Writer) (status int, readable bool) {
	if a.aside(member) != nil {
		return ExitOK, true
	}

	a.worked++

	read, err := a.local(member)

	var gone *unread

	switch {
	case errors.As(err, &gone):
		if gone.numbered {
			fmt.Fprintf(out, "file #%d:  ", a.worked)
		}

		fmt.Fprintln(out, gone.line)

		return gone.status, false
	case err != nil:
		return ExitOK, true
	}

	if read.short {
		fmt.Fprint(out, shortField)

		status = ExitWarning
	}

	return worse(status, worse(named(member, read, out), sized(member, read, out))), true
}

// named says Info-ZIP's two lines when a member's local header gives it
// another name than the directory does, and is the status that earns: a
// warning. Both names end at their first NUL byte, and a local header with
// no name at all gives none to compare.
func named(member *zip.File, read localHeader, out io.Writer) int {
	local, _, _ := strings.Cut(read.name, "\x00")
	if read.name == "" || local == member.Name {
		return ExitOK
	}

	fmt.Fprintf(out, mismatched, member.Name, local)

	return ExitWarning
}

// sized says Info-ZIP's two lines when a local header that gives a member
// as stored gives its data another length than the data has, and is the
// status that earns: a warning. An encrypted member's data is the shorter
// by its key, and of fewer bytes than a key that is a length below zero,
// which Info-ZIP writes as the number it wraps to.
func sized(member *zip.File, read localHeader, out io.Writer) int {
	if read.method != zip.Store {
		return ExitOK
	}

	held := read.packed
	if member.Flags&encryptedFlag != 0 {
		held -= keyLength
	}

	if read.plain == held {
		return ExitOK
	}

	fmt.Fprintf(out, unequal, member.Name, read.plain, held)

	return ExitWarning
}

// supported is whether there is a decompressor for a method.
func supported(method uint16) bool {
	return method == zip.Store || method == zip.Deflate
}

// aside is why Info-ZIP sets a member aside by its central header alone,
// and nil for a member it works on: the version of the format the member
// needs, which Info-ZIP looks at first, or its method. Between the two, a
// member that needs VMS is one Info-ZIP asks about where it asks, and sets
// aside without an answer: there is none here.
func (a *archive) aside(member *zip.File) error {
	needed, can, system := member.ReaderVersion&versionByte, uint16(canDo), "PK"

	vms := member.ReaderVersion>>8 == vmsHost
	if vms {
		can, system = canDoVMS, "VMS"
	}

	if needed > can {
		return versionError{needed: needed, can: can, system: system}
	}

	if vms && a.asks {
		return errQuestion
	}

	if !supported(member.Method) {
		return methodError(member.Method)
	}

	return nil
}

// inflater is a flate reader, which takes the next stream to inflate.
type inflater interface {
	io.Reader
	flate.Resetter
}

// stream is a member's data, read as its local header says: by the method
// and over the bytes that header gives, as Info-ZIP reads it, whatever the
// central directory says of them. Its end is an error when the data is not
// what the CRC says: errCRC with the two values, as Info-ZIP writes them.
// Data that stops inflating is errInflate. Its plain length is the one that
// header gives it, which the data may not have, or what it holds when it is
// stored.
type stream struct {
	data   io.Reader
	method uint16
	sum    hash.Hash32
	want   uint32
	plain  uint64
}

func (s *stream) Read(buf []byte) (int, error) {
	if s.data == nil {
		return 0, errUnknown
	}

	held, err := s.data.Read(buf)
	_, _ = s.sum.Write(buf[:held]) // a hash never fails to write

	if errors.Is(err, io.EOF) && s.sum.Sum32() != s.want {
		return held, fmt.Errorf("%w %08x  (should be %08x)", errCRC, s.sum.Sum32(), s.want)
	}

	// An error of the archive's own file is neither: it stays what it is.
	var corrupt flate.CorruptInputError
	if errors.As(err, &corrupt) || errors.Is(err, io.ErrUnexpectedEOF) {
		return held, errInflate
	}

	return held, err //nolint:wrapcheck // an io.Reader gives the error of what it reads
}

// content opens a member's data. A member set aside by its central header
// is refused here, and an encrypted one, which would read as garbage:
// Info-ZIP skips both by that header, and sets aside first. A local header
// that names a method with no decompressor is an error of the data's first
// read, once the member's file is made, as it is to Info-ZIP.
//
// One member's data is read at a time: the inflater is the archive's, and
// the next member takes it.
func (a *archive) content(member *zip.File) (*stream, error) {
	if err := a.aside(member); err != nil {
		return nil, err
	}

	if member.Flags&encryptedFlag != 0 {
		return nil, errPassword
	}

	read, err := a.local(member)
	if err != nil {
		return nil, fmt.Errorf("cannot open entry: %w", err)
	}

	data := &stream{method: read.method, sum: crc32.NewIEEE(), want: read.crc, plain: read.plain}
	packed := io.NewSectionReader(a.file, read.data, int64(min(read.packed, math.MaxInt64)))

	// Any other method is the error of the first read.
	switch read.method {
	case zip.Store:
		// As long as what it holds, whatever its header says it is.
		data.data, data.plain = packed, read.packed
	case zip.Deflate:
		data.data = a.inflate(packed)
	}

	return data, nil
}

// inflate is those bytes inflated, by the archive's flate reader once
// there is one.
func (a *archive) inflate(packed io.Reader) io.Reader {
	if a.inflater != nil {
		_ = a.inflater.Reset(packed, nil) // the error is a dictionary's, and there is none

		return a.inflater
	}

	fresh := flate.NewReader(packed)
	if kept, ok := fresh.(inflater); ok {
		a.inflater = kept
	}

	return fresh
}

// locals is where each member's local header is: the offset its header in
// the central directory gives, moved as every offset of the archive is.
// The directory is read header by header from where it was found, in the
// order archive/zip gives the members in; where a header does not read,
// the members from it on have no place.
func (a *archive) locals() map[*zip.File]int64 {
	places := make(map[*zip.File]int64, len(a.File))
	directory := bufio.NewReader(io.NewSectionReader(a.file, a.found.at, math.MaxInt64-a.found.at))
	fixed := make([]byte, headerLength)

	for _, member := range a.File {
		if _, err := io.ReadFull(directory, fixed); err != nil || string(fixed[:4]) != headerSignature {
			break
		}

		name := int(binary.LittleEndian.Uint16(fixed[28:]))
		extra := int(binary.LittleEndian.Uint16(fixed[30:]))
		rest := make([]byte, name+extra+int(binary.LittleEndian.Uint16(fixed[32:])))

		if _, err := io.ReadFull(directory, rest); err != nil {
			break
		}

		if offset, known := offset64(fixed, rest[name:name+extra]); known {
			places[member] = offset + a.found.shift
		}
	}

	return places
}

// offset64 is the offset of a member's local header as its header in the
// central directory gives it: in thirty-two bits, or when those are all
// ones in the header's zip64 field, after the two sizes that are there for
// the same reason. A header that leaves it to a field it does not have
// gives the thirty-two ones, as it does to Info-ZIP.
func offset64(fixed, extra []byte) (int64, bool) {
	offset := binary.LittleEndian.Uint32(fixed[42:])
	if offset != math.MaxUint32 {
		return int64(offset), true
	}

	field, _ := wideField(extra)

	// The sizes come first, each when its thirty-two bits are all ones.
	for _, at := range []int{24, 20} {
		if binary.LittleEndian.Uint32(fixed[at:]) == math.MaxUint32 && len(field) >= 8 {
			field = field[8:]
		}
	}

	if len(field) < 8 {
		return math.MaxUint32, true
	}

	wide := binary.LittleEndian.Uint64(field)
	if wide > math.MaxInt64 {
		return 0, false
	}

	return int64(wide), true
}

// wideField is what the first zip64 field among a header's extra ones
// holds, and whether there is one: it may hold nothing.
func wideField(extra []byte) ([]byte, bool) {
	for len(extra) >= 4 {
		tag, size := binary.LittleEndian.Uint16(extra), int(binary.LittleEndian.Uint16(extra[2:]))
		if size > len(extra)-4 {
			break
		}

		if tag == zip64Field {
			return extra[4 : 4+size], true
		}

		extra = extra[4+size:]
	}

	return nil, false
}
