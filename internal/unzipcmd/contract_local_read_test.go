package unzipcmd_test

import (
	"bytes"
	"cmp"
	"compress/flate"
	"encoding/binary"
	"hash/crc32"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// reading is what a header says of how its member's data is read.
type reading struct {
	flags, method uint16
	crc           uint32
	packed, plain uint32
}

// twoHeaded is one member "m" over those bytes, each of its two headers
// saying of them what its change makes of the plain truth for stored
// data, and the local one carrying that extra field, and that name when
// it has another. It is a file unless it has a mode.
type twoHeaded struct {
	data           string
	central, local func(*reading)
	extra          []byte
	mode           uint32
	localName      string
}

// archive writes the member's archive, by hand: archive/zip writes two
// headers that agree. With the directory it is in.
func (m twoHeaded) archive(t *testing.T) (archive, dir string) {
	t.Helper()

	size := uint32(len(m.data))
	central := reading{crc: crc32.ChecksumIEEE([]byte(m.data)), packed: size, plain: size}
	local := central

	if m.central != nil {
		m.central(&central)
	}

	if m.local != nil {
		m.local(&local)
	}

	common := func(to []byte, said reading, name, extra int) []byte {
		to = binary.LittleEndian.AppendUint16(to, 20)
		to = binary.LittleEndian.AppendUint16(to, said.flags)
		to = binary.LittleEndian.AppendUint16(to, said.method)
		to = binary.LittleEndian.AppendUint16(to, 0x1863)
		to = binary.LittleEndian.AppendUint16(to, 0x5822)
		to = binary.LittleEndian.AppendUint32(to, said.crc)
		to = binary.LittleEndian.AppendUint32(to, said.packed)
		to = binary.LittleEndian.AppendUint32(to, said.plain)
		to = binary.LittleEndian.AppendUint16(to, uint16(name))

		return binary.LittleEndian.AppendUint16(to, uint16(extra))
	}

	body := common([]byte("PK\x03\x04"), local, len(cmp.Or(m.localName, "m")), len(m.extra))
	body = slices.Concat(body, []byte(cmp.Or(m.localName, "m")), m.extra, []byte(m.data))

	directory := common([]byte("PK\x01\x02\x1e\x03"), central, 1, 0)
	directory = append(directory, 0, 0, 0, 0, 0, 0)
	directory = binary.LittleEndian.AppendUint32(directory, cmp.Or(m.mode, 0o100644)<<16)
	directory = binary.LittleEndian.AppendUint32(directory, 0)
	directory = append(directory, 'm')

	end := []byte("PK\x05\x06\x00\x00\x00\x00\x01\x00\x01\x00")
	end = binary.LittleEndian.AppendUint32(end, uint32(len(directory)))
	end = binary.LittleEndian.AppendUint32(end, uint32(len(body)))
	end = append(end, 0, 0)

	dir = t.TempDir()
	archive = filepath.Join(dir, "a.zip")

	if err := os.WriteFile(archive, slices.Concat(body, directory, end), 0o644); err != nil {
		t.Fatal(err)
	}

	return archive, dir
}

// deflated is a deflate stream of those bytes.
func deflated(t *testing.T, plain string) string {
	t.Helper()

	var packed bytes.Buffer

	writer, err := flate.NewWriter(&packed, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := writer.Write([]byte(plain)); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	return packed.String()
}

// wideSizes is a zip64 field of those values.
func wideSizes(values ...uint64) []byte {
	field := binary.LittleEndian.AppendUint16([]byte{1, 0}, uint16(8*len(values)))
	for _, value := range values {
		field = binary.LittleEndian.AppendUint64(field, value)
	}

	return field
}

// TestContractAMemberIsReadByItsLocalHeader: the method, the CRC and the
// length of a member's data are its local header's, as they are to
// Info-ZIP: what the central directory says of them does not make a sound
// member damaged, and what the local header says of them is what is read.
// The central header's were read by, and each of these went the other way.
func TestContractAMemberIsReadByItsLocalHeader(t *testing.T) {
	t.Parallel()

	const data = "data\n"

	for _, tc := range []struct {
		name           string
		central, local func(*reading)
		status         int
		stdout, stderr string
	}{
		{name: "central CRC", central: func(r *reading) { r.crc = 1 }, stdout: data},
		{name: "central sizes", central: func(r *reading) { r.packed, r.plain = 3, 9 }, stdout: data},
		{
			name: "local CRC", local: func(r *reading) { r.crc = 1 },
			status: unzipcmd.ExitError, stdout: data,
			stderr: "m                       bad CRC e6c1c582  (should be 00000001)\n",
		},
		{
			name: "local sizes", local: func(r *reading) { r.packed, r.plain = 3, 3 },
			status: unzipcmd.ExitError, stdout: "dat",
			stderr: "m                       bad CRC 9b11552d  (should be e6c1c582)\n",
		},
		{
			name: "local method", local: func(r *reading) { r.method = 99 },
			status: unzipcmd.ExitWarning, stderr: "m:  unknown compression method\n",
		},
	} {
		archive, _ := twoHeaded{data: data, central: tc.central, local: tc.local}.archive(t)

		status, stdout, stderr := run(t, "-p", archive)
		if status != tc.status || stdout != tc.stdout || stderr != tc.stderr {
			t.Errorf("%s: exit %d\nstdout %q\nstderr %q", tc.name, status, stdout, stderr)
		}
	}
}

// TestContractAWideSizeIsTheNextValueOfItsField: a zip64 field holds a
// value for each size its header gives as all ones, and for no other, as
// Info-ZIP reads it. After a compressed size that alone is all ones, the
// field's first value is that size, whatever follows it there.
func TestContractAWideSizeIsTheNextValueOfItsField(t *testing.T) {
	t.Parallel()

	const data = "data\n"

	for _, tc := range []struct {
		name           string
		extra          []byte
		status         int
		stdout, stderr string
	}{
		{name: "the first value is the length", extra: wideSizes(5, 3), stdout: data},
		{
			name: "the second value is the length", extra: wideSizes(3, 5),
			status: unzipcmd.ExitError, stdout: "dat",
			stderr: "m:  ucsize 5 <> csize 3 for STORED entry\n" +
				"         continuing with \"compressed\" size value\n" +
				"m                       bad CRC 9b11552d  (should be e6c1c582)\n",
		},
	} {
		archive, _ := twoHeaded{
			data:  data,
			local: func(r *reading) { r.packed = math.MaxUint32 },
			extra: tc.extra,
		}.archive(t)

		status, stdout, stderr := run(t, "-p", archive)
		if status != tc.status || stdout != tc.stdout || stderr != tc.stderr {
			t.Errorf("%s: exit %d\nstdout %q\nstderr %q", tc.name, status, stdout, stderr)
		}
	}
}

// TestContractAMethodOnlyTheLocalHeaderNames: a method the local header
// alone names, with no decompressor for it, is Info-ZIP's line after the
// member's name and a warning; extracting, the member's file is made
// first, and stays, empty.
func TestContractAMethodOnlyTheLocalHeaderNames(t *testing.T) {
	t.Parallel()

	archive, dir := twoHeaded{data: "data\n", local: func(r *reading) { r.method = 99 }}.archive(t)
	out := filepath.Join(dir, "out")

	status, stdout, _ := run(t, "-tqq", archive)
	if status != unzipcmd.ExitWarning || stdout != "m:  unknown compression method\n" {
		t.Errorf("-tqq: exit %d\nstdout %q", status, stdout)
	}

	status, stdout, stderr := run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitWarning || stdout != "Archive:  "+archive+"\n" ||
		stderr != out+"/m:  unknown compression method\n" {
		t.Errorf("-o: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	if !slices.Equal(under(t, out), []string{"m"}) || readFile(t, filepath.Join(out, "m")) != "" {
		t.Errorf("created %q", under(t, out))
	}
}

// leftUnread is members whose local header alone names a method there is
// no decompressor for, by the mode the directory gives them.
func leftUnread() map[string]twoHeaded {
	unknown := func(r *reading) { r.method = 99 }

	return map[string]twoHeaded{
		"a file anyone runs":   {data: "data\n", mode: 0o100755, local: unknown},
		"a file its owner has": {data: "data\n", mode: 0o100600, local: unknown},
		"a file nobody writes": {data: "data\n", mode: 0o100444, local: unknown},
		"a link":               {data: "target", mode: 0o120777, local: unknown},
		"a link of no length": {
			data:  "target",
			mode:  0o120777,
			local: func(r *reading) { r.method, r.plain = 99, 0 },
		},
		"a link its owner has":  {data: "target", mode: 0o120700, local: unknown},
		"a file of a mode of 0": {data: "data\n", mode: 0o100000, local: unknown},
	}
}

// madeHere is the mode of a file the system makes when it is asked for one
// that anyone reads and writes: what the umask leaves of that.
func madeHere(t *testing.T) os.FileMode {
	t.Helper()

	name := filepath.Join(t.TempDir(), "made")

	made, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		t.Fatal(err)
	}

	if err = made.Close(); err != nil {
		t.Fatal(err)
	}

	info, err := os.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}

	return info.Mode()
}

// TestContractAFileLeftForAnUnknownMethodKeepsTheModeItWasMadeWith: the
// empty file left for a member whose method only the local header names,
// with no decompressor for it, is a file as the system makes one, through
// the umask, whatever mode the member has and though it is a link:
// Info-ZIP gives a file its member's mode once it has written it, and has
// not written this one.
func TestContractAFileLeftForAnUnknownMethodKeepsTheModeItWasMadeWith(t *testing.T) {
	t.Parallel()

	want := madeHere(t)

	for name, member := range leftUnread() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			archive, dir := member.archive(t)
			out := filepath.Join(dir, "out")

			status, _, stderr := run(t, "-o", archive, "-d", out)
			if status != unzipcmd.ExitWarning || stderr != out+"/m:  unknown compression method\n" {
				t.Errorf("exit %d\nstderr %q", status, stderr)
			}

			info, err := os.Lstat(filepath.Join(out, "m"))
			if err != nil {
				t.Fatal(err)
			}

			if info.Mode() != want || info.Size() != 0 {
				t.Errorf("left %v of %d bytes, want %v of none", info.Mode(), info.Size(), want)
			}
		})
	}
}

