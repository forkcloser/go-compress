package unzipcmd

// What the end of an archive says of its central directory, found the way
// archive/zip finds it: what is said of an archive is said of the archive
// that was read.

import (
	"archive/zip"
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
	nameField     = 28 // where a header gives the length of its name, then of its extra field
	commentField  = 32 // where a header gives the length of its comment

	// searched is how far from the end of the file an end record is looked
	// for.
	searched = 65 * 1024

	// zip64Version is the version of the format a zip64 end record is of.
	zip64Version = 45
)

// ending is the end record of an archive: where it is, the zip64 one when
// there is one, where and how long it says the central directory is, and
// how many headers it counts there: in sixteen bits, unless it is the zip64
// one. A zip64 end record is elsewhere when it was found before its
// locator, and not where the locator says; it is needed when it gives what
// the plain end record leaves to it. The archive is parted when its end
// record is of another disk than the first. The record covers another when
// the signature of one follows it, in its comment: archive/zip reads that
// one. The comment is the plain end record's.
type ending struct {
	at, offset, size                         int64
	count                                    uint64
	zip64, elsewhere, needed, parted, covers bool
	comment                                  remark
}

// How much the record at a signature is the archive's end record: it is the
// last of the file; its comment ends where the file ends; and, besides, it
// begins where the directory it describes ends.
const (
	trailing = iota + 1
	closing
	settled
)

// standing is how much a record that read so is the archive's end record,
// by what its comment lacks to end where the file ends, or has too much.
func standing(end ending, off int, err error) int {
	switch {
	case off != 0 || err != nil:
		return trailing
	case end.at == end.offset+end.size:
		return settled
	}

	return closing
}

// What the end of a file lacks, which makes it no archive: an end record,
// or the zip64 end record a locator leads to.
var (
	errNoEnd      = fmt.Errorf("%w: no end record", zip.ErrFormat)
	errNoRecord64 = fmt.Errorf("%w: no zip64 end record", zip.ErrFormat)
)

// readEnding is the end record of a file of that length, or what the file
// lacks. A comment can hold the signature of an end record: of the
// signatures in the end of the file, the record is at the last one that
// begins where its directory ends and whose comment ends where the file
// ends, which a sound archive has; without one, at the last whose comment
// ends where the file ends; without one, at the last, though the file ends
// before the comment its record says it has: Info-ZIP reads that archive,
// which archive/zip refuses. Info-ZIP and archive/zip take the last, and
// read out of its comment an archive that has one there.
func readEnding(file io.ReaderAt, length int64) (ending, error) {
	span := min(searched, length)
	tail := make([]byte, span)

	if _, err := file.ReadAt(tail, length-span); err != nil && !errors.Is(err, io.EOF) {
		return ending{}, errNoEnd
	}

	found, lacking, best := ending{}, errNoEnd, 0

	for index := len(tail) - endLength; index >= 0 && best < settled; index-- {
		if string(tail[index:index+4]) != endSignature {
			continue
		}

		// What the comment lacks to end where the file ends, or has too much.
		off := len(tail) - index - endLength - int(binary.LittleEndian.Uint16(tail[index+20:]))
		if best != 0 && off != 0 {
			continue
		}

		end, err := recorded(file, tail[index:index+endLength], length-span+int64(index))

		// Whatever the record leads to: Info-ZIP displays the comment of an
		// end record whose zip64 record is not found.
		end.comment = remark{text: tail[index+endLength : len(tail)-max(off, 0)], cut: off < 0}

		if grade := standing(end, off, err); grade > best {
			end.covers = best != 0
			found, lacking, best = end, err, grade
		}
	}

	return found, lacking
}

// recorded is the ending a plain end record at a place in the file gives,
// with the zip64 record a locator before it leads to.
func recorded(file io.ReaderAt, record []byte, place int64) (ending, error) {
	end := ending{
		at:     place,
		count:  uint64(binary.LittleEndian.Uint16(record[10:])),
		size:   int64(binary.LittleEndian.Uint32(record[12:])),
		offset: int64(binary.LittleEndian.Uint32(record[16:])),
		parted: binary.LittleEndian.Uint16(record[4:]) != 0,
	}

	return end.wide(file, record)
}

