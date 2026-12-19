package unzipcmd_test

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// twoNames is a stored member written by hand, with the name its header in
// the central directory gives it and the one its local header does, which
// archive/zip writes alike. Its method and flags are written as given,
// whatever the data, of which twelve bytes are a header when it is said
// encrypted; wide puts the local header's offset in the central header's zip64
// field, both sizes with it when it is 2, and another field before that one
// when it is 3.
type twoNames struct {
	central, local, data string
	method, flags        uint16
	wide                 int
}

// handwritten is an archive of the members after that many bytes that are
// none of it, which no offset in it accounts for; with the directory it is
// in.
func handwritten(t *testing.T, lead int, members ...twoNames) (archive, dir string) {
	t.Helper()

	var body, directory []byte

	for _, entry := range members {
		sum, size := crc32.ChecksumIEEE([]byte(entry.data)), uint32(len(entry.data))
		mode := uint32(0o100644)

		if strings.HasSuffix(entry.central, "/") {
			mode = 0o040755
		}

		plain := size
		if entry.flags&1 != 0 {
			plain -= 12
		}

		sizes, offset, version := []uint32{size, plain}, uint32(len(body)), uint16(20)

		var field []byte

		if entry.wide == 2 {
			field = binary.LittleEndian.AppendUint64(field, uint64(plain))
			field = binary.LittleEndian.AppendUint64(field, uint64(size))
			sizes = []uint32{math.MaxUint32, math.MaxUint32}
		}

		if entry.wide > 0 {
			field = binary.LittleEndian.AppendUint64(field, uint64(offset))
			field = append(binary.LittleEndian.AppendUint16([]byte{1, 0}, uint16(len(field))), field...)
			offset, version = math.MaxUint32, 45
		}

		if entry.wide == 3 {
			field = append([]byte{0x66, 0x66, 2, 0, 1, 0}, field...)
		}

		common := func(to []byte, sizes []uint32, name string, extra int) []byte {
			to = binary.LittleEndian.AppendUint16(to, version)
			to = binary.LittleEndian.AppendUint16(to, entry.flags)
			to = binary.LittleEndian.AppendUint16(to, entry.method)
			to = binary.LittleEndian.AppendUint16(to, 0x1863)
			to = binary.LittleEndian.AppendUint16(to, 0x5822)
			to = binary.LittleEndian.AppendUint32(to, sum)
			to = binary.LittleEndian.AppendUint32(to, sizes[0])
			to = binary.LittleEndian.AppendUint32(to, sizes[1])
			to = binary.LittleEndian.AppendUint16(to, uint16(len(name)))

			return binary.LittleEndian.AppendUint16(to, uint16(extra))
		}

		directory = append(directory, "PK\x01\x02\x1e\x03"...)
		directory = common(directory, sizes, entry.central, len(field))
		directory = append(directory, 0, 0, 0, 0, 0, 0)
		directory = binary.LittleEndian.AppendUint32(directory, mode<<16)
		directory = binary.LittleEndian.AppendUint32(directory, offset)
		directory = append(append(directory, entry.central...), field...)

		body = common(append(body, "PK\x03\x04"...), []uint32{size, plain}, entry.local, 0)
		body = append(append(body, entry.local...), entry.data...)
	}

	end := append([]byte("PK\x05\x06\x00\x00\x00\x00"), 0, 0, 0, 0)
	binary.LittleEndian.PutUint16(end[8:], uint16(len(members)))
	binary.LittleEndian.PutUint16(end[10:], uint16(len(members)))
	end = binary.LittleEndian.AppendUint32(end, uint32(len(directory)))
	end = binary.LittleEndian.AppendUint32(end, uint32(len(body)))
	end = append(end, 0, 0)

	dir = t.TempDir()
	archive = filepath.Join(dir, "a.zip")

	whole := slices.Concat(make([]byte, lead), body, directory, end)
	if err := os.WriteFile(archive, whole, 0o644); err != nil {
		t.Fatal(err)
	}

	return archive, dir
}

// misnamed is Info-ZIP's two lines for a member whose local header has
// another name than its header in the central directory.
func misnamed(central, local string) string {
	return central + ":  mismatching \"local\" filename (" + local + "),\n" +
		"         continuing with \"central\" filename version\n"
}

