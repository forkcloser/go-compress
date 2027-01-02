package unzipcmd_test

import (
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// What Info-ZIP writes of a link "{m}": where its targets are listed, of
// the file whose data is not the target it showed, and of the data that
// is shorter than the target its header gives.
const (
	finishing = "finishing deferred symbolic links:\n"
	notHeld   = "warning:  deferred symlink ({m}) failed:\n          invalid placeholder file\n"
	notRead   = "warning:  symbolic link ({m}) failed\n"
)

// ofALength is a symbolic link "m" to linkTarget by what its headers say
// of the target's length, and what Info-ZIP makes of it without -q: its
// status, the two streams, with "{m}" for the path and "{at}" for what
// comes before a CRC, and the link, or the file of that length it leaves.
// The status is that of its build for macOS; where it comes of a link not
// made and nothing else, Info-ZIP's source has none.
type ofALength struct {
	member         twoHeaded
	status         int
	stdout, stderr string
	link           string
	file           int64
	unmade         bool
}

func linkLengths(t *testing.T) map[string]ofALength {
	t.Helper()

	const (
		whole  = "  inflating: {m}  -> " + linkTarget + " \n" + finishing + "  {m} -> " + linkTarget + "\n"
		asIs   = "    linking: {m}  -> " + linkTarget + " \n" + finishing + "  {m} -> " + linkTarget + "\n"
		length = uint32(len(linkTarget))
	)

	packed := deflated(t, linkTarget)
	sum := crc32.ChecksumIEEE([]byte(linkTarget))

	// A deflated link whose headers say the truth, but for those changes.
	link := func(central, local func(*reading)) twoHeaded {
		truth := func(change func(*reading)) func(*reading) {
			return func(r *reading) {
				r.method, r.crc, r.plain = 8, sum, length

				if change != nil {
					change(r)
				}
			}
		}

		return twoHeaded{data: packed, mode: 0o120777, central: truth(central), local: truth(local)}
	}
	stored := func(local func(*reading)) twoHeaded {
		return twoHeaded{data: linkTarget, mode: 0o120777, local: local}
	}
	plain := func(length uint32) func(*reading) { return func(r *reading) { r.plain = length } }
	spoiled := func(length uint32) func(*reading) {
		return func(r *reading) { r.plain, r.crc = length, sum^1 }
	}

	return map[string]ofALength{
		"as long as its target": {member: link(nil, nil), stdout: whole, link: linkTarget},
		"shorter": {
			member: link(nil, plain(10)),
			status: unzipcmd.ExitError, unmade: true,
			stdout: "  inflating: {m}  -> some/where \n" + finishing, stderr: notHeld,
			file: int64(length),
		},
		"of one byte": {
			member: link(nil, plain(1)),
			status: unzipcmd.ExitError, unmade: true,
			stdout: "  inflating: {m}  -> s \n" + finishing, stderr: notHeld,
			file: int64(length),
		},
		"longer": {
			member: link(nil, plain(length+1)),
			status: unzipcmd.ExitWarning, unmade: true,
			stdout: "  inflating: {m}  ", stderr: notRead,
			file: int64(length),
		},
		"of no length": {
			member: link(nil, plain(0)), stdout: "  inflating: {m}  \n", file: int64(length),
		},
		"shorter, of another CRC": {
			member: link(spoiled(length), spoiled(10)), status: unzipcmd.ExitError,
			stdout: "  inflating: {m}  -> some/where " + finishing, stderr: mismatched(sum, sum^1) + notHeld,
			file: int64(length),
		},
		"longer, of another CRC": {
			member: link(spoiled(length), spoiled(length+1)), status: unzipcmd.ExitError,
			stdout: "  inflating: {m}  ", stderr: notRead + mismatched(sum, sum^1),
			file: int64(length),
		},
		"left to the end": {
			member: link(nil, func(r *reading) { r.flags, r.crc, r.packed, r.plain = 8, 0, 0, 0 }),
			stdout: whole, link: linkTarget,
		},
		"shorter in the directory alone": {member: link(plain(10), nil), stdout: whole, link: linkTarget},
		"longer in the directory alone":  {member: link(plain(length+1), nil), stdout: whole, link: linkTarget},
		"of no length in the directory alone": {
			member: link(plain(0), nil), stdout: whole, link: linkTarget,
		},
		"stored, shorter": {
			member: stored(plain(10)), status: unzipcmd.ExitWarning,
			stdout: asIs, stderr: twoLengths("10", "16"), link: linkTarget,
		},
		"stored, longer": {
			member: stored(plain(length + 1)), status: unzipcmd.ExitWarning,
			stdout: asIs, stderr: twoLengths("17", "16"), link: linkTarget,
		},
		"stored, of no length": {
			member: stored(plain(0)), status: unzipcmd.ExitWarning,
			stdout: asIs, stderr: twoLengths("0", "16"), link: linkTarget,
		},
		"of a method its local header alone names": {
			member: link(nil, func(r *reading) { r.method = 99 }), status: unzipcmd.ExitWarning,
			stderr: "{m}:  unknown compression method\n",
		},
		"stored, of a method its local header alone names": {
			member: stored(func(r *reading) { r.method = 99 }), status: unzipcmd.ExitWarning,
			stderr: "{m}:  unknown compression method\n",
		},
		"stored, and none of it held": {
			member: stored(func(r *reading) { r.packed = 0 }), status: unzipcmd.ExitError,
			stdout: " extracting: {m}  ", stderr: twoLengths("16", "0") + mismatched(0, sum),
		},
	}
}

// mismatched is Info-ZIP's words for those two CRCs, after "{at}" for what
// comes before them.
func mismatched(found, said uint32) string {
	return fmt.Sprintf("{at}bad CRC %08x  (should be %08x)\n", found, said)
}

// saidOf is those lines for that path, a CRC said after the member's line,
// or on a line of its own that the path begins.
func saidOf(lines, path string, quiet bool) string {
	before := " "
	if quiet {
		before = path + "  "
	}

	return strings.ReplaceAll(strings.ReplaceAll(lines, "{at}", before), "{m}", path)
}

// TestContractALinkIsAsLongAsItsLocalHeaderSays: a symbolic link's target
// is as many bytes of its data as its local header says, as it is to
// Info-ZIP, whatever the central directory says. Where the data is longer
// the link's line shows that much of it, and no link is made: the file
// that holds the data is left, with Info-ZIP's warning at the end, and
// the status is 2. Where the data is shorter no target is shown, the
// warning is another, after which the line is not ended, the file is
// left, and the status is 1. A header that gives no length makes a file
// of the link. A stored link is as long as the data its local header
// says it holds, which may be none: then it is a file, and an empty one.
// So is what is left of a link whose local header names a method there
// is no reading.
func TestContractALinkIsAsLongAsItsLocalHeaderSays(t *testing.T) {
	t.Parallel()

	for name, tc := range linkLengths(t) {
		for _, option := range []string{"-o", "-oq"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()
				tc.extracted(t, option)
			})
		}
	}
}