// wide is the ending the zip64 end record gives, when a locator stands
// before a plain end record of the last of the disks it counts, or of a
// disk of all ones, which is Info-ZIP's test of the two, and not that of
// archive/zip, which follows a locator of one disk alone: the record is
// then where the locator
// says or, when it is not, right before the locator, where it stands in an
// archive that follows other bytes, which is Info-ZIP's guess; a locator
// that leads past itself, or to no record at either place, leaves the file
// without one, whatever the plain record says. The record is the archive's
// when it agrees with the plain one, which is Info-ZIP's test: the
// directory then ends at it, and it gives what the plain one leaves to it.
// One that does not agree is not, and the plain record stands as written,
// its fields of all ones too, where archive/zip takes all it reads from a
// zip64 record as soon as one field is all ones. Without a locator the
// ending is as it was.
func (e ending) wide(file io.ReaderAt, plain []byte) (ending, error) {
	if e.at < locatorLength {
		return e, nil
	}

	before := e.at - locatorLength
	locator := make([]byte, locatorLength)

	if _, err := file.ReadAt(locator, before); err != nil {
		return ending{}, errNoEnd
	}

	if string(locator[:4]) != locatorSignature {
		return e, nil
	}

	// Before the record is looked for: a locator that leads nowhere is
	// nothing to an end record of another disk than its last. It counts
	// its disks from one, and none is no disk the end record can be of.
	disk, disks := binary.LittleEndian.Uint16(plain[4:]), binary.LittleEndian.Uint32(locator[16:])
	if disk != math.MaxUint16 && uint32(disk) != disks-1 {
		return e, nil
	}

	recordDisk := binary.LittleEndian.Uint32(locator[4:])

	said := binary.LittleEndian.Uint64(locator[8:])
	if said > math.MaxInt64 {
		return ending{}, errNoRecord64
	}

	record, place, found := record64(file, int64(said), before)
	if !found {
		return ending{}, errNoRecord64
	}

	e.elsewhere = place != int64(said)

	if !agrees(plain, record, recordDisk) {
		return e, nil
	}

	size, offset := binary.LittleEndian.Uint64(record[40:]), binary.LittleEndian.Uint64(record[48:])
	if size > math.MaxInt64 || offset > math.MaxInt64 {
		return ending{}, errNoEnd
	}

	// The disk the locator puts the record on is the end record's own when
	// that one is all ones: once the record is the archive's, not before.
	if disk == math.MaxUint16 {
		e.parted = recordDisk != 0
	}

	return ending{
		at: place, size: int64(size), offset: int64(offset),
		count: binary.LittleEndian.Uint64(record[32:]), zip64: true, elsewhere: e.elsewhere,
		needed: leaves(plain, record, recordDisk), parted: e.parted,
	}, nil
}

// record64 is the zip64 end record a locator leads to, and its place: where
// the locator says, which is not past the locator, when the record's
// signature is there; right before the locator otherwise. A place that does
// not read, and the signature at neither, are no record.
func record64(file io.ReaderAt, said, locator int64) ([]byte, int64, bool) {
	if said > locator {
		return nil, 0, false
	}

	record := make([]byte, end64Length)

	for _, place := range []int64{said, locator - end64Length} {
		if place < 0 {
			break
		}

		if _, err := file.ReadAt(record, place); err != nil {
			break
		}

		if string(record[:4]) == end64Signature {
			return record, place, true
		}
	}

	return nil, 0, false
}

// agrees reports whether a zip64 end record is on that disk, the one its
// locator gives, and gives what a plain end record gives, in each field of the
// plain one that is not all ones: the disk of the directory, the count on
// the disk, the count, the length and the offset. That is Info-ZIP's test
// for a zip64 record that is the archive's.
func agrees(plain, record []byte, disk uint32) bool {
	short := func(field []byte, wide uint64) bool {
		given := binary.LittleEndian.Uint16(field)

		return given == math.MaxUint16 || uint64(given) == wide
	}
	long := func(field []byte, wide uint64) bool {
		given := binary.LittleEndian.Uint32(field)

		return given == math.MaxUint32 || uint64(given) == wide
	}

	return binary.LittleEndian.Uint32(record[16:]) == disk &&
		short(plain[6:], uint64(binary.LittleEndian.Uint32(record[20:]))) &&
		short(plain[8:], binary.LittleEndian.Uint64(record[24:])) &&
		short(plain[10:], binary.LittleEndian.Uint64(record[32:])) &&
		long(plain[12:], binary.LittleEndian.Uint64(record[40:])) &&
		long(plain[16:], binary.LittleEndian.Uint64(record[48:]))
}