// TestContractALocalNameThatDiffersIsSaid: a member whose local header
// gives it another name than the central directory does is said in
// Info-ZIP's two lines before it is tested, written or extracted, under
// the directory's name, quiet or not, and the run ends 1. The lines go
// where what is wrong with an entry goes: standard error, standard output
// under -t. Nothing was said, and the run ended 0.
func TestContractALocalNameThatDiffersIsSaid(t *testing.T) {
	t.Parallel()

	said := misnamed("m2.txt", "mX.txt")
	archive, dir := handwritten(t, 0, twoNames{central: "m2.txt", local: "mX.txt", data: "data\n"})
	out := filepath.Join(dir, "out")

	lines := "Archive:  " + archive + "\n" + said + fmt.Sprintf("%11s: %-22s   OK\n", "testing", "m2.txt") +
		"At least one warning-error was detected in " + archive + ".\n"

	status, stdout, stderr := run(t, "-t", archive)
	if status != unzipcmd.ExitWarning || stdout != lines || stderr != "" {
		t.Errorf("-t: exit %d\nstdout %q\nstderr %q\nwant stdout %q", status, stdout, stderr, lines)
	}

	status, stdout, stderr = run(t, "-tqq", archive)
	if status != unzipcmd.ExitWarning || stdout != said || stderr != "" {
		t.Errorf("-tqq: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	status, stdout, stderr = run(t, "-p", archive)
	if status != unzipcmd.ExitWarning || stdout != "data\n" || stderr != said {
		t.Errorf("-p: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	for _, option := range []string{"-o", "-oq"} {
		status, _, stderr = run(t, option, archive, "-d", out)
		if status != unzipcmd.ExitWarning || stderr != said || !slices.Equal(under(t, out), []string{"m2.txt"}) {
			t.Errorf("unzip %s: exit %d\nstderr %q\ncreated %q", option, status, stderr, under(t, out))
		}
	}

	if status, _, stderr = run(t, "-l", archive); status != unzipcmd.ExitOK || stderr != "" {
		t.Errorf("-l reads no local header: exit %d, stderr %q", status, stderr)
	}
}

// alike is a member under each pair of names that Info-ZIP does not hold to
// differ: alike up to a NUL byte in either, and a local header with no
// name at all; and one it skips for its method, whose local header it does
// not read.
func alike() map[string]twoNames {
	return map[string]twoNames{
		"both end at a NUL":   {central: "n\x00b", local: "n\x00c", data: "data\n"},
		"the local one does":  {central: "n", local: "n\x00c", data: "data\n"},
		"no local name":       {central: "x", data: "data\n"},
		"a method not known":  {central: "u", local: "v", data: "data\n", method: 99},
		"the same name twice": {central: "same", local: "same", data: "data\n", wide: 1},
	}
}

// TestContractLocalNamesThatDoNotDiffer: nothing is said of those.
func TestContractLocalNamesThatDoNotDiffer(t *testing.T) {
	t.Parallel()

	for name, entry := range alike() {
		archive, _ := handwritten(t, 0, entry)

		for _, option := range []string{"-t", "-p"} {
			_, stdout, stderr := run(t, option, archive)
			if strings.Contains(stdout+stderr, "mismatching") {
				t.Errorf("%s, unzip %s:\nstdout %q\nstderr %q", name, option, stdout, stderr)
			}
		}
	}
}

// renamed is the members of an archive for each way a local name differs
// and is said: of the same length, longer, shorter, nothing before a NUL
// byte, in a directory entry, in two members among four, in a name that is
// warned of besides, in a member whose CRC is wrong, where the local
// header's offset is in the zip64 field, alone, after both sizes and in the
// second field of two.
func renamed() map[string][]twoNames {
	return map[string][]twoNames{
		"same length": {{central: "m2.txt", local: "mX.txt", data: "data\n"}},
		"longer":      {{central: "a", local: "abc", data: "data\n"}},
		"shorter":     {{central: "abc", local: "a", data: "data\n"}},
		"nothing":     {{central: "x", local: "\x00y", data: "data\n"}},
		"directory":   {{central: "d/", local: "e/"}},
		"among": {
			{central: "ok", local: "ok", data: "one\n"},
			{central: "p", local: "q", data: "two\n"},
			{central: "r", local: "s", data: "three\n"},
			{central: "tail", local: "tail", data: "four\n"},
		},
		"absolute": {{central: "/abs", local: "/other", data: "data\n"}},
		"dots":     {{central: "a/../b", local: "a/../c", data: "data\n"}},
		"wide": {
			{central: "first", local: "first", data: "one\n"},
			{central: "w", local: "v", data: "two\n", wide: 1},
		},
		"wider": {
			{central: "first", local: "first", data: "one\n"},
			{central: "w", local: "v", data: "two\n", wide: 2},
		},
		"second field": {
			{central: "first", local: "first", data: "one\n"},
			{central: "w", local: "v", data: "two\n", wide: 3},
		},
	}
}

// TestContractLocalNamesAsInfoZIP: Info-ZIP writes the same lines on each
// stream and creates the same files, with the same status, for the names
// that differ and for those that do not.
func TestContractLocalNamesAsInfoZIP(t *testing.T) {
	t.Parallel()

	archives := renamed()
	for name, entry := range alike() {
		archives[name] = []twoNames{entry}
	}

	for name, members := range archives {
		for _, option := range []string{"-t", "-tq", "-tqq", "-p", "-l", "-o", "-oq", "-oj"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				archive, dir := handwritten(t, 0, members...)
				out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")
				mine, their := []string{option, archive}, []string{option, archive}

				if strings.Contains(option, "o") {
					mine, their = append(mine, "-d", out), append(their, "-d", theirOut)
				}

				wantStatus, wantStdout, wantStderr := theirs(t, their...)
				wantStdout = asTheSource(t, wantStdout)

				status, stdout, stderr := run(t, mine...)
				if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout ||
					stderr != wantStderr {
					t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
						status, stdout, stderr, wantStatus, wantStdout, wantStderr)
				}

				if strings.Contains(option, "o") && !slices.Equal(under(t, out), under(t, theirOut)) {
					t.Errorf("created %q, Info-ZIP %q", under(t, out), under(t, theirOut))
				}
			})
		}
	}
}