// TestContractAFileLeftForAnUnknownMethodAsInfoZIP: Info-ZIP leaves a file
// of the same mode, with the same status and the same lines.
func TestContractAFileLeftForAnUnknownMethodAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, member := range leftUnread() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			archive, _ := member.archive(t)

			// Whole, since the system's unzip may write the path it resolved.
			out, theirOut := resolved(t, t.TempDir()), resolved(t, t.TempDir())

			wantStatus, wantStdout, wantStderr := theirs(t, "-o", archive, "-d", theirOut)
			status, stdout, stderr := run(t, "-o", archive, "-d", out)

			if status != wantStatus || stdout != wantStdout ||
				stderr != strings.ReplaceAll(wantStderr, theirOut, out) {
				t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}

			found, err := os.Lstat(filepath.Join(out, "m"))
			if err != nil {
				t.Fatal(err)
			}

			left, err := os.Lstat(filepath.Join(theirOut, "m"))
			if err != nil {
				t.Fatal(err)
			}

			if found.Mode() != left.Mode() || found.Size() != left.Size() {
				t.Errorf("left %v of %d bytes, Info-ZIP %v of %d", found.Mode(), found.Size(), left.Mode(), left.Size())
			}
		})
	}
}

// TestContractAMemberAfterOneThatDoesNotInflate: a member is inflated
// whole after one whose data stopped the inflating before its end.
func TestContractAMemberAfterOneThatDoesNotInflate(t *testing.T) {
	t.Parallel()

	text := strings.Repeat("some words that pack well, ", 400)

	damaged := stored("g", text)
	damaged.Method = 8

	sound := stored("ok", text)
	sound.Method = 8

	packed := deflated(t, text)
	archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"),
		raw{header: damaged, data: packed[:len(packed)/2]}, raw{header: sound, data: packed})

	status, stdout, _ := run(t, "-p", archive, "ok")
	if status != unzipcmd.ExitOK || stdout != text {
		t.Errorf("the second alone: exit %d, %d bytes", status, len(stdout))
	}

	status, stdout, _ = run(t, "-p", archive)
	if status != unzipcmd.ExitError || !strings.HasSuffix(stdout, text) {
		t.Errorf("after the first: exit %d, %d bytes", status, len(stdout))
	}
}

