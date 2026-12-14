package unzipcmd_test

import (
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// nulLinks is a symbolic link "m" whose target holds a NUL byte, and what
// Info-ZIP makes of it: a link to what comes before that byte.
func nulLinks(t *testing.T) map[string]ofALength {
	t.Helper()

	const (
		target = "some\x00where"
		whole  = "  inflating: {m}  -> some \n" + finishing + "  {m} -> some\n"
	)

	// A deflated link to that target, its local header changed.
	link := func(target string, local func(*reading)) twoHeaded {
		said := func(change func(*reading)) func(*reading) {
			return func(r *reading) {
				r.method, r.crc, r.plain = 8, crc32.ChecksumIEEE([]byte(target)), uint32(len(target))

				if change != nil {
					change(r)
				}
			}
		}

		return twoHeaded{data: deflated(t, target), mode: 0o120777, central: said(nil), local: said(local)}
	}
	sum := crc32.ChecksumIEEE([]byte(target))

	return map[string]ofALength{
		"in the middle": {member: link(target, nil), stdout: whole, link: "some"},
		"in the middle, stored": {
			member: twoHeaded{data: target, mode: 0o120777},
			stdout: "    linking: {m}  -> some \n" + finishing + "  {m} -> some\n", link: "some",
		},
		"at the end": {
			member: link("somewhere\x00", nil),
			stdout: "  inflating: {m}  -> somewhere \n" + finishing + "  {m} -> somewhere\n", link: "somewhere",
		},
		"twice": {
			member: link("so\x00me\x00where", nil),
			stdout: "  inflating: {m}  -> so \n" + finishing + "  {m} -> so\n", link: "so",
		},
		"of another CRC": {
			member: link(target, func(r *reading) { r.crc = sum ^ 1 }), status: unzipcmd.ExitError,
			stdout: "  inflating: {m}  -> some " + finishing + "  {m} -> some\n",
			stderr: mismatched(sum, sum^1), link: "some",
		},
		"shorter by the local header, past the byte": {
			member: link(target, func(r *reading) { r.plain = 7 }), status: unzipcmd.ExitError, unmade: true,
			stdout: "  inflating: {m}  -> some \n" + finishing, stderr: notHeld,
			file: int64(len(target)),
		},
		"shorter by the local header, before the byte": {
			member: link(target, func(r *reading) { r.plain = 3 }), status: unzipcmd.ExitError, unmade: true,
			stdout: "  inflating: {m}  -> som \n" + finishing, stderr: notHeld,
			file: int64(len(target)),
		},
	}
}

// TestContractALinkTargetEndsAtANUL: a symbolic link's target ends at its
// first NUL byte, as it does to Info-ZIP, which keeps it as a string: the
// link's two lines show what comes before the byte, and the link is to
// that. What follows the byte is data all the same: it counts in the
// length the local header gives, and in the CRC.
func TestContractALinkTargetEndsAtANUL(t *testing.T) {
	t.Parallel()

	for name, tc := range nulLinks(t) {
		for _, option := range []string{"-o", "-oq"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()
				tc.extracted(t, option)
			})
		}
	}
}

// TestContractALinkTargetEndsAtANULAsInfoZIP: Info-ZIP extracts each of
// those links with the same status and the same lines, and leaves the
// same.
func TestContractALinkTargetEndsAtANULAsInfoZIP(t *testing.T) {
	t.Parallel()

	apple := appleBuild(t)

	for name, tc := range nulLinks(t) {
		for _, option := range []string{"-o", "-oq"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()
				tc.asInfoZIP(t, option, apple)
			})
		}
	}
}

// emptyTarget is a link whose target begins with a NUL byte: one to
// nothing.
func emptyTarget(t *testing.T) twoHeaded {
	t.Helper()

	const target = "\x00somewhere"

	said := func(r *reading) {
		r.method, r.crc, r.plain = 8, crc32.ChecksumIEEE([]byte(target)), uint32(len(target))
	}

	return twoHeaded{data: deflated(t, target), mode: 0o120777, central: said, local: said}
}

