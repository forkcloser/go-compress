package unzipcmd_test

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// What Info-ZIP says of a comment the file ends in, after an empty line.
const curtailment = "\ncaution:  zipfile comment truncated\n"

// curtailed is the archive, which has no comment, with an end record that
// gives it one of more bytes than follow the record in the file.
func curtailed(says uint16, has string) func([]byte) []byte {
	return func(sound []byte) []byte {
		changed := bytes.Clone(sound)

		binary.LittleEndian.PutUint16(changed[endOf(changed)+20:], says)

		return append(changed, has...)
	}
}

// curtailments are comments the file ends in, and what is displayed of each
// after the line that names the archive, as in remarks: what the file has
// of the comment, as a whole comment is displayed, but with no line feed
// added after it. Where the archive is extracted the prompt of a pause is
// written on standard error, before what is said of the comment.
func curtailments() []remark {
	const prompt = "--- Press `Q' to quit, or any other key to continue ---" +
		"\r                                                         \r"

	plain := func(name string, says uint16, has, shown string) remark {
		return remark{name, curtailed(says, has), shown, [2]string{shown, ""}}
	}

	paused := func(name, has, shown, stdout, stderr string) remark {
		return remark{name, curtailed(9, has), shown, [2]string{stdout, stderr}}
	}

	return []remark{
		plain("nothing-of-it", 5, "", ""),
		plain("a-part", 10, "note", "note"),
		plain("all-but-a-byte", 5, "note", "note"),
		plain("a-line", 10, "note\n", "note\n"),
		plain("of-the-longest", 65535, strings.Repeat("x", 100), strings.Repeat("x", 100)),
		plain("a-nul", 10, "a\x00b", "a"),
		plain("a-carriage-return", 10, "line\r", "line"),
		plain("an-escape", 10, "\x1b", "^["),
		paused("a-pause", "a\x13", "a", "a", "\n"+prompt),
		paused("a-pause-first", "\x13", "", "", prompt),
		paused("a-pause-before-a-line-feed", "a\x13\n", "a\n", "a\n", prompt),
	}
}

// curtail writes a sound archive of two members, and one with each of the
// comments cut short, in a directory: the sound one's name and theirs.
func curtail(t *testing.T, dir string, cases []remark) (sound string, changed map[string]string) {
	t.Helper()

	archives := make([]displaced, 0, len(cases))
	for _, remark := range cases {
		archives = append(archives, displaced{name: remark.name, change: remark.change})
	}

	return written(t, dir, archives)
}

// TestContractACommentCutShortIsDisplayed: an archive whose file ends
// before the comment its end record says it has is read as the one without
// a comment is. What the file has of the comment is displayed, then
// Info-ZIP's words for it, on standard error and under -t on standard
// output, and the status is the warning's. Under -q and -p, where no
// comment is displayed, nothing is said and the status is 0.
func TestContractACommentCutShortIsDisplayed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound, changed := curtail(t, dir, curtailments())

	for _, remark := range curtailments() {
		archive := changed[remark.name]
		named := "Archive:  " + archive + "\n"
		without := func(args ...string) string {
			return of(mustRun(t, append(args, sound)...), sound, archive)
		}

		for flag, said := range map[string][2]string{"-l": {"", curtailment}, "-t": {curtailment, ""}} {
			want := strings.Replace(without(flag), named, named+remark.shown+said[0], 1)

			status, stdout, stderr := run(t, flag, archive)
			if status != unzipcmd.ExitWarning || stdout != want || stderr != said[1] {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q", remark.name, flag, status, stdout, stderr)
			}
		}

		for _, flag := range []string{"-ql", "-qql", "-tq", "-tqq", "-p", "-pq"} {
			if status, stdout, stderr := run(t, flag, archive); status != unzipcmd.ExitOK ||
				stdout != without(flag) || stderr != "" {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q", remark.name, flag, status, stdout, stderr)
			}
		}

		out := filepath.Join(dir, remark.name+".out")
		want := strings.Replace(without("-o", "-d", out), named, named+remark.extracted[0], 1)

		status, stdout, stderr := run(t, "-o", "-d", out, archive)
		if status != unzipcmd.ExitWarning || stdout != want || stderr != remark.extracted[1]+curtailment {
			t.Errorf("%s: unzip -o -d: exit %d\nstdout %q\nstderr %q", remark.name, status, stdout, stderr)
		}

		if status, stdout, stderr := run(t, "-oq", "-d", out, archive); status != unzipcmd.ExitOK ||
			stdout != "" || stderr != "" || readFile(t, filepath.Join(out, "b.txt")) != "bravo\n" {
			t.Errorf("%s: unzip -oq -d: exit %d\nstdout %q\nstderr %q", remark.name, status, stdout, stderr)
		}
	}
}