// TestContractALinkIsAnnouncedByItsLocalMethod: a symbolic link is one to
// the line that announces it when its local header says its target is
// stored, whatever the central directory says, as in Info-ZIP.
func TestContractALinkIsAnnouncedByItsLocalMethod(t *testing.T) {
	t.Parallel()

	link := twoHeaded{data: "target", central: func(r *reading) { r.method = 8 }, mode: 0o120777}
	archive, dir := link.archive(t)
	out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

	wantStatus, wantStdout, wantStderr := theirs(t, "-o", archive, "-d", theirOut)

	status, stdout, stderr := run(t, "-o", archive, "-d", out)
	if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout || stderr != wantStderr {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
			status, stdout, stderr, wantStatus, wantStdout, wantStderr)
	}

	if !strings.Contains(stdout, "linking: ") {
		t.Errorf("stdout %q", stdout)
	}
}

// disagreeing is members whose two headers do not say the same of their
// data, and those whose local header says it in a way of its own: its
// sizes in a zip64 field, or left to what follows the data.
func disagreeing(t *testing.T) map[string]twoHeaded {
	t.Helper()

	const data = "data\n"

	packed := deflated(t, data)
	inflates := func(r *reading) {
		r.method, r.crc, r.plain = 8, crc32.ChecksumIEEE([]byte(data)), uint32(len(data))
	}

	return map[string]twoHeaded{
		"alike":                 {data: data},
		"central plain larger":  {data: data, central: func(r *reading) { r.plain = 8 }},
		"central plain smaller": {data: data, central: func(r *reading) { r.plain = 3 }},
		"central sizes smaller": {data: data, central: func(r *reading) { r.packed, r.plain = 3, 3 }},
		"central CRC":           {data: data, central: func(r *reading) { r.crc = 1 }},
		"local sizes smaller":   {data: data, local: func(r *reading) { r.packed, r.plain = 3, 3 }},
		"local sizes larger":    {data: data, local: func(r *reading) { r.packed, r.plain = 8, 8 }},
		"local CRC":             {data: data, local: func(r *reading) { r.crc = 1 }},
		"central deflate":       {data: data, central: func(r *reading) { r.method = 8 }},
		"local deflate": {
			data:    packed,
			central: func(r *reading) { inflates(r); r.method = 0 },
			local:   inflates,
		},
		"local unknown": {data: data, local: func(r *reading) { r.method = 99 }},
		"left to the end": {
			data:  data,
			local: func(r *reading) { r.flags, r.crc, r.packed, r.plain = 8, 0, 0, 0 },
		},
		"left to the end, not zero": {
			data:  data,
			local: func(r *reading) { r.flags, r.crc, r.packed, r.plain = 8, 7, 3, 9 },
		},
		"left to the end in the directory alone": {
			data:    data,
			central: func(r *reading) { r.flags = 8 },
			local:   func(r *reading) { r.packed, r.plain = 3, 3 },
		},
		"wide sizes": {
			data:  data,
			local: func(r *reading) { r.packed, r.plain = math.MaxUint32, math.MaxUint32 },
			extra: wideSizes(5, 5),
		},
		"wide packed size": {
			data:  data,
			local: func(r *reading) { r.packed = math.MaxUint32 },
			extra: wideSizes(5),
		},
		"wide packed size and a value after it": {
			data:  data,
			local: func(r *reading) { r.packed = math.MaxUint32 },
			extra: wideSizes(5, 3),
		},
		"wide sizes in a second field": {
			data:  data,
			local: func(r *reading) { r.packed, r.plain = math.MaxUint32, math.MaxUint32 },
			extra: append([]byte{0x66, 0x66, 2, 0, 1, 0}, wideSizes(5, 5)...),
		},
		"wide sizes of deflated data": {
			data:    packed,
			central: inflates,
			local: func(r *reading) {
				inflates(r)

				r.packed, r.plain = math.MaxUint32, math.MaxUint32
			},
			extra: wideSizes(uint64(len(data)), uint64(len(packed))),
		},
		"a zip64 field with sizes that are not wide": {data: data, extra: wideSizes(3, 3)},
		"wide sizes and no field": {
			data:  data,
			local: func(r *reading) { r.packed, r.plain = math.MaxUint32, math.MaxUint32 },
		},
		"encrypted in the local header alone": {data: data, local: func(r *reading) { r.flags = 1 }},
		"inflates to more": {
			data:    packed,
			central: func(r *reading) { inflates(r); r.plain = 3 },
			local:   func(r *reading) { inflates(r); r.plain = 3 },
		},
		"inflates to less": {
			data:    packed,
			central: func(r *reading) { inflates(r); r.plain = 14 },
			local:   func(r *reading) { inflates(r); r.plain = 14 },
		},
	}
}

