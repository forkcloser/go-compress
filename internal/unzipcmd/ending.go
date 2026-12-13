package unzipcmd

// What the end of an archive says of its central directory, found the way
// archive/zip finds it: what is said of an archive is said of the archive
// that was read.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// The records at the end of an archive and the header of a central
// directory entry: their signatures, and how long each is before what
// follows it.
const (
	endSignature     = "PK\x05\x06"
	end64Signature   = "PK\x06\x06"
	locatorSignature = "PK\x06\x07"
	headerSignature  = "PK\x01\x02"

	endLength     = 22
	end64Length   = 56
	end64Lead     = 12 // the part of a zip64 end record its own length leaves out
	locatorLength = 20
	headerLength  = 46

	// searched is how far from the end of the file an end record is looked
	// for.
	searched = 65 * 1024

	// zip64Version is the version of the format a zip64 end record is of.
	zip64Version = 45
)

// ending is the end record of an archive: where it is, the zip64 one when
// there is one, where and how long it says the central directory is, and
// how many headers it counts there: in sixteen bits, unless it is the zip64
// one.
type ending struct {
	at, offset, size int64
	count            uint64
	zip64            bool
}

// readEnding is the end record of a file of that length, and whether there
// is one: the last signature in the end of the file, when the comment its
// record says it has fits in the file; then the zip64 record a locator
// before it leads to.
func readEnding(file io.ReaderAt, length int64) (ending, bool) {
	span := min(searched, length)
	tail := make([]byte, span)

	if _, err := file.ReadAt(tail, length-span); err != nil && !errors.Is(err, io.EOF) {
		return ending{}, false
	}

	index := len(tail) - endLength
	for index >= 0 && string(tail[index:index+4]) != endSignature {
		index--
	}

	if index < 0 || index+endLength+int(binary.LittleEndian.Uint16(tail[index+20:])) > len(tail) {
		return ending{}, false
	}

	record := tail[index:]
	end := ending{
		at:     length - span + int64(index),
		count:  uint64(binary.LittleEndian.Uint16(record[10:])),
		size:   int64(binary.LittleEndian.Uint32(record[12:])),
		offset: int64(binary.LittleEndian.Uint32(record[16:])),
	}

	return end.wide(file, record[:endLength])
}

// wide is the ending the zip64 end record gives, when a locator of one disk
// stands before the plain end record and leads to one. archive/zip reads
// that record when a field of the plain one is all ones, and then takes all
// it reads from it: without the record the file is no archive. When no
// field is, the plain record is what is read, and the zip64 one, which
// zip writes anyway for an archive it could not size beforehand, is where
// the directory ends: Info-ZIP measures from it when it agrees with the
// plain one. Without a locator the ending is as it was.
func (e ending) wide(file io.ReaderAt, plain []byte) (ending, bool) {
	needed := binary.LittleEndian.Uint16(plain[10:]) == math.MaxUint16 || e.size == math.MaxUint32 ||
		e.offset == math.MaxUint32

	if e.at < locatorLength {
		return e, true
	}

	locator := make([]byte, locatorLength)
	if _, err := file.ReadAt(locator, e.at-locatorLength); err != nil {
		return ending{}, false
	}

	if string(locator[:4]) != locatorSignature || binary.LittleEndian.Uint32(locator[4:]) != 0 ||
		binary.LittleEndian.Uint32(locator[16:]) != 1 {
		return e, true
	}

	where := binary.LittleEndian.Uint64(locator[8:])
	if where > math.MaxInt64 {
		return e, !needed
	}

	place := int64(where)

	record, found := record64(file, place)
	if !found {
		return e, !needed
	}

	if !needed {
		if agrees(plain, record) {
			e.at, e.zip64 = place, true
		}

		return e, true
	}

	size, offset := binary.LittleEndian.Uint64(record[40:]), binary.LittleEndian.Uint64(record[48:])
	if size > math.MaxInt64 || offset > math.MaxInt64 {
		return ending{}, false
	}

	return ending{
		at: place, size: int64(size), offset: int64(offset),
		count: binary.LittleEndian.Uint64(record[32:]), zip64: true,
	}, true
}

// record64 is the zip64 end record at a place in the file, when one is
// there, whole.
func record64(file io.ReaderAt, place int64) ([]byte, bool) {
	record := make([]byte, end64Length)

	if _, err := file.ReadAt(record, place); err != nil {
		return nil, false
	}

	return record, string(record[:4]) == end64Signature
}

