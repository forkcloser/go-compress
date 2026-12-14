package unzipcmd

// The name a member's local header gives it, which Info-ZIP reads before it
// works on the member and archive/zip keeps to itself.

import (
	"archive/zip"
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
)

// A local header: its signature, and how long it is before its name; and
// the zip64 field of a header.
const (
	localSignature = "PK\x03\x04"
	localLength    = 30
	zip64Field     = 1
)

// mismatched is Info-ZIP's two lines for a member whose local header has
// another name than its header in the central directory.
const mismatched = "%s:  mismatching \"local\" filename (%s),\n" +
	"         continuing with \"central\" filename version\n"

// named says Info-ZIP's two lines when a member's local header gives it
// another name than the directory does, and is the status that earns: a
// warning. Both names end at their first NUL byte, and a local header with
// no name at all gives none to compare. Nothing is said of a local header
// that is not where the directory puts it.
func (a *archive) named(member *zip.File, out io.Writer) int {
	if a.places == nil {
		a.places = a.locals()
	}

	place, known := a.places[member]
	fixed := make([]byte, localLength)

	if _, err := a.file.ReadAt(fixed, place); !known || err != nil || string(fixed[:4]) != localSignature {
		return ExitOK
	}

	name := make([]byte, binary.LittleEndian.Uint16(fixed[26:]))
	if _, err := a.file.ReadAt(name, place+localLength); len(name) == 0 || err != nil {
		return ExitOK
	}

	local, _, _ := strings.Cut(string(name), "\x00")
	if local == member.Name {
		return ExitOK
	}

	// Info-ZIP reads no local header of a member it skips for its method.
	content, err := member.Open()
	if errors.Is(err, zip.ErrAlgorithm) {
		return ExitOK
	}

	if err == nil {
		_ = content.Close() // read-only: a close error carries nothing
	}

	fmt.Fprintf(out, mismatched, member.Name, local)

	return ExitWarning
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
// gives none.
func offset64(fixed, extra []byte) (int64, bool) {
	offset := binary.LittleEndian.Uint32(fixed[42:])
	if offset != math.MaxUint32 {
		return int64(offset), true
	}

	field := wideField(extra)

	// The sizes come first, each when its thirty-two bits are all ones.
	for _, at := range []int{24, 20} {
		if binary.LittleEndian.Uint32(fixed[at:]) == math.MaxUint32 && len(field) >= 8 {
			field = field[8:]
		}
	}

	if len(field) < 8 {
		return 0, false
	}

	wide := binary.LittleEndian.Uint64(field)
	if wide > math.MaxInt64 {
		return 0, false
	}

	return int64(wide), true
}

// wideField is what the first zip64 field among a header's extra ones
// holds, or nothing.
func wideField(extra []byte) []byte {
	for len(extra) >= 4 {
		tag, size := binary.LittleEndian.Uint16(extra), int(binary.LittleEndian.Uint16(extra[2:]))
		if size > len(extra)-4 {
			break
		}

		if tag == zip64Field {
			return extra[4 : 4+size]
		}

		extra = extra[4+size:]
	}

	return nil
}