// TestContractDisagreeingHeadersAsInfoZIP: Info-ZIP tests each of those
// members with the same status and the same lines, and writes the same
// bytes of it under -p; extracting, it ends with the same status and
// leaves the same file.
func TestContractDisagreeingHeadersAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, member := range disagreeing(t) {
		for _, option := range []string{"-t", "-tq", "-p"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				archive, _ := member.archive(t)

				wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

				status, stdout, stderr := run(t, option, archive)
				if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
					t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
						status, stdout, stderr, wantStatus, wantStdout, wantStderr)
				}
			})
		}

		for _, option := range []string{"-o", "-oq"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				archive, dir := member.archive(t)
				out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

				wantStatus, wantStdout, _ := theirs(t, option, archive, "-d", theirOut)

				status, stdout, _ := run(t, option, archive, "-d", out)
				if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout {
					t.Errorf("exit %d\nstdout %q\nInfo-ZIP: exit %d\nstdout %q", status, stdout, wantStatus, wantStdout)
				}

				created, wantCreated := under(t, out), under(t, theirOut)
				if !slices.Equal(created, wantCreated) {
					t.Fatalf("created %q, Info-ZIP %q", created, wantCreated)
				}

				for _, file := range created {
					if readFile(t, filepath.Join(out, file)) != readFile(t, filepath.Join(theirOut, file)) {
						t.Errorf("%s holds %q, Info-ZIP's %q", file,
							readFile(t, filepath.Join(out, file)), readFile(t, filepath.Join(theirOut, file)))
					}
				}
			})
		}
	}
}