// extracted fails the test unless the link is extracted, under that
// option, with its status, its lines and what it is to leave.
func (l ofALength) extracted(t *testing.T, option string) {
	t.Helper()

	archive, dir := l.member.archive(t)
	out := filepath.Join(dir, "out")
	path := filepath.Join(out, "m")

	wantStdout := "Archive:  " + archive + "\n" + saidOf(l.stdout, path, false)
	if option == "-oq" {
		wantStdout = ""
	}

	wantStderr := saidOf(l.stderr, path, option == "-oq")

	status, stdout, stderr := run(t, option, archive, "-d", out)
	if status != l.status || stdout != wantStdout || stderr != wantStderr {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nwant %d\nstdout %q\nstderr %q",
			status, stdout, stderr, l.status, wantStdout, wantStderr)
	}

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}

	if l.link == "" {
		if !info.Mode().IsRegular() || info.Size() != l.file {
			t.Errorf("left %v of %d bytes, want a file of %d", info.Mode(), info.Size(), l.file)
		}

		return
	}

	if target, err := os.Readlink(path); err != nil || target != l.link {
		t.Errorf("a link to %q, %v", target, err)
	}
}

// TestContractALinkOfALengthAsInfoZIP: Info-ZIP extracts each of those
// links with the same status and the same lines, and leaves the same link
// or the same file, of the same mode. That is its build for macOS, which
// says of itself that it is modified. Info-ZIP's source leaves the status
// as it was after a link it does not make (close_outfile in unix.c and
// set_deferred_symlink in extract.c return nothing), and so ends the line
// of one whose data is short: it is not followed in that.
func TestContractALinkOfALengthAsInfoZIP(t *testing.T) {
	t.Parallel()

	apple := appleBuild(t)

	for name, tc := range linkLengths(t) {
		for _, option := range []string{"-o", "-oq"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()
				tc.asInfoZIP(t, option, apple)
			})
		}
	}
}

