package ziptime_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"testing"
	"time"

	"github.com/forkcloser/go-compress/internal/ziptime"
)

// field is an extra field: its id, its size, its data.
func field(id uint16, data ...byte) []byte {
	out := binary.LittleEndian.AppendUint16(nil, id)
	out = binary.LittleEndian.AppendUint16(out, uint16(len(data)))

	return append(out, data...)
}

// seconds is a unix time as the fields hold it.
func seconds(when time.Time) []byte {
	return binary.LittleEndian.AppendUint32(nil, uint32(when.Unix()))
}

// ntfs is an NTFS field's data: four reserved bytes, then one attribute
// with three times, the first of them when.
func ntfs(attr uint16, when time.Time) []byte {
	epoch := time.Date(1601, time.January, 1, 0, 0, 0, 0, time.UTC)
	ticks := uint64(when.Unix()-epoch.Unix())*10_000_000 + uint64(when.Nanosecond()/100)

	out := []byte{0, 0, 0, 0}
	out = binary.LittleEndian.AppendUint16(out, attr)
	out = binary.LittleEndian.AppendUint16(out, 24)
	out = binary.LittleEndian.AppendUint64(out, ticks)

	return append(out, make([]byte, 16)...)
}

// entry is the header archive/zip reads back for an entry written with
// those extra fields and DOS fields of 2020-01-02 10:19:04.
func entry(t *testing.T, extra []byte) *zip.FileHeader {
	t.Helper()

	var buf bytes.Buffer

	writer := zip.NewWriter(&buf)

	header := zip.FileHeader{Name: "f", Method: zip.Store, Extra: extra}
	header.ModifiedDate = uint16(2 | 1<<5 | (2020-1980)<<9) //nolint:staticcheck // SA1019: the DOS fields as they are
	header.ModifiedTime = uint16(4/2 | 19<<5 | 10<<11)      //nolint:staticcheck // SA1019: the DOS fields as they are

	if _, err := writer.CreateRaw(&header); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	reader, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}

	return &reader.File[0].FileHeader
}

// TestContractUniversal: an entry carries a universal time when one of the
// four fields holds a modification time, and not when a field of those
// kinds is there without one. What it carries is the time archive/zip
// reads; what it does not carry, archive/zip does not read either.
func TestContractUniversal(t *testing.T) {
	t.Parallel()

	when := time.Date(2020, time.January, 2, 3, 4, 4, 0, time.UTC)
	fine := time.Date(2020, time.January, 2, 3, 4, 4, 123456700, time.UTC)
	later := when.Add(time.Hour)

	for name, row := range map[string]struct {
		extra []byte
		want  time.Time
		ok    bool
	}{
		"no field":                     {nil, time.Time{}, false},
		"extended timestamp":           {field(0x5455, append([]byte{1}, seconds(when)...)...), when, true},
		"extended, access time too":    {field(0x5455, append(append([]byte{3}, seconds(when)...), seconds(later)...)...), when, true},
		"extended, no modification":    {field(0x5455, 0), time.Time{}, false},
		"extended, access time alone":  {field(0x5455, append([]byte{2}, seconds(when)...)...), time.Time{}, false},
		"extended, cut short":          {field(0x5455, 1, 2, 3, 4), time.Time{}, false},
		"PKWARE unix":                  {field(0x000d, append(append(seconds(later), seconds(when)...), 0, 0, 0, 0)...), when, true},
		"PKWARE unix, cut short":       {field(0x000d, seconds(later)...), time.Time{}, false},
		"Info-ZIP unix":                {field(0x5855, append(seconds(later), seconds(when)...)...), when, true},
		"Info-ZIP unix, cut short":     {field(0x5855, 1, 2, 3, 4, 5, 6, 7), time.Time{}, false},
		"NTFS":                         {field(0x000a, ntfs(1, fine)...), fine, true},
		"NTFS, another attribute":      {field(0x000a, ntfs(2, fine)...), time.Time{}, false},
		"NTFS, reserved bytes alone":   {field(0x000a, 0, 0, 0, 0), time.Time{}, false},
		"NTFS, one time and not three": {field(0x000a, 0, 0, 0, 0, 1, 0, 8, 0, 1, 2, 3, 4, 5, 6, 7, 8), time.Time{}, false},
		"NTFS, attribute cut short":    {field(0x000a, ntfs(1, fine)[:20]...), time.Time{}, false},
		"after a field of another id":  {append(field(0x7075, 1, 2, 3), field(0x5455, append([]byte{1}, seconds(when)...)...)...), when, true},
		"the last of two":              {append(field(0x000d, append(seconds(later), seconds(later)...)...), field(0x5455, append([]byte{1}, seconds(when)...)...)...), when, true},
		"a field longer than is there": {append([]byte{0x55, 0x54, 9, 0, 1}, seconds(when)...), time.Time{}, false},
		"new unix ids, no time":        {field(0x7875, 1, 4, 0, 0, 0, 0, 4, 0, 0, 0, 0), time.Time{}, false},
	} {
		header := entry(t, row.extra)

		got, ok := ziptime.Universal(header)
		if ok != row.ok || !got.Equal(row.want) {
			t.Errorf("%s: %v, %t; want %v, %t", name, got, ok, row.want, row.ok)
		}

		// archive/zip agrees: it hands over the DOS fields, as universal
		// time, exactly when there is no other.
		dos := time.Date(2020, time.January, 2, 10, 19, 4, 0, time.UTC)
		if read := !header.Modified.Equal(dos); read != ok || (ok && !header.Modified.Equal(got)) {
			t.Errorf("%s: archive/zip read %v, here %v, %t", name, header.Modified, got, ok)
		}
	}
}

// TestContractStoredIsTheFieldsAsTheyAre: the DOS fields are given as they
// are stored, what no calendar and no clock has too, where the time read
// from them is another day.
func TestContractStoredIsTheFieldsAsTheyAre(t *testing.T) {
	t.Parallel()

	for _, want := range []ziptime.Fields{
		{Year: 1980},
		{Year: 1985, Month: 15, Day: 31, Hour: 31, Minute: 63},
		{Year: 2107, Month: 12, Day: 31, Hour: 23, Minute: 59},
		{Year: 2024, Month: 5, Day: 6, Hour: 7, Minute: 8},
	} {
		//nolint:staticcheck // SA1019: the fields as stored are what the test is about
		header := &zip.FileHeader{
			ModifiedDate: uint16((want.Year-1980)<<9 | want.Month<<5 | want.Day),
			ModifiedTime: uint16(want.Hour<<11 | want.Minute<<5 | 29),
		}

		if got := ziptime.Stored(header); got != want {
			t.Errorf("Stored is %v, want %v", got, want)
		}
	}
}
