package unzipcmd

// A member's local header, which Info-ZIP reads the member by and
// archive/zip keeps to itself.

import (
	"archive/zip"
	"bufio"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"iter"
	"math"
	"slices"
	"strings"

	"github.com/forkcloser/go-compress/internal/implode"
	"github.com/forkcloser/go-compress/internal/inflate"
	"github.com/forkcloser/go-compress/internal/shrink"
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

// shortField is Info-ZIP's line for a header whose zip64 field ends before
// a number the header leaves to it.
const shortField = "warning:  extra field (type: 0x0001) corrupt.  Continuing...\n"

// What Info-ZIP says of a member whose local header does not read: where it
// is not found, after the member's number among those worked on; and of a
// name or an extra field the file ends in, with a name.
const (
	misplaced = "bad zipfile offset (%s):  %d"
	headless  = "bad local header"
	overlong  = "%s:  bad %s length (local)"
)

// recompensating is what Info-ZIP says when it looks for a local header
// again with the offsets moved another way.
const recompensating = "  (attempting to re-compensate)\n"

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

// errUnshrink is the same of shrunk data, in Info-ZIP's words for that.
var errUnshrink error = otherwise("invalid compressed data to unshrink")

// errExplode is the same of imploded data.
var errExplode error = otherwise("invalid compressed data to explode")

// errLacking is errInflate for a block whose literal and length codes are
// less than a whole code: Info-ZIP notes it before those words, where it
// is not quiet.
var errLacking error = otherwise("invalid compressed data to inflate")

// otherwise is an errInflate of another kind: in the words of another
// method, or one Info-ZIP has a note for.
type otherwise string

func (o otherwise) Error() string {
	return string(o)
}

func (otherwise) Is(target error) bool {
	return target == errInflate
}

// uninflated is Info-ZIP's line for such data after the line that names
// its member, which it ends, after its note if it has one for the data;
// uninflatedQuietly, the line where none named it: the words, then the
// name.
const (
	uninflated        = "%s\n  error:  %v\n"
	uninflatedQuietly = "  error:  %v %s\n"
)

// note is what Info-ZIP writes of data that does not inflate before its
// words for it, on the line that names the member: nothing, but for
// errLacking.
func note(err error) string {
	if errors.Is(err, errLacking) {
		return "(incomplete l-tree)  "
	}

	return ""
}

// misfit is imploded data that gave the member's bytes from another number
// of its own than the member holds. To Info-ZIP fewer is a warning, after
// which the CRC says what it says of any data: sum is that. More is an
// error, after which it says nothing.
type misfit struct {
	used, plain, packed uint64
	sum                 error
}

func (m *misfit) Error() string {
	return fmt.Sprintf("%d bytes required to uncompress to %d bytes; supposed to require %d bytes",
		m.used, m.plain, m.packed)
}

// misfitted is Info-ZIP's two lines for such data: what begins them, the
// kind, the three numbers with the margin of the second line between them,
// and what ends them.
const misfitted = "%s  %s:  %d bytes required to uncompress to %d bytes;\n    %s      supposed to require %d bytes%s\n"

// status is what such data makes of a run: a warning, or an error.
func (m *misfit) status() int {
	if m.used > m.packed {
		return ExitError
	}

	return ExitWarning
}

// said is Info-ZIP's two lines for such data: after the line that names
// its member, which they end, or, quietly, where none named it, with the
// name at their end.
func (m *misfit) said(quietly bool, name string) string {
	kind, margin := "warning", "  "
	if m.used > m.packed {
		kind, margin = "error", ""
	}

	before, after := "\n", "."
	if quietly {
		before, after = "", " ["+name+"]"
	}

	return fmt.Sprintf(misfitted, before, kind, m.used, m.plain, margin, m.packed, after)
}

// kept reports whether an error of a member's data leaves what was written
// of it, as Info-ZIP leaves it: one of the data itself, not of reading or
// writing it.
func kept(err error) bool {
	_, fit := errors.AsType[*misfit](err)

	return fit || errors.Is(err, errCRC) || errors.Is(err, errInflate)
}

// window is how much of a member's data Info-ZIP holds before it writes
// it.
const window = 1 << 16

// localHeader is what a member's local header says of it: its name, its
// flags, its method, the CRC of its data, how many bytes of the archive hold
// that data and how many it is once read, and where it begins; and whether
// its zip64 field ends before a length the header leaves to it.
type localHeader struct {
	name   string
	flags  uint16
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
	place, known := a.heads[member]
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
		flags:  binary.LittleEndian.Uint16(fixed[6:]),
		method: binary.LittleEndian.Uint16(fixed[8:]),
		crc:    binary.LittleEndian.Uint32(fixed[14:]),
		packed: uint64(binary.LittleEndian.Uint32(fixed[18:])),
		plain:  uint64(binary.LittleEndian.Uint32(fixed[22:])),
		data:   place + localLength + int64(len(rest)),
	}

	if read.flags&descriptorFlag != 0 {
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
	fixed = make([]byte, localLength)

	there, err := a.file.ReadAt(fixed, place)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, err //nolint:wrapcheck // worded by the caller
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

	status, found := a.find(member, out)
	if !found {
		return status, false
	}

	read, err := a.local(member)

	var gone *unread

	switch {
	case errors.As(err, &gone):
		if gone.numbered {
			fmt.Fprintf(out, "file #%d:  ", a.worked)
		}

		fmt.Fprintln(out, gone.line)

		return worse(status, gone.status), false
	case err != nil:
		return status, true
	}

	if read.short {
		fmt.Fprint(out, shortField)

		status = worse(status, ExitWarning)
	}

	return worse(status, worse(named(member, read, out), sized(member, read, out))), true
}

// find looks for a member's local header as Info-ZIP does, says what it
// says on the way, and is the status that earns and whether a header is
// there. The place is the offset the directory gives, moved as far as the
// end record misplaces the directory. Where no header is there, and the
// member is the first worked on, the offsets are tried as they are
// written, and stay so for the members after it; where one of those has
// no header either, they are moved again, and stay moved. No other member
// is looked for twice.
func (a *archive) find(member *zip.File, out io.Writer) (status int, found bool) {
	if a.places == nil {
		a.places, a.heads, a.moved = a.locals(), make(map[*zip.File]int64, len(a.File)), a.found.shift
	}

	offset, known := a.places[member]
	if !known {
		return ExitOK, true
	}

	place := offset + a.moved

	if place < 0 {
		fmt.Fprintf(out, beforeStart, a.file.Name(), report)

		if a.worked != 1 || a.moved == 0 {
			return ExitFormat, false
		}

		fmt.Fprint(out, recompensating)

		a.undone, a.moved, place, status = a.moved, 0, offset, ExitError

		if place < 0 {
			fmt.Fprintf(out, beforeStart, a.file.Name(), report)

			return ExitFormat, false
		}
	}

	gone := a.unheaded(place)
	if gone == nil {
		a.heads[member] = place

		return status, true
	}

	fmt.Fprintf(out, "file #%d:  %s\n", a.worked, gone.line)

	// A place the file does not reach is not tried again.
	if gone.status != ExitError || !a.again() {
		return gone.status, false
	}

	fmt.Fprint(out, recompensating)

	if a.moved != 0 {
		a.undone, a.moved = a.moved, 0
	} else {
		a.moved = a.undone
	}

	second := offset + a.moved
	if second < 0 {
		fmt.Fprintf(out, beforeStart, a.file.Name(), report)

		return ExitFormat, false
	}

	// Of the second place Info-ZIP says the first: the number in its line
	// is the one it has already given.
	switch missing := a.unheaded(second); {
	case missing == nil:
		a.heads[member] = second

		return ExitError, true
	case missing.status == ExitError:
		fmt.Fprintf(out, "file #%d:  %s\n", a.worked, gone.line)
	default:
		fmt.Fprintf(out, "file #%d:  "+misplaced+"\n", a.worked, "EOF", place)
	}

	return ExitFormat, false
}

// again is whether Info-ZIP looks a second time for a local header it did
// not find: for the first member worked on when the offsets are moved, and
// for a later one when they were and are not any more.
func (a *archive) again() bool {
	if a.moved != 0 {
		return a.worked == 1
	}

	return a.undone != 0
}

// unheaded is Info-ZIP's line for a place where it finds no local header,
// or nothing where there is one: a place in a block of the file that is
// past its end or does not read, a place past its end, no signature.
func (a *archive) unheaded(place int64) *unread {
	switch block := place &^ (sought - 1); {
	case block >= a.length:
		return &unread{fmt.Sprintf(misplaced, "lseek", block), true, ExitFormat}
	case place >= a.length:
		return &unread{fmt.Sprintf(misplaced, "EOF", place), true, ExitFormat}
	}

	// Fewer than four bytes of one are none: what was not read is zeros.
	signature := make([]byte, len(localSignature))

	switch _, err := a.file.ReadAt(signature, place); {
	case err != nil && !errors.Is(err, io.EOF):
		return &unread{fmt.Sprintf(misplaced, "lseek", place&^(sought-1)), true, ExitFormat}
	case string(signature) != localSignature:
		return &unread{fmt.Sprintf(misplaced, "local header sig", place), true, ExitError}
	}

	return nil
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

// The methods archive/zip has no name for: a member that is shrunk, one
// that is imploded, and one written by Deflate64.
const (
	shrunk   uint16 = 1
	imploded uint16 = 6
	enhanced uint16 = 9
)

// supported is whether there is a decompressor for a method.
func supported(method uint16) bool {
	switch method {
	case zip.Store, shrunk, imploded, zip.Deflate, enhanced:
		return true
	}

	return false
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

// stream is a member's data, read as its local header says: by the method
// and over the bytes that header gives, as Info-ZIP reads it, whatever the
// central directory says of them. Its end is an error when the data is not
// what the CRC says: errCRC with the two values, as Info-ZIP writes them.
// Data that stops inflating is errInflate, shrunk data that is none
// errUnshrink, and imploded data that is none errExplode; imploded data
// that needed another number of bytes than the header gives it ends as a
// misfit. Its plain length is the one that header gives it, which the data
// may not have, or what it holds when it is stored.
type stream struct {
	data   io.Reader
	method uint16
	sum    hash.Hash32
	want   uint32
	plain  uint64
	packed uint64
}

func (s *stream) Read(buf []byte) (int, error) {
	if s.data == nil {
		return 0, errUnknown
	}

	held, err := s.data.Read(buf)
	_, _ = s.sum.Write(buf[:held]) // a hash never fails to write

	// An error of the archive's own file is none of these: it stays what
	// it is.
	switch {
	case errors.Is(err, io.EOF):
		return held, s.ended()
	case errors.Is(err, shrink.ErrCorrupt):
		return held, errUnshrink
	case errors.Is(err, implode.ErrCorrupt):
		return held, errExplode
	case errors.Is(err, inflate.ErrIncomplete):
		return held, errLacking
	case errors.Is(err, inflate.ErrCorrupt), errors.Is(err, io.ErrUnexpectedEOF):
		return held, errInflate
	}

	return held, err //nolint:wrapcheck // an io.Reader gives the error of what it reads
}

// ended is what a stream ends with once its data is read: io.EOF when
// nothing is wrong with it.
func (s *stream) ended() error {
	var damage error
	if s.sum.Sum32() != s.want {
		damage = fmt.Errorf("%w %08x  (should be %08x)", errCRC, s.sum.Sum32(), s.want)
	}

	if exploded, ok := s.data.(*implode.Reader); ok && exploded.Used() != s.packed {
		fit := &misfit{used: exploded.Used(), plain: s.plain, packed: s.packed}
		if fit.status() == ExitWarning {
			fit.sum = damage
		}

		return fit
	}

	if damage != nil {
		return damage
	}

	return io.EOF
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

	data := &stream{
		method: read.method, sum: crc32.NewIEEE(), want: read.crc, plain: read.plain, packed: read.packed,
	}
	packed := io.NewSectionReader(a.file, read.data, int64(min(read.packed, math.MaxInt64)))

	// Any other method is the error of the first read.
	switch read.method {
	case zip.Store:
		// As long as what it holds, whatever its header says it is.
		data.data, data.plain = packed, read.packed
	case shrunk:
		data.data = shrink.NewReader(packed)
	case imploded:
		data.data = implode.NewReader(packed, read.flags, read.plain)
	case zip.Deflate:
		data.data = a.inflate(packed, inflate.Deflate)
	case enhanced:
		data.data = a.inflate(packed, inflate.Deflate64)
	}

	return data, nil
}

// inflate is those bytes inflated, as a stream of that format.
func (a *archive) inflate(packed io.Reader, format inflate.Format) io.Reader {
	if a.inflater == nil {
		a.inflater = inflate.NewReader(packed, format)
	} else {
		a.inflater.Reset(packed, format)
	}

	return a.inflater
}

// locals is where the central directory puts each member's local header:
// the offset its header there gives, as it is written. Where a header does
// not read, the members from it on have no place.
func (a *archive) locals() map[*zip.File]int64 {
	places := make(map[*zip.File]int64, len(a.File))

	for member, said := range a.headers() {
		places[member] = said.offset
	}

	return places
}

// number gives each member the lengths Info-ZIP reads in its header of the
// central directory, and keeps which headers have a zip64 field that is
// too short, by their number in the directory, the first being 0.
func (a *archive) number() {
	if a.Reader == nil {
		return
	}

	header := 0

	for member, said := range a.headers() {
		member.UncompressedSize64, member.CompressedSize64 = said.plain, said.packed

		if said.short {
			a.short = append(a.short, header)
		}

		header++
	}
}

// headers is the members with the numbers their headers in the central
// directory have, read header by header from where the directory was
// found, in the order archive/zip gives the members in. It ends where a
// header does not read: one the file ends in the comment of does.
func (a *archive) headers() iter.Seq2[*zip.File, numbers] {
	return func(yield func(*zip.File, numbers) bool) {
		directory := bufio.NewReader(io.NewSectionReader(a.file, a.found.at, math.MaxInt64-a.found.at))
		fixed := make([]byte, headerLength)

		var rest []byte

		for _, member := range a.File {
			if _, err := io.ReadFull(directory, fixed); err != nil || string(fixed[:4]) != headerSignature {
				return
			}

			name := int(binary.LittleEndian.Uint16(fixed[28:]))
			extra := int(binary.LittleEndian.Uint16(fixed[30:]))
			rest = slices.Grow(rest[:0], name+extra)[:name+extra]

			if _, err := io.ReadFull(directory, rest); err != nil {
				return
			}

			_, _ = directory.Discard(int(binary.LittleEndian.Uint16(fixed[commentField:])))

			if !yield(member, counted(fixed, rest[name:])) {
				return
			}
		}
	}
}

// numbers is what a header of the central directory says of its member in
// numbers a zip64 field may hold: the member's length, that of its data in
// the archive, and where its local header is; and whether the field ends
// before one the header leaves to it.
type numbers struct {
	plain, packed uint64
	offset        int64
	short         bool
}

// wide reports whether a header of the central directory, by its fixed
// part, leaves a length or its member's place to a zip64 field.
func wide(fixed []byte) bool {
	return slices.ContainsFunc([]int{20, 24, 42}, func(at int) bool {
		return binary.LittleEndian.Uint32(fixed[at:]) == math.MaxUint32
	})
}

// counted reads a header's numbers as Info-ZIP does. One of thirty-two
// ones is in the first zip64 field among the header's extra ones: the
// member's length, that of its data, the offset, in that order, and after
// them the disk the member begins on when the header has sixteen ones for
// it. From the first one the field is too short for, they stay what the
// header has, as they all do when it has no such field. The field is its
// own bytes: Info-ZIP goes on into those of the field after it. An offset
// whose sixty-fourth bit is set is a negative one, as it is to Info-ZIP.
func counted(fixed, extra []byte) numbers {
	plain := uint64(binary.LittleEndian.Uint32(fixed[24:]))
	packed := uint64(binary.LittleEndian.Uint32(fixed[20:]))
	offset := uint64(binary.LittleEndian.Uint32(fixed[42:]))
	field, found := wideField(extra)
	short := false

	for _, number := range []*uint64{&plain, &packed, &offset} {
		if *number != math.MaxUint32 || !found {
			continue
		}

		if len(field) < 8 {
			short = true

			break
		}

		*number, field = binary.LittleEndian.Uint64(field), field[8:]
	}

	if found && !short && binary.LittleEndian.Uint16(fixed[34:]) == math.MaxUint16 {
		short = len(field) < 4
	}

	// #nosec G115 -- the bits as they are: Info-ZIP's offset is signed
	return numbers{plain: plain, packed: packed, offset: int64(offset), short: short}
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