// leaves reports whether a plain end record leaves a field to the zip64
// end record: all ones in it, and not in the zip64 record, whose disk is
// that one, as the locator gives it. That is Info-ZIP's test for an archive that cannot do
// without its zip64 record.
func leaves(plain, record []byte, disk uint32) bool {
	short := func(field []byte, wide uint64) bool {
		return binary.LittleEndian.Uint16(field) == math.MaxUint16 && wide != math.MaxUint16
	}
	long := func(field []byte, wide uint64) bool {
		return binary.LittleEndian.Uint32(field) == math.MaxUint32 && wide != math.MaxUint32
	}

	return short(plain[4:], uint64(disk)) || short(plain[6:], uint64(binary.LittleEndian.Uint32(record[20:]))) ||
		short(plain[8:], binary.LittleEndian.Uint64(record[24:])) ||
		short(plain[10:], binary.LittleEndian.Uint64(record[32:])) ||
		long(plain[12:], binary.LittleEndian.Uint64(record[40:])) ||
		long(plain[16:], binary.LittleEndian.Uint64(record[48:]))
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

// ended is how a directory of that many headers, all of them read, ends at
// a place in the file: stopped, when the end record counts another number,
// by the header there is not, or the one there is; and with no end record
// after it, when it counts that number and none begins there. An archive
// with no directory to look for has none to count.
func (e ending) ended(file io.ReaderAt, headers uint64, place int64) fault {
	switch {
	case e.empty():
		return fault{}
	case !e.counts(headers):
		return fault{status: ExitFormat, number: headers + 1}
	}

	return fault{unended: !e.follows(file, place)}
}

// follows reports whether an end record begins at a place in the file: the
// plain one, or the zip64 one when the archive has one. Info-ZIP looks for
// none after the directory of an archive that needs its zip64 end record.
func (e ending) follows(file io.ReaderAt, place int64) bool {
	if e.needed {
		return true
	}

	signature := make([]byte, len(endSignature))
	if _, err := file.ReadAt(signature, place); err != nil {
		return false
	}

	return string(signature) == endSignature || e.zip64 && string(signature) == end64Signature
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
// place would be before the start of the file is sought before it. One that
// is lost is past the file when Info-ZIP, which reads a block of the file
// where it seeks, has nothing to read at the offset as written.
type located struct {
	at, shift          int64
	lost, before, past bool
}

// sought is the length of the blocks of a file Info-ZIP reads: a place it
// seeks is read with the block that holds it.
const sought = 8192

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

	_, err := file.ReadAt(make([]byte, 1), e.offset-e.offset%sought)

	return located{lost: true, past: err != nil}
}

// beforeStart is Info-ZIP's line for a place before the file's first byte,
// which report follows.
const beforeStart = "error [%s]:  attempt to seek before beginning of zipfile\n%s"

// report is what Info-ZIP adds to a line that says the archive is damaged.
const report = "  (please check that you have transferred or created the zipfile in the\n" +
	"  appropriate BINARY mode and that you have compiled UnZip properly)\n"

// misplaced says what Info-ZIP says of an end record of another disk than
// the first, which is a warning, then of one that is not where the
// directory it describes would end, then of the directory where it was
// looked for, and is the status that earns: an error when bytes are missing
// before the end record, a warning when there are more than it accounts
// for, an error again when the directory is at the offset as written and
// not moved by the difference; and the status of an archive whose format
// is wrong when the directory is not found, or is sought before the start
// of the file, but that of a file that ended too soon when it is not found
// and its offset is past the file.
func (e ending) misplaced(out io.Writer, name string, found located) int {
	extra := e.at - e.offset - e.size
	status := ExitOK

	if e.parted {
		fmt.Fprintf(out, "warning [%s]:  zipfile claims to be last disk of a multi-part archive;\n"+
			"  attempting to process anyway, assuming all parts have been concatenated\n"+
			"  together in order.  Expect \"errors\" and warnings...true multi-part support\n"+
			"  doesn't exist yet (coming soon).\n", name)

		status = ExitWarning
	}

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
		fmt.Fprintf(out, beforeStart, name, report)

		return ExitFormat
	case found.lost:
		fmt.Fprintf(out, "error [%s]:  start of central directory not found;\n  zipfile corrupt.\n%s", name, report)

		if found.past {
			return ExitEnd
		}

		return ExitFormat
	case extra != 0 && found.shift == 0:
		fmt.Fprintf(out, "error [%s]:  reported length of central directory is\n"+
			"  %d bytes too long (Atari STZip zipfile?  J.H.Holm ZIPSPLIT 1.1\n"+
			"  zipfile?).  Compensating...\n", name, -extra)

		status = ExitError
	}

	return status
}
