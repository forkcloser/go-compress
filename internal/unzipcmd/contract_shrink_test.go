package unzipcmd_test

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/shrink/shrinktest"
	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// notUnshrinking is Info-ZIP's words for shrunk data it refuses.
const notUnshrinking = "invalid compressed data to unshrink"

// shrunk is a member of that content, whose data is those bytes: method 1.
func shrunk(name, content string, data []byte) raw {
	header := stored(name, content)
	header.Method = 1

	return raw{header: header, data: string(data)}
}

// shrunkMembers are shrunk members, each another kind of data: text; one
// byte many times; bytes that do not shrink; words in more strings than
// there are codes, shrunk as a writer does and with codes given up every
// 300; and each kind of data no writer writes that Info-ZIP reads to its
// end wherever the member is.
func shrunkMembers() (members []raw, contents map[string]string) {
	source := rand.New(rand.NewPCG(5, 6))
	noise := make([]byte, 30000)

	for at := range noise {
		noise[at] = byte(source.UintN(256))
	}

	var words strings.Builder

	for range 40000 {
		words.WriteString([]string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta"}[source.IntN(6)])
		words.WriteByte(byte('a' + source.IntN(26)))
		words.WriteByte(' ')
	}

	contents = map[string]string{
		"text":  strings.Repeat("Shrunk, as Info-ZIP reads it.\n", 40),
		"run":   strings.Repeat("a", 100000),
		"noise": string(noise),
		"words": words.String(),
	}

	for name, content := range contents {
		members = append(members, shrunk(name, content, shrinktest.Shrink([]byte(content), 0)))
	}

	contents["sooner"] = contents["words"]
	members = append(members, shrunk("sooner", contents["words"], shrinktest.Shrink([]byte(contents["words"]), 300)))

	odd := shrinktest.Unwritten()

	for at, kind := range slices.Sorted(func(yield func(string) bool) {
		for kind := range odd {
			if !odd[kind].Refused && !odd[kind].Alone && !yield(kind) {
				return
			}
		}
	}) {
		name := fmt.Sprintf("odd%d", at)
		contents[name] = odd[kind].Reads
		members = append(members, shrunk(name, odd[kind].Reads, odd[kind].Data))
	}

	slices.SortFunc(members, func(one, other raw) int { return strings.Compare(one.header.Name, other.header.Name) })

	return members, contents
}

// TestContractAShrunkMember: a shrunk member is read, as Info-ZIP reads it:
// tested, written by -p, and extracted as one that is unshrunk, to the
// bytes it holds.
func TestContractAShrunkMember(t *testing.T) {
	t.Parallel()

	members, contents := shrunkMembers()
	archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), members...)

	lines, piped := "", ""
	for _, member := range members {
		lines += "    testing: " + fmt.Sprintf("%-24s", member.header.Name) + " OK\n"
		piped += contents[member.header.Name]
	}

	status, stdout, stderr := run(t, "-t", archive)
	if want := "Archive:  " + archive + "\n" + lines + "No errors detected in compressed data of " + archive +
		".\n"; status != unzipcmd.ExitOK || stdout != want || stderr != "" {
		t.Errorf("unzip -t: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	status, stdout, stderr = run(t, "-p", archive)
	if status != unzipcmd.ExitOK || stdout != piped || stderr != "" {
		t.Errorf("unzip -p: exit %d, %d bytes of %d\nstderr %q", status, len(stdout), len(piped), stderr)
	}

	out := filepath.Join(t.TempDir(), "out")

	status, stdout, stderr = run(t, archive, "-d", out)
	if status != unzipcmd.ExitOK || stderr != "" || strings.Count(stdout, "unshrinking: "+out) != len(members) {
		t.Errorf("unzip -d: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	for name, content := range contents {
		if got := readFile(t, filepath.Join(out, name)); got != content {
			t.Errorf("%s holds %d bytes, not the %d written", name, len(got), len(content))
		}
	}
}

// TestContractAShrunkMemberAsInfoZIP: such members are listed, tested,
// written by -p and extracted with Info-ZIP's status, standard output and
// standard error, to the files it writes.
func TestContractAShrunkMemberAsInfoZIP(t *testing.T) {
	t.Parallel()

	members, contents := shrunkMembers()
	dir := resolved(t, t.TempDir())
	archive := buildRaw(t, filepath.Join(dir, "a.zip"), members...)

	for _, option := range []string{"-l", "-t", "-tq", "-p"} {
		wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

		status, stdout, stderr := run(t, option, archive)
		if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
			t.Errorf("unzip %s: exit %d, %d bytes\nstderr %q\nInfo-ZIP: exit %d, %d bytes\nstderr %q",
				option, status, len(stdout), stderr, wantStatus, len(wantStdout), wantStderr)
		}
	}

	out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

	wantStatus, wantStdout, wantStderr := theirs(t, archive, "-d", theirOut)

	status, stdout, stderr := run(t, archive, "-d", out)
	if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout || stderr != wantStderr {
		t.Errorf("unzip -d: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
			status, stdout, stderr, wantStatus, wantStdout, wantStderr)
	}

	for name, content := range contents {
		if readFile(t, filepath.Join(theirOut, name)) != content {
			t.Errorf("Info-ZIP's %s is not the %d bytes written", name, len(content))
		}
	}
}

// TestContractAShrunkMemberReadByItself: shrunk data is read by what it
// holds alone, whatever member was read before it. Info-ZIP reads some
// data so only in a member it reads first, and as that member is read
// here: in a member that follows another shrunk one, it reads a byte the
// other left and reports the CRC.
func TestContractAShrunkMemberReadByItself(t *testing.T) {
	t.Parallel()

	text := strings.Repeat("Shrunk, as Info-ZIP reads it.\n", 40)
	before := shrunk("before", text, shrinktest.Shrink([]byte(text), 0))

	for kind, odd := range shrinktest.Unwritten() {
		if !odd.Alone {
			continue
		}

		member := shrunk("m", odd.Reads, odd.Data)
		first := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), member)
		second := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), before, member)

		for _, option := range []string{"-t", "-p"} {
			wantStatus, wantStdout, wantStderr := theirs(t, option, first)

			status, stdout, stderr := run(t, option, first)
			if status != unzipcmd.ExitOK || status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s, unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					kind, option, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}

		status, stdout, stderr := run(t, "-p", second)
		if status != unzipcmd.ExitOK || stdout != text+odd.Reads || stderr != "" {
			t.Errorf("%s, after another member, unzip -p: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}
	}
}