// oddlyCurtailed are files that end in a comment and are something else
// besides: after bytes the archive does not account for, with a directory
// shorter than its end record says, with a zip64 end record, with the
// locator of one that is not there, with the signature of an end record in
// what the file has of the comment, an archive without a member, and bytes
// that are no archive but for the signature of an end record.
func oddlyCurtailed() []remark {
	inner := "xxPK\x05\x06" + strings.Repeat("\x00", 16) + "\x50\x00yy"
	locator := "PK\x06\x07\x00\x00\x00\x00\x05\x00\x00\x00\x00\x00\x00\x00\x01\x00\x00\x00"

	located := func(sound []byte) []byte {
		end := endOf(sound)

		return append(append(bytes.Clone(sound[:end]), locator...), curtailed(7, "six")(sound)[end:]...)
	}

	none := func([]byte) []byte {
		return []byte("PK\x05\x06" + strings.Repeat("\x00", 16) + "\x09\x00abc")
	}

	noise := func([]byte) []byte {
		return []byte(strings.Repeat("\x01\x02\x03", 50) + "PK\x05\x06" + strings.Repeat("\xff", 18) + "tail")
	}

	return []remark{
		{name: "after-bytes", change: then(curtailed(10, "note"), after("JUNKJUNK"))},
		{name: "a-short-directory", change: then(field(lengthField, -10), curtailed(10, "note"))},
		{name: "a-zip64-record", change: then(wide(0), curtailed(7, "six"))},
		{name: "a-locator-alone", change: located},
		{name: "a-signature-in-it", change: curtailed(100, inner)},
		{name: "no-member", change: none},
		{name: "noise", change: noise},
	}
}

// TestContractACommentCutShortAsInfoZIP: a file that ends in the comment
// of its end record is listed, tested and extracted with Info-ZIP's status,
// standard output and standard error, whatever else the file is. But
// under -p for a file that holds no archive, where this command says a
// last line that Info-ZIP does not.
func TestContractACommentCutShortAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	cases := append(curtailments(), oddlyCurtailed()...)
	_, changed := curtail(t, dir, cases)

	for _, remark := range cases {
		archive := changed[remark.name]
		out := filepath.Join(dir, remark.name+".out")

		for _, args := range [][]string{
			{"-l", archive},
			{"-t", archive},
			{"-ql", archive},
			{"-tq", archive},
			{"-p", archive},
			{"-o", "-d", out, archive},
			{"-oq", "-d", out, archive},
		} {
			if remark.name == "a-locator-alone" && args[0] == "-p" {
				continue
			}

			wantStatus, wantStdout, wantStderr := theirs(t, args...)

			status, stdout, stderr := run(t, args...)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					remark.name, args[0], status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}

// TestContractACommentCutShortComesBeforeWhatIsSaidOfAnArchive: that the
// comment is cut short is said before anything else is said of the archive,
// and the status is that of the worst of what is said: the warning's with
// bytes before the archive, and for an archive without a member; the
// error's with a directory shorter than its end record says. Under -q the
// rest is said alone.
func TestContractACommentCutShortComesBeforeWhatIsSaidOfAnArchive(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, changed := curtail(t, dir, oddlyCurtailed())

	short := counted(extraBytes, "10 extra bytes") + counted(tooLong, "-10")

	for name, saying := range map[string]struct {
		shown, said string
		status      int
	}{
		"after-bytes":       {"note", counted(extraBytes, "8 extra bytes"), unzipcmd.ExitWarning},
		"a-short-directory": {"note", short, unzipcmd.ExitError},
		"no-member":         {"abc", "warning [NAME]:  zipfile is empty\n", unzipcmd.ExitWarning},
	} {
		archive := changed[name]
		said := of(saying.said, "NAME", archive)

		for flag, want := range map[string]string{"-l": curtailment + said, "-ql": said} {
			status, _, stderr := run(t, flag, archive)
			if status != saying.status || stderr != want {
				t.Errorf("%s: unzip %s: exit %d\nstderr %q", name, flag, status, stderr)
			}
		}

		shown := "Archive:  " + archive + "\n" + saying.shown + curtailment + said

		status, stdout, stderr := run(t, "-t", archive)
		if status != saying.status || !strings.HasPrefix(stdout, shown) || stderr != "" {
			t.Errorf("%s: unzip -t: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}
	}
}