// agrees reports whether a zip64 end record gives what a plain end record
// whose count, length and offset are whole gives: Info-ZIP's test for a
// zip64 record that is the archive's. The disk of the directory and the
// count on the disk are not compared when the plain one has them all ones.
func agrees(plain, record []byte) bool {
	short := func(at int, wide uint64) bool {
		field := binary.LittleEndian.Uint16(plain[at:])

		return field == math.MaxUint16 || uint64(field) == wide
	}

	return binary.LittleEndian.Uint32(record[16:]) == 0 &&
		short(6, uint64(binary.LittleEndian.Uint32(record[20:]))) &&
		short(8, binary.LittleEndian.Uint64(record[24:])) &&
		uint64(binary.LittleEndian.Uint16(plain[10:])) == binary.LittleEndian.Uint64(record[32:]) &&
		uint64(binary.LittleEndian.Uint32(plain[12:])) == binary.LittleEndian.Uint64(record[40:]) &&
		uint64(binary.LittleEndian.Uint32(plain[16:])) == binary.LittleEndian.Uint64(record[48:])
}

// counts reports whether a number of headers is the count of the end
// record: all of the zip64 one's, and otherwise the sixteen bits there are,
// more headers than those hold being counted by their remainder.
func (e ending) counts(headers uint64) bool {
	if e.zip64 {
		return headers == e.count
	}

	return headers&math.MaxUint16 == e.count&math.MaxUint16
}

// miscounted is what stops a directory of that many headers, all of them
// read, when the end record counts another number: the header there is not,
// or the one there is. An archive with no directory to look for has none to
// count.
func (e ending) miscounted(headers uint64) fault {
	if e.empty() || e.counts(headers) {
		return fault{}
	}

	return fault{status: ExitFormat, number: headers + 1}
}

// empty reports whether the end record gives the archive no directory to
// look for: none at all, no offset and no length, which is all Info-ZIP
// takes for an empty archive; or one of no length that it counts no header
// in, wherever it puts it, which Info-ZIP looks for and does not find.
func (e ending) empty() bool {
	return e.size == 0 && (e.offset == 0 || e.count == 0)
}

// located is where a central directory is: its place in the file, and how
// far that is from the offset the end record gives, which every offset in
// the archive is then moved by. One that is not found is lost, and one whose
// place would be before the start of the file is sought before it.
type located struct {
	at, shift    int64
	lost, before bool
}

// directory is where the central directory of the archive is. Info-ZIP
// looks for a header's signature at the offset the end record gives, moved
// by the bytes unaccounted for or missing, then at the offset as written.
// archive/zip looks at the offset as written first, for a whole header,
// when bytes are unaccounted for: it is given the archive to read, so that
// comes first here too.
func (e ending) directory(file io.ReaderAt) located {
	extra := e.at - e.offset - e.size
	moved := e.offset + extra

	switch {
	case e.empty():
		return located{at: e.at, shift: extra}
	case moved < 0:
		return located{before: true}
	case extra > 0 && headed(file, e.offset):
		return located{at: e.offset}
	case signed(file, moved):
		return located{at: moved, shift: extra}
	case extra != 0 && signed(file, e.offset):
		return located{at: e.offset}
	}

	return located{lost: true}
}

// report is what Info-ZIP adds to a line that says the archive is damaged.
const report = "  (please check that you have transferred or created the zipfile in the\n" +
	"  appropriate BINARY mode and that you have compiled UnZip properly)\n"

// misplaced says what Info-ZIP says of an end record that is not where the
// directory it describes would end, then of the directory where it was
// looked for, and is the status that earns: an error when bytes are missing
// before the end record, a warning when there are more than it accounts
// for, an error again when the directory is at the offset as written and
// not moved by the difference; and the status of an archive whose format
// is wrong when the directory is not found, or is sought before the start
// of the file.
func (e ending) misplaced(out io.Writer, name string, found located) int {
	extra := e.at - e.offset - e.size
	status := ExitOK

	switch {
	case extra < 0:
		fmt.Fprintf(out, "error [%s]:  missing %d bytes in zipfile\n  (attempting to process anyway)\n", name, -extra)

		status = ExitError
	case extra > 0 && e.offset == 0 && e.size != 0:
		fmt.Fprintf(out, "error [%s]:  NULL central directory offset\n  (attempting to process anyway)\n", name)

		status = ExitError
	case extra > 0:
		bytes := "bytes"
		if extra == 1 {
			bytes = "byte"
		}

		fmt.Fprintf(out, "warning [%s]:  %d extra %s at beginning or within zipfile\n"+
			"  (attempting to process anyway)\n", name, extra, bytes)

		status = ExitWarning
	}

	switch {
	case found.before:
		fmt.Fprintf(out, "error [%s]:  attempt to seek before beginning of zipfile\n%s", name, report)

		return ExitFormat
	case found.lost:
		fmt.Fprintf(out, "error [%s]:  start of central directory not found;\n  zipfile corrupt.\n%s", name, report)

		return ExitFormat
	case extra != 0 && found.shift == 0:
		fmt.Fprintf(out, "error [%s]:  reported length of central directory is\n"+
			"  %d bytes too long (Atari STZip zipfile?  J.H.Holm ZIPSPLIT 1.1\n"+
			"  zipfile?).  Compensating...\n", name, -extra)

		status = ExitError
	}

	return status
}