// refusedShrunk are shrunk members whose data Info-ZIP refuses: each kind
// that no writer writes and that it does not read to its end, and one it
// refuses after more than a window of bytes, strings of one byte that are
// each a byte longer than the one before; with what was read of each.
func refusedShrunk() map[string]raw {
	const widened = 512

	var long shrinktest.Stream

	read := 1

	long.Code('a')

	for code := 257; code < 700; code++ {
		if code == widened {
			long.Widen()
		}

		long.Code(code)

		read += code - 255
	}

	for range 4 {
		long.Widen()
	}

	members := map[string]raw{
		"after more than a window": shrunk("g", strings.Repeat("a", read), long.Bytes()),
	}

	for kind, odd := range shrinktest.Unwritten() {
		if odd.Refused {
			members[kind] = shrunk("g", odd.Reads, odd.Data)
		}
	}

	return members
}

// TestContractShrunkDataThatIsRefused: shrunk data that is refused is
// Info-ZIP's words for it, status 2, and the windows of 65536 bytes that
// were whole before it was.
func TestContractShrunkDataThatIsRefused(t *testing.T) {
	t.Parallel()

	for kind, member := range refusedShrunk() {
		archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), member)

		const window = 65536

		whole := 0
		if kind == "after more than a window" {
			whole = window
		}

		status, stdout, stderr := run(t, "-p", archive)
		if status != unzipcmd.ExitError || stdout != strings.Repeat("a", whole) ||
			stderr != "  error:  "+notUnshrinking+" g\n" {
			t.Errorf("%s, unzip -p: exit %d, %d bytes\nstderr %q", kind, status, len(stdout), stderr)
		}

		status, stdout, _ = run(t, "-tq", archive)
		if want := "  error:  " + notUnshrinking + " g\nAt least one error was detected in " + archive +
			".\n"; status != unzipcmd.ExitError || stdout != want {
			t.Errorf("%s, unzip -tq: exit %d\nstdout %q", kind, status, stdout)
		}
	}
}

// TestContractShrunkDataThatIsRefusedAsInfoZIP: Info-ZIP tests such a
// member with the same status and the same lines, writes the same under
// -p, and extracting leaves the same file. What it writes on standard
// error when it extracts is not compared: the build macOS ships adds a line
// for the CRC.
func TestContractShrunkDataThatIsRefusedAsInfoZIP(t *testing.T) {
	t.Parallel()

	for kind, member := range refusedShrunk() {
		dir := t.TempDir()
		archive := buildRaw(t, filepath.Join(dir, "a.zip"), member)

		for _, option := range []string{"-t", "-tq", "-tqq", "-p"} {
			wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

			status, stdout, stderr := run(t, option, archive)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s, unzip %s: exit %d, %d bytes\nstderr %q\nInfo-ZIP: exit %d, %d bytes\nstderr %q",
					kind, option, status, len(stdout), stderr, wantStatus, len(wantStdout), wantStderr)
			}
		}

		out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

		wantStatus, wantStdout, _ := theirs(t, "-o", archive, "-d", theirOut)

		status, stdout, _ := run(t, "-o", archive, "-d", out)
		if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout {
			t.Errorf("%s, unzip -o: exit %d\nstdout %q\nInfo-ZIP: exit %d\nstdout %q",
				kind, status, stdout, wantStatus, wantStdout)
		}

		left, want := readFile(t, filepath.Join(out, "g")), readFile(t, filepath.Join(theirOut, "g"))
		if left != want {
			t.Errorf("%s: the file left holds %d bytes, Info-ZIP's %d", kind, len(left), len(want))
		}
	}
}

// TestContractAShrunkMemberOfAnotherLength: shrunk data is read to its end
// whatever length its headers give it, as Info-ZIP reads it: all of it is
// written, and the status is 0 when the CRC is that of what was written.
func TestContractAShrunkMemberOfAnotherLength(t *testing.T) {
	t.Parallel()

	content := strings.Repeat("Shrunk, as Info-ZIP reads it.\n", 40)

	for _, said := range []uint64{0, 100, 5000} {
		member := shrunk("m", content, shrinktest.Shrink([]byte(content), 0))
		member.header.UncompressedSize64 = said

		archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), member)

		for _, option := range []string{"-t", "-p"} {
			wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

			status, stdout, stderr := run(t, option, archive)
			if status != unzipcmd.ExitOK || option == "-p" && stdout != content || stderr != "" ||
				status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%d said, %s: exit %d, %d bytes\nstderr %q\nInfo-ZIP: exit %d, %d bytes\nstderr %q",
					said, option, status, len(stdout), stderr, wantStatus, len(wantStdout), wantStderr)
			}
		}
	}
}