// appleBuild is whether the Info-ZIP at hand says of itself that Apple
// modified it.
func appleBuild(t *testing.T) bool {
	t.Helper()

	_, banner, _ := theirs(t, "-v")

	return strings.Contains(banner, "modifications by Apple")
}

// asInfoZIP fails the test unless Info-ZIP extracts the link, under that
// option, with the same status and lines, and leaves the same, but for
// what its source does of a link that is not made.
func (l ofALength) asInfoZIP(t *testing.T, option string, apple bool) {
	t.Helper()

	archive, _ := l.member.archive(t)

	// Whole, since the system's unzip may write the path it resolved.
	out, theirOut := resolved(t, t.TempDir()), resolved(t, t.TempDir())

	wantStatus, wantStdout, wantStderr := theirs(t, option, archive, "-d", theirOut)

	if !apple && l.unmade {
		if wantStatus != unzipcmd.ExitOK {
			t.Errorf("Info-ZIP's source: exit %d", wantStatus)
		}

		wantStatus = l.status

		if l.status == unzipcmd.ExitWarning && option == "-o" {
			wantStdout = strings.TrimSuffix(wantStdout, "\n")
		}
	}

	status, stdout, stderr := run(t, option, archive, "-d", out)
	if status != wantStatus || stdout != strings.ReplaceAll(wantStdout, theirOut, out) ||
		stderr != strings.ReplaceAll(wantStderr, theirOut, out) {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
			status, stdout, stderr, wantStatus, wantStdout, wantStderr)
	}

	created, wantCreated := under(t, out), under(t, theirOut)
	if !slices.Equal(created, wantCreated) {
		t.Fatalf("created %q, Info-ZIP %q", created, wantCreated)
	}

	for _, file := range created {
		mine, theirFile := left(t, filepath.Join(out, file)), left(t, filepath.Join(theirOut, file))
		if mine != theirFile {
			t.Errorf("%s is %s, Info-ZIP's %s", file, mine, theirFile)
		}
	}
}

// writtenOfALink is how much is written of the target of those links
// before it stops inflating: two windows.
const writtenOfALink = 131072

// uninflatingLinks is a symbolic link "m" whose target stops inflating
// after two windows of it are written, by the length its local header
// gives the target, with whether that much was written.
func uninflatingLinks() map[string]struct {
	member  twoHeaded
	written bool
} {
	text := strings.Repeat(linkTarget, 16000)
	packed := spoiledBlocks(text, 16384, 8)

	link := func(length uint32) twoHeaded {
		said := func(length uint32) func(*reading) {
			return func(r *reading) { r.method, r.crc, r.plain = 8, crc32.ChecksumIEEE([]byte(text)), length }
		}

		return twoHeaded{data: packed, mode: 0o120777, central: said(uint32(len(text))), local: said(length)}
	}

	return map[string]struct {
		member  twoHeaded
		written bool
	}{
		"shorter than what is written": {link(10), true},
		"a byte longer":                {link(writtenOfALink + 1), false},
		"as long as its target":        {link(uint32(len(text))), false},
	}
}