// TestContractALocalNameInAnArchiveThatFollowsOtherBytes: the local header
// is read where the member is: after bytes before the archive that no
// offset in it counts, the name that differs is said all the same, after
// Info-ZIP's warning for those bytes.
func TestContractALocalNameInAnArchiveThatFollowsOtherBytes(t *testing.T) {
	t.Parallel()

	archive, _ := handwritten(t, 100, twoNames{central: "p", local: "q", data: "data\n"})

	wantStatus, wantStdout, wantStderr := theirs(t, "-p", archive)

	status, stdout, stderr := run(t, "-p", archive)
	if status != wantStatus || stdout != wantStdout || stderr != wantStderr ||
		!strings.Contains(stderr, misnamed("p", "q")) {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
			status, stdout, stderr, wantStatus, wantStdout, wantStderr)
	}
}

// TestContractALocalNameOfAMemberThatIsSkipped: the local header is read
// before anything else of the member is: a name that differs is said of a
// member whose data is encrypted, before the line that skips it.
func TestContractALocalNameOfAMemberThatIsSkipped(t *testing.T) {
	t.Parallel()

	archive, _ := handwritten(t, 0, twoNames{central: "secret", local: "other", data: "sixteen bytes...", flags: 1})
	said := misnamed("secret", "other") + skipPassword

	status, stdout, stderr := run(t, "-p", archive)
	if status != unzipcmd.ExitPassword || stdout != "" || stderr != said {
		t.Errorf("-p: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	status, stdout, stderr = run(t, "-tq", archive)
	if status != unzipcmd.ExitPassword || !strings.HasPrefix(stdout, said) || stderr != "" {
		t.Errorf("-tq: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// TestContractNoLocalNameWhereNoLocalHeaderIs: bytes that do not begin
// with a local header's signature hold no name to compare, and nothing is
// said of one.
func TestContractNoLocalNameWhereNoLocalHeaderIs(t *testing.T) {
	t.Parallel()

	archive, _ := handwritten(t, 0, twoNames{central: "p", local: "q", data: "data\n"})

	content := []byte(readFile(t, archive))
	content[3]++

	if err := os.WriteFile(archive, content, 0o644); err != nil {
		t.Fatal(err)
	}

	for _, option := range []string{"-t", "-p"} {
		_, stdout, stderr := run(t, option, archive)
		if strings.Contains(stdout+stderr, "mismatching") {
			t.Errorf("unzip %s:\nstdout %q\nstderr %q", option, stdout, stderr)
		}
	}
}