// TestContractALinkTargetThatBeginsWithANUL: a target that begins with a
// NUL byte is no target at all, and the link is one to nothing where the
// system makes such a link, as macOS does; where it does not, that is
// what the system refuses.
func TestContractALinkTargetThatBeginsWithANUL(t *testing.T) {
	t.Parallel()

	archive, dir := emptyTarget(t).archive(t)
	out := filepath.Join(dir, "out")
	path := filepath.Join(out, "m")
	listed := "Archive:  " + archive + "\n  inflating: " + path + "  ->  \n" + finishing + "  " + path + " -> \n"

	status, stdout, stderr := run(t, "-o", archive, "-d", out)

	if os.Symlink("", filepath.Join(dir, "probe")) != nil {
		if status != unzipcmd.ExitError || stdout != listed ||
			!strings.HasPrefix(stderr, path+":  cannot create symbolic link: ") {
			t.Errorf("exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
		}

		if _, err := os.Lstat(path); err == nil {
			t.Error("something is left at the link's name")
		}

		return
	}

	if status != unzipcmd.ExitOK || stdout != listed || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	if target, err := os.Readlink(path); err != nil || target != "" {
		t.Errorf("a link to %q, %v", target, err)
	}
}

// TestContractALinkTargetThatBeginsWithANULAsInfoZIP: where the system
// makes a link to nothing, Info-ZIP extracts that link with the same
// status and the same lines, and leaves the same.
func TestContractALinkTargetThatBeginsWithANULAsInfoZIP(t *testing.T) {
	t.Parallel()

	if os.Symlink("", filepath.Join(t.TempDir(), "probe")) != nil {
		t.Skip("this system makes no link to nothing; what it refuses is said in other tests")
	}

	for _, option := range []string{"-o", "-oq"} {
		ofALength{member: emptyTarget(t)}.asInfoZIP(t, option, false)
	}
}

// nulReplaced is archives of a link "x" to "some", its target ended by a
// NUL byte that more data follows, and after it a file of that name: by
// what the file holds, with whether Info-ZIP takes it for the file that
// stood for the link.
func nulReplaced(t *testing.T) map[string]struct {
	archive string
	taken   bool
} {
	t.Helper()

	const target = "some\x00where"

	archives := map[string]struct {
		archive string
		taken   bool
	}{
		"some\x00other": {taken: true},
		"someXwhere":    {},
		"somewhere!":    {},
		"some\x00":      {},
	}

	for later, tc := range archives {
		tc.archive = buildRaw(t, filepath.Join(t.TempDir(), "a.zip"),
			raw{header: linked("x", target), data: target}, raw{header: stored("x", later), data: later})
		archives[later] = tc
	}

	return archives
}

// TestContractALinkWithANULReplacedBeforeTheEnd: the file that stands for
// such a link is the link's as long as it is of the same length and
// begins with the target and the NUL byte that ends it, which is how
// Info-ZIP compares the two: a later entry of the link's name that does,
// under -o, is taken for that file, and the link is made in its place.
// One of another length, or that holds another byte there, stays, and the
// link is said to have failed: status 2.
func TestContractALinkWithANULReplacedBeforeTheEnd(t *testing.T) {
	t.Parallel()

	for later, tc := range nulReplaced(t) {
		out := filepath.Join(t.TempDir(), "out")
		path := filepath.Join(out, "x")

		wantStdout := "Archive:  " + tc.archive + "\n    linking: " + path + "  -> some \n extracting: " + path +
			"  \n" + finishing
		wantStderr := saidOf(notHeld, path, false)

		if tc.taken {
			wantStdout += "  " + path + " -> some\n"
			wantStderr = ""
		}

		wantStatus := unzipcmd.ExitError
		if tc.taken {
			wantStatus = unzipcmd.ExitOK
		}

		status, stdout, stderr := run(t, "-o", tc.archive, "-d", out)
		if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
			t.Errorf("%q: exit %d\nstdout %q\nstderr %q\nwant stdout %q\nstderr %q",
				later, status, stdout, stderr, wantStdout, wantStderr)
		}

		if tc.taken {
			if got, err := os.Readlink(path); err != nil || got != "some" {
				t.Errorf("%q: a link to %q, %v", later, got, err)
			}

			continue
		}

		if got := readFile(t, path); got != later {
			t.Errorf("%q: the file holds %q", later, got)
		}
	}
}

// TestContractALinkWithANULReplacedBeforeTheEndAsInfoZIP: Info-ZIP writes
// the same of each of those archives on both streams, and leaves the
// same; its build for macOS ends with the same status, 2 after the link
// it does not make, where its source leaves the status as it was.
func TestContractALinkWithANULReplacedBeforeTheEndAsInfoZIP(t *testing.T) {
	t.Parallel()

	apple := appleBuild(t)

	for later, tc := range nulReplaced(t) {
		out, theirOut := resolved(t, t.TempDir()), resolved(t, t.TempDir())

		wantStatus, wantStdout, wantStderr := theirs(t, "-o", tc.archive, "-d", theirOut)

		if !apple && !tc.taken {
			if wantStatus != unzipcmd.ExitOK {
				t.Errorf("%q: Info-ZIP's source: exit %d", later, wantStatus)
			}

			wantStatus = unzipcmd.ExitError
		}

		status, stdout, stderr := run(t, "-o", tc.archive, "-d", out)
		if status != wantStatus || stdout != strings.ReplaceAll(wantStdout, theirOut, out) ||
			stderr != strings.ReplaceAll(wantStderr, theirOut, out) {
			t.Errorf("%q: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				later, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}

		if mine, theirFile := left(
			t,
			filepath.Join(out, "x"),
		), left(
			t,
			filepath.Join(theirOut, "x"),
		); mine != theirFile {
			t.Errorf("%q: left %s, Info-ZIP %s", later, mine, theirFile)
		}
	}
}