// TestContractALinkWhoseTargetStopsInflatingAfterItsLength: of a link whose
// target stops inflating, the windows written before that are what there
// is to read: where they hold as many bytes as the local header gives the
// target, that many are shown as the target after Info-ZIP's lines for
// such data, and the file, which holds more, is left with the warning at
// the end; where they hold fewer the link has failed at once. Status 2.
func TestContractALinkWhoseTargetStopsInflatingAfterItsLength(t *testing.T) {
	t.Parallel()

	for name, tc := range uninflatingLinks() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			archive, dir := tc.member.archive(t)
			out := filepath.Join(dir, "out")
			path := filepath.Join(out, "m")

			wantStdout := "Archive:  " + archive + "\n  inflating: " + path + "  "
			wantStderr := "\n  error:  " + notInflating + "\n" + saidOf(notRead, path, false)
			quietly := "  error:  " + notInflating + " " + path + "\n" + saidOf(notRead, path, true)

			if tc.written {
				wantStdout += "-> some/where " + finishing
				wantStderr = "\n  error:  " + notInflating + "\n" + saidOf(notHeld, path, false)
				quietly = "  error:  " + notInflating + " " + path + "\n" + saidOf(notHeld, path, true)
			}

			status, stdout, stderr := run(t, "-o", archive, "-d", out)
			if status != unzipcmd.ExitError || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("exit %d\nstdout %q\nstderr %q\nwant stdout %q\nstderr %q",
					status, stdout, stderr, wantStdout, wantStderr)
			}

			if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() != writtenOfALink {
				t.Errorf("-o: %v, %v", info, err)
			}

			status, stdout, stderr = run(t, "-oq", archive, "-d", out)
			if status != unzipcmd.ExitError || stdout != "" || stderr != quietly {
				t.Errorf("-oq: exit %d\nstdout %q\nstderr %q\nwant stderr %q", status, stdout, stderr, quietly)
			}

			if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() != writtenOfALink {
				t.Errorf("-oq: %v, %v", info, err)
			}
		})
	}
}

// TestContractALinkWhoseTargetStopsInflatingAsInfoZIP: Info-ZIP extracts
// each of those links with the same status and the same lines, and leaves
// the same file. After data that does not inflate the build macOS ships
// adds a line for the CRC, as it does of a file: that line is taken out
// of what is compared.
func TestContractALinkWhoseTargetStopsInflatingAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, tc := range uninflatingLinks() {
		for _, option := range []string{"-o", "-oq"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				archive, _ := tc.member.archive(t)
				out, theirOut := resolved(t, t.TempDir()), resolved(t, t.TempDir())

				wantStatus, wantStdout, wantStderr := theirs(t, option, archive, "-d", theirOut)

				wantStderr = strings.Join(slices.DeleteFunc(strings.SplitAfter(wantStderr, "\n"),
					func(line string) bool { return strings.Contains(line, "bad CRC") }), "")

				status, stdout, stderr := run(t, option, archive, "-d", out)
				if status != wantStatus || stdout != strings.ReplaceAll(wantStdout, theirOut, out) ||
					stderr != strings.ReplaceAll(wantStderr, theirOut, out) {
					t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
						status, stdout, stderr, wantStatus, wantStdout, wantStderr)
				}

				mine, theirFile := left(t, filepath.Join(out, "m")), left(t, filepath.Join(theirOut, "m"))
				if mine != theirFile {
					t.Errorf("left %s, Info-ZIP %s", mine, theirFile)
				}
			})
		}
	}
}

// TestContractALongLinkTargetIsReadToItsEnd: a target longer than any
// system takes is read to its end all the same, and what is said of its
// CRC is what is said of any link's, before the system refuses the link.
func TestContractALongLinkTargetIsReadToItsEnd(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("what Windows says of a link it does not make depends on the account")
	}

	text := strings.Repeat("x", 70*1024)
	sum := crc32.ChecksumIEEE([]byte(text))

	said := func(r *reading) { r.method, r.crc, r.plain = 8, sum^1, uint32(len(text)) }
	archive, dir := twoHeaded{data: deflated(t, text), mode: 0o120777, central: said, local: said}.archive(t)
	path := filepath.Join(dir, "out", "m")

	status, stdout, stderr := run(t, "-oq", archive, "-d", filepath.Join(dir, "out"))
	if mismatch := fmt.Sprintf(
		"%s  bad CRC %08x  (should be %08x)\n",
		path,
		sum,
		sum^1,
	); status != unzipcmd.ExitError ||
		stdout != "" || !strings.HasPrefix(stderr, mismatch) ||
		strings.Count(stderr, "\n") != 2 {
		t.Errorf("exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	if _, err := os.Lstat(path); err == nil {
		t.Error("something is left at the link's name")
	}
}
