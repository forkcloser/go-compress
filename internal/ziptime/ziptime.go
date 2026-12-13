// Package ziptime reads the time of a zip entry as Info-ZIP's tools do: the
// universal time it carries in an extra field when it carries one, its DOS
// fields as local time otherwise.
package ziptime

import (
	"archive/zip"
	"encoding/binary"
	"time"
)

// The extra fields that can hold an entry's time, those archive/zip reads:
// the extended timestamp, the NTFS field, and the unix fields of PKWARE and
// Info-ZIP.
const (
	extendedID    = 0x5455
	ntfsID        = 0x000a
	pkwareUnixID  = 0x000d
	infoZIPUnixID = 0x5855
)

// Of is the time of an entry archive/zip read. The DOS fields are a wall
// clock without a zone, which archive/zip hands over as universal time;
// here they are the local time of whoever reads them.
func Of(header *zip.FileHeader) time.Time {
	if when, ok := Universal(header); ok {
		return when
	}

	wall := header.Modified
	local := time.Local //nolint:gosmopolitan // the DOS fields are local time, as Info-ZIP reads them

	return time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), wall.Second(), 0, local)
}

// Fields are a date and a time of day as numbers: what DOS fields hold, a
// month, a day, an hour or a minute that no calendar and no clock has among
// them, which a time cannot hold.
type Fields struct{ Year, Month, Day, Hour, Minute int }

// Stored is what an entry's DOS fields hold, as they are stored.
func Stored(header *zip.FileHeader) Fields {
	const (
		firstYear = 1980

		yearShift, monthShift, monthBits, dayBits = 9, 5, 0xf, 0x1f
		hourShift, minuteShift, minuteBits        = 11, 5, 0x3f
	)

	//nolint:staticcheck // SA1019: the fields as stored are what is asked for, not the time read from them
	date, clock := header.ModifiedDate, header.ModifiedTime

	return Fields{
		Year:   firstYear + int(date>>yearShift),
		Month:  int(date >> monthShift & monthBits),
		Day:    int(date & dayBits),
		Hour:   int(clock >> hourShift),
		Minute: int(clock >> minuteShift & minuteBits),
	}
}

// Universal is the universal time an entry carries in its extra fields, and
// whether it carries one: the last of them, as archive/zip has it. A field
// of a known kind is not enough; it has to hold a modification time.
func Universal(header *zip.FileHeader) (when time.Time, ok bool) {
	const fieldHeader = 4

	for extra := header.Extra; len(extra) >= fieldHeader; {
		tag := binary.LittleEndian.Uint16(extra)
		size := int(binary.LittleEndian.Uint16(extra[2:]))

		extra = extra[fieldHeader:]
		if len(extra) < size {
			break
		}

		if held, holds := fieldTime(tag, extra[:size]); holds {
			when, ok = held, true
		}

		extra = extra[size:]
	}

	return when, ok
}

// fieldTime is the modification time a field with that tag holds, if it holds
// one.
func fieldTime(tag uint16, field []byte) (time.Time, bool) {
	const (
		unixTimes    = 8 // access, then modification
		extendedTime = 5 // flags, then modification
		modification = 0x1
		seconds      = 4
	)

	switch {
	case tag == extendedID && len(field) >= extendedTime && field[0]&modification != 0:
		return time.Unix(int64(binary.LittleEndian.Uint32(field[1:])), 0).UTC(), true
	case (tag == pkwareUnixID || tag == infoZIPUnixID) && len(field) >= unixTimes:
		return time.Unix(int64(binary.LittleEndian.Uint32(field[seconds:])), 0).UTC(), true
	case tag == ntfsID:
		return ntfsTime(field)
	default:
		return time.Time{}, false
	}
}

// ntfsTime is the modification time of an NTFS field: the first eight bytes
// of its attribute 1, among the attributes it lists after four reserved
// bytes, in tenths of a microsecond since 1601.
func ntfsTime(field []byte) (when time.Time, ok bool) {
	const (
		reserved   = 4
		attrHeader = 4
		timesAttr  = 1
		timesSize  = 24
		perSecond  = 10_000_000
		tick       = 100 // nanoseconds
	)

	if len(field) < reserved {
		return when, false
	}

	for attrs := field[reserved:]; len(attrs) >= attrHeader; {
		tag := binary.LittleEndian.Uint16(attrs)
		size := int(binary.LittleEndian.Uint16(attrs[2:]))

		attrs = attrs[attrHeader:]
		if len(attrs) < size {
			break
		}

		if tag == timesAttr && size == timesSize {
			// #nosec G115 -- the sign and all: archive/zip reads the count so
			ticks := int64(binary.LittleEndian.Uint64(attrs))
			epoch := time.Date(1601, time.January, 1, 0, 0, 0, 0, time.UTC)
			when, ok = time.Unix(epoch.Unix()+ticks/perSecond, tick*(ticks%perSecond)).UTC(), true
		}

		attrs = attrs[size:]
	}

	return when, ok
}
