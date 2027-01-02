package unzipcmd_test

import (
	"bytes"
	"fmt"
	"hash/crc32"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/implode"
	"github.com/forkcloser/go-compress/internal/implode/implodetest"
	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// notExploding is Info-ZIP's words for imploded data it refuses.
const notExploding = "invalid compressed data to explode"

// imploded is a member whose data is those bytes, imploded as those flags
// say: method 6. Its CRC is that of the content, and its length is said.
func imploded(name, content string, flags uint16, size uint64, data []byte) raw {
	header := stored(name, content)
	header.Method, header.Flags, header.UncompressedSize64 = 6, flags, size

	return raw{header: header, data: string(data)}
}

// requiring is Info-ZIP's two lines for imploded data that needed another
// number of bytes than its member holds, fewer or more: they end with a
// full stop after the line that names the member, and with its name where
// none did.
func requiring(odd implodetest.Case, after string) string {
	kind, margin := "warning", "  "
	if odd.Used > len(odd.Data) {
		kind, margin = "error", ""
	}

	return fmt.Sprintf(
		"  %s:  %d bytes required to uncompress to %d bytes;\n    %s      supposed to require %d bytes%s\n",
		kind,
		odd.Used,
		odd.Size,
		margin,
		len(odd.Data),
		after,
	)
}

// implodedMembers are imploded members, each another kind of data, for
// each kind of member the flags make: text; one byte many times; bytes
// with no match; words, in codes made for them and in codes of up to 16
// bits; and each kind of data no writer writes that Info-ZIP reads from
// all the bytes it has.
func implodedMembers() (members []raw, contents map[string]string) {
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

	kinds := map[string]string{
		"text":  strings.Repeat("Imploded, as Info-ZIP reads it.\n", 40),
		"run":   strings.Repeat("a", 100000),
		"noise": string(noise),
		"words": words.String(),
	}

	contents = map[string]string{}

	for _, flags := range []uint16{0, implode.Wide, implode.Coded, implode.Wide | implode.Coded} {
		for kind, content := range kinds {
			name := fmt.Sprintf("%s%d", kind, flags)
			contents[name] = content
			members = append(members,
				imploded(name, content, flags, uint64(len(content)), implodetest.Implode([]byte(content), flags)))
		}

		name := fmt.Sprintf("steep%d", flags)
		contents[name] = kinds["words"]
		members = append(members, imploded(name, kinds["words"], flags, uint64(len(kinds["words"])),
			implodetest.Written(implodetest.Tokens([]byte(kinds["words"]), flags), flags,
				implodetest.Steep(implodetest.Literals), implodetest.Steep(implodetest.Symbols),
				implodetest.Steep(implodetest.Symbols))))
	}

	odd := implodetest.Unwritten()

	for at, kind := range slices.Sorted(func(yield func(string) bool) {
		for kind := range odd {
			if !odd[kind].Refused && odd[kind].Used == len(odd[kind].Data) && !yield(kind) {
				return
			}
		}
	}) {
		name := fmt.Sprintf("odd%d", at)
		contents[name] = odd[kind].Reads
		members = append(members, imploded(name, odd[kind].Reads, odd[kind].Flags, odd[kind].Size, odd[kind].Data))
	}

	slices.SortFunc(members, func(one, other raw) int { return strings.Compare(one.header.Name, other.header.Name) })

	return members, contents
}

// TestContractAnImplodedMember: an imploded member is read, as Info-ZIP
// reads it: tested, written by -p, and extracted as one that is exploded,
// to the bytes it holds.
func TestContractAnImplodedMember(t *testing.T) {
	t.Parallel()

	members, contents := implodedMembers()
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
	if status != unzipcmd.ExitOK || stderr != "" || strings.Count(stdout, "  exploding: "+out) != len(members) {
		t.Errorf("unzip -d: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	for name, content := range contents {
		if got := readFile(t, filepath.Join(out, name)); got != content {
			t.Errorf("%s holds %d bytes, not the %d written", name, len(got), len(content))
		}
	}
}

// TestContractAnImplodedMemberAsInfoZIP: such members are listed, tested,
// written by -p and extracted with Info-ZIP's status, standard output and
// standard error, to the files it writes.
func TestContractAnImplodedMemberAsInfoZIP(t *testing.T) {
	t.Parallel()

	members, contents := implodedMembers()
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

// refusedImploded are imploded members whose data Info-ZIP refuses, by
// what is wrong with the lengths of the codes each begins with. Their CRC
// is that of other bytes than the none read of them.
func refusedImploded() map[string]raw {
	members := map[string]raw{}

	for kind, odd := range implodetest.Unwritten() {
		if odd.Refused {
			members[kind] = imploded("g", "no such bytes", odd.Flags, odd.Size, odd.Data)
		}
	}

	return members
}

// TestContractImplodedDataThatIsRefused: imploded data that is refused is
// Info-ZIP's words for it and status 2, and nothing is read of it: the
// file left is empty.
func TestContractImplodedDataThatIsRefused(t *testing.T) {
	t.Parallel()

	for kind, member := range refusedImploded() {
		dir := t.TempDir()
		archive := buildRaw(t, filepath.Join(dir, "a.zip"), member)
		summary := "At least one error was detected in " + archive + ".\n"

		status, stdout, stderr := run(t, "-p", archive)
		if status != unzipcmd.ExitError || stdout != "" || stderr != "  error:  "+notExploding+" g\n" {
			t.Errorf("%s, unzip -p: exit %d, %d bytes\nstderr %q", kind, status, len(stdout), stderr)
		}

		status, stdout, _ = run(t, "-tq", archive)
		if want := "  error:  " + notExploding + " g\n" + summary; status != unzipcmd.ExitError || stdout != want {
			t.Errorf("%s, unzip -tq: exit %d\nstdout %q", kind, status, stdout)
		}

		status, stdout, _ = run(t, "-t", archive)
		if want := "Archive:  " + archive + "\n    testing: g                       \n  error:  " + notExploding +
			"\n" + summary; status != unzipcmd.ExitError || stdout != want {
			t.Errorf("%s, unzip -t: exit %d\nstdout %q", kind, status, stdout)
		}

		out := filepath.Join(dir, "out")

		status, stdout, stderr = run(t, archive, "-d", out)
		if want := "Archive:  " + archive + "\n  exploding: " + filepath.Join(out, "g") +
			"  "; status != unzipcmd.ExitError || stdout != want || stderr != "\n  error:  "+notExploding+"\n" ||
			readFile(t, filepath.Join(out, "g")) != "" {
			t.Errorf("%s, unzip -d: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}
	}
}

// TestContractImplodedDataThatIsRefusedAsInfoZIP: Info-ZIP tests such a
// member with the same status and the same lines, writes the same under
// -p, and extracting leaves the same file. What it writes on standard
// error when it extracts is not compared: the build macOS ships adds a line
// for the CRC.
func TestContractImplodedDataThatIsRefusedAsInfoZIP(t *testing.T) {
	t.Parallel()

	for kind, member := range refusedImploded() {
		dir := t.TempDir()
		archive := buildRaw(t, filepath.Join(dir, "a.zip"), member)

		for _, option := range []string{"-t", "-tq", "-tqq", "-p"} {
			wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

			status, stdout, stderr := run(t, option, archive)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s, unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					kind, option, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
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

// misfits are the kinds of imploded data that needed another number of
// bytes than a member holds, fewer or more.
func misfits() map[string]implodetest.Case {
	kinds := map[string]implodetest.Case{}

	for kind, odd := range implodetest.Unwritten() {
		if !odd.Refused && odd.Used != len(odd.Data) {
			kinds[kind] = odd
		}
	}

	return kinds
}

// TestContractImplodedDataOfAnotherLength: imploded data that needed fewer
// bytes than its member holds is Info-ZIP's two lines for it, a warning,
// and status 1; data that needed more, which is ones after its last bit, is
// the same lines as an error, and status 2. All that was read is written,
// and the line that names the member when it is extracted is not ended.
func TestContractImplodedDataOfAnotherLength(t *testing.T) {
	t.Parallel()

	for kind, odd := range misfits() {
		dir := t.TempDir()
		archive := buildRaw(t, filepath.Join(dir, "a.zip"), imploded("m", odd.Reads, odd.Flags, odd.Size, odd.Data))

		wantStatus, verdict, summary := unzipcmd.ExitWarning, " OK\n", "At least one warning-error was detected in "
		if odd.Used > len(odd.Data) {
			wantStatus, verdict, summary = unzipcmd.ExitError, "", "At least one error was detected in "
		}

		summary += archive + ".\n"

		status, stdout, stderr := run(t, "-t", archive)
		if want := "Archive:  " + archive + "\n    testing: m                       \n" + requiring(
			odd,
			".",
		) + verdict +
			summary; status != wantStatus || stdout != want ||
			stderr != "" {
			t.Errorf("%s, unzip -t: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-tq", archive)
		if status != wantStatus || stdout != requiring(odd, " [m]")+summary || stderr != "" {
			t.Errorf("%s, unzip -tq: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-p", archive)
		if status != wantStatus || stdout != odd.Reads || stderr != requiring(odd, " [m]") {
			t.Errorf("%s, unzip -p: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}

		out := filepath.Join(dir, "out")
		path := filepath.Join(out, "m")

		status, stdout, stderr = run(t, archive, "-d", out)
		if want := "Archive:  " + archive + "\n  exploding: " + path + "  "; status != wantStatus || stdout != want ||
			stderr != "\n"+requiring(odd, ".") || readFile(t, path) != odd.Reads {
			t.Errorf("%s, unzip -d: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-oq", archive, "-d", out)
		if status != wantStatus || stdout != "" || stderr != requiring(odd, " ["+path+"]") ||
			readFile(t, path) != odd.Reads {
			t.Errorf("%s, unzip -oq: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}
	}
}

// TestContractImplodedDataOfAnotherLengthAndAnotherCRC: after the warning
// for imploded data that needed fewer bytes than its member holds, what
// is said of a CRC that is not the data's is what is said of any member's,
// and the status is 2; after the error for data that needed more, nothing
// is said of the CRC.
func TestContractImplodedDataOfAnotherLengthAndAnotherCRC(t *testing.T) {
	t.Parallel()

	for kind, odd := range misfits() {
		dir := t.TempDir()
		member := imploded("m", odd.Reads, odd.Flags, odd.Size, odd.Data)
		member.header.CRC32 ^= 1

		archive := buildRaw(t, filepath.Join(dir, "a.zip"), member)
		summary := "At least one error was detected in " + archive + ".\n"
		out := filepath.Join(dir, "out")
		path := filepath.Join(out, "m")

		mismatch := ""

		if odd.Used < len(odd.Data) {
			sum := crc32.ChecksumIEEE([]byte(odd.Reads))
			mismatch = fmt.Sprintf("bad CRC %08x  (should be %08x)\n", sum, sum^1)
		}

		// What follows the two lines: after a member's line, and where none
		// named it, under the name given.
		after := func(name string) (said, quietly string) {
			if mismatch == "" {
				return "", ""
			}

			return " " + mismatch, fmt.Sprintf("%-22s  ", name) + mismatch
		}

		said, quietly := after("m")

		status, stdout, stderr := run(t, "-t", archive)
		if want := "Archive:  " + archive + "\n    testing: m                       \n" + requiring(odd, ".") + said +
			summary; status != unzipcmd.ExitError || stdout != want || stderr != "" {
			t.Errorf("%s, unzip -t: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-tq", archive)
		if status != unzipcmd.ExitError || stdout != requiring(odd, " [m]")+quietly+summary || stderr != "" {
			t.Errorf("%s, unzip -tq: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-p", archive)
		if status != unzipcmd.ExitError || stdout != odd.Reads || stderr != requiring(odd, " [m]")+quietly {
			t.Errorf("%s, unzip -p: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, archive, "-d", out)
		if want := "Archive:  " + archive + "\n  exploding: " + path + "  "; status != unzipcmd.ExitError ||
			stdout != want || stderr != "\n"+requiring(odd, ".")+said || readFile(t, path) != odd.Reads {
			t.Errorf("%s, unzip -d: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}

		_, quietly = after(path)

		status, stdout, stderr = run(t, "-oq", archive, "-d", out)
		if status != unzipcmd.ExitError || stdout != "" || stderr != requiring(odd, " ["+path+"]")+quietly {
			t.Errorf("%s, unzip -oq: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
		}
	}
}

// TestContractImplodedDataOfAnotherLengthAsInfoZIP: Info-ZIP tests such
// members, whatever their CRC, with the same status and the same lines,
// writes the same under -p, and extracts them to the same file. Its status
// and its lines when it extracts are compared where the CRC is another
// after the warning: otherwise the build macOS ships ends by what the CRC
// says alone, with 0 when it agrees, and ends the member's line.
func TestContractImplodedDataOfAnotherLengthAsInfoZIP(t *testing.T) {
	t.Parallel()

	for kind, odd := range misfits() {
		for _, spoiled := range []uint32{0, 1} {
			dir := resolved(t, t.TempDir())
			member := imploded("m", odd.Reads, odd.Flags, odd.Size, odd.Data)
			member.header.CRC32 ^= spoiled

			archive := buildRaw(t, filepath.Join(dir, "a.zip"), member)

			for _, option := range []string{"-t", "-tq", "-tqq", "-p"} {
				wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

				status, stdout, stderr := run(t, option, archive)
				if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
					t.Errorf(
						"%s, CRC^%d, unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
						kind,
						spoiled,
						option,
						status,
						stdout,
						stderr,
						wantStatus,
						wantStdout,
						wantStderr,
					)
				}
			}

			for _, option := range []string{"-o", "-oq"} {
				out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

				wantStatus, wantStdout, wantStderr := theirs(t, option, archive, "-d", theirOut)
				status, stdout, stderr := run(t, option, archive, "-d", out)

				if readFile(t, filepath.Join(out, "m")) != readFile(t, filepath.Join(theirOut, "m")) {
					t.Errorf("%s, CRC^%d, unzip %s: the file left is not Info-ZIP's", kind, spoiled, option)
				}

				if spoiled == 0 || odd.Used > len(odd.Data) {
					continue
				}

				if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout ||
					strings.ReplaceAll(stderr, out, theirOut) != wantStderr {
					t.Errorf(
						"%s, CRC^%d, unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
						kind,
						spoiled,
						option,
						status,
						stdout,
						stderr,
						wantStatus,
						wantStdout,
						wantStderr,
					)
				}
			}
		}
	}
}

// TestContractAnImplodedLink: a symbolic link whose target is imploded is
// made as Info-ZIP makes it, on a line that names it as exploded. When the
// target needed fewer bytes than the member holds, the link is made all
// the same after the warning, and its line is not ended.
func TestContractAnImplodedLink(t *testing.T) {
	t.Parallel()

	data := implodetest.Implode([]byte(linkTarget), 0)
	link := func(data []byte) raw {
		header := linked("l", linkTarget)
		header.Method = 6

		return raw{header: header, data: string(data)}
	}

	dir := resolved(t, t.TempDir())
	archive := buildRaw(t, filepath.Join(dir, "a.zip"), link(data))
	out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

	wantStatus, wantStdout, wantStderr := theirs(t, archive, "-d", theirOut)

	status, stdout, stderr := run(t, archive, "-d", out)
	if want := "Archive:  " + archive + "\n  exploding: " + filepath.Join(out, "l") + "  -> " + linkTarget +
		" \nfinishing deferred symbolic links:\n  " + filepath.Join(out, "l") + " -> " + linkTarget +
		"\n"; status != unzipcmd.ExitOK || stdout != want || stderr != "" || status != wantStatus ||
		strings.ReplaceAll(stdout, out, theirOut) != wantStdout || stderr != wantStderr {
		t.Errorf("unzip -d: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
			status, stdout, stderr, wantStatus, wantStdout, wantStderr)
	}

	if target, err := os.Readlink(filepath.Join(out, "l")); err != nil || target != linkTarget {
		t.Errorf("a link to %q, %v", target, err)
	}

	odd := implodetest.Case{Data: append(bytes.Clone(data), 0), Size: uint64(len(linkTarget)), Used: len(data)}
	archive = buildRaw(t, filepath.Join(dir, "more.zip"), link(odd.Data))
	out = filepath.Join(dir, "warned")

	status, stdout, stderr = run(t, archive, "-d", out)
	if want := "Archive:  " + archive + "\n  exploding: " + filepath.Join(out, "l") + "  -> " + linkTarget +
		" finishing deferred symbolic links:\n  " + filepath.Join(out, "l") + " -> " + linkTarget +
		"\n"; status != unzipcmd.ExitWarning || stdout != want || stderr != "\n"+requiring(odd, ".") {
		t.Errorf("a byte more, unzip -d: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	if target, err := os.Readlink(filepath.Join(out, "l")); err != nil || target != linkTarget {
		t.Errorf("a byte more: a link to %q, %v", target, err)
	}
}

// TestContractAnImplodedMemberIsReadAsItsLocalHeaderSays: the flags that
// say how a member was imploded are its local header's, as they are to
// Info-ZIP, and so are the two lengths it is read by, whatever the central
// directory has for them.
func TestContractAnImplodedMemberIsReadAsItsLocalHeaderSays(t *testing.T) {
	t.Parallel()

	content := strings.Repeat("Imploded, as Info-ZIP reads it.\n", 40)

	for _, flags := range []uint16{implode.Wide, implode.Coded} {
		for _, said := range []uint16{0, implode.Wide | implode.Coded} {
			archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"),
				imploded("m", content, flags, uint64(len(content)), implodetest.Implode([]byte(content), flags)))

			// The flags of the central header alone, the second place the
			// archive has the member's header in, and its two lengths.
			changed := []byte(readFile(t, archive))
			central := bytes.LastIndex(changed, []byte("PK\x01\x02"))
			changed[central+8] = byte(said)
			changed[central+20] += byte(said + 1)
			changed[central+24] -= byte(said + 1)

			if err := os.WriteFile(archive, changed, 0o644); err != nil {
				t.Fatal(err)
			}

			wantStatus, wantStdout, _ := theirs(t, "-p", archive)

			status, stdout, stderr := run(t, "-p", archive)
			if status != unzipcmd.ExitOK || stdout != content || stderr != "" || wantStatus != status ||
				wantStdout != stdout {
				t.Errorf(
					"flags %d, %d in the central directory, unzip -p: exit %d, %d bytes\nstderr %q\nInfo-ZIP: exit %d, %d bytes",
					flags,
					said,
					status,
					len(stdout),
					stderr,
					wantStatus,
					len(wantStdout),
				)
			}
		}
	}
}
