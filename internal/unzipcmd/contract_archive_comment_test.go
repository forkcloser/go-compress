package unzipcmd_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// remark is a comment of an archive and what is displayed of it after the
// line that names the archive: under -l and -t, and when the archive is
// extracted, on standard output and on standard error.
type remark struct {
	name      string
	change    func(sound []byte) []byte
	shown     string
	extracted [2]string
}

// remarks are comments as Info-ZIP displays them: up to the first NUL
// byte, without the carriage returns, an escape character as "^[", every
// other byte as it is, and a line feed after one that does not end with
// one, unless nothing of it is written. The byte 0x13 is a pause: it is
// not written, and where the archive is extracted the prompt is, with the
// line that covers it, on standard error, after the line feed that follows
// the byte when one does, and after one of its own when the display is not
// at the start of a line; no line feed is added to a comment that ends
// with the prompt. The comment is as long as the end record says, whatever
// follows it in the file.
func remarks() []remark {
	const prompt = "--- Press `Q' to quit, or any other key to continue ---" +
		"\r                                                         \r"

	plain := func(name, comment, shown string) remark {
		return remark{name, noted(comment), shown, [2]string{shown, ""}}
	}

	paused := func(name, comment, shown, stdout, stderr string) remark {
		return remark{name, noted(comment), shown, [2]string{stdout, stderr}}
	}

	return []remark{
		plain("two-lines", "first line\nsecond line", "first line\nsecond line\n"),
		plain("ends-with-a-line-feed", "ends with a line feed\n", "ends with a line feed\n"),
		plain("a-line-feed-alone", "\n", "\n"),
		plain("an-empty-line-last", "x\n\n", "x\n\n"),
		plain("carriage-returns", "a\r\nb\r\n", "a\nb\n"),
		plain("a-carriage-return-inside", "a\rb", "ab\n"),
		plain("a-carriage-return-last", "a\r", "a\n"),
		plain("carriage-returns-alone", "\r\r", ""),
		plain("an-escape", "x\x1b[31mred\x1b", "x^[[31mred^[\n"),
		plain("a-nul", "before\x00after\nnext\n", "before\n"),
		plain("a-nul-first", "\x00hidden\n", ""),
		plain("other-controls", "b\x07l\x08k\tt\x0bv\x0cf\x7f", "b\x07l\x08k\tt\x0bv\x0cf\x7f\n"),
		plain("high-bytes", "c\xc2\x9bx\xe9y", "c\xc2\x9bx\xe9y\n"),
		plain("as-long-as-can-be", strings.Repeat("x", 65535), strings.Repeat("x", 65535)+"\n"),
		paused("a-pause-inside", "one\x13two\n", "onetwo\n", "onetwo\n", "\n"+prompt),
		paused("a-pause-before-a-line-feed", "one\x13\ntwo\n", "one\ntwo\n", "one\ntwo\n", prompt),
		paused("a-pause-before-a-carriage-return", "one\x13\r\ntwo", "one\ntwo\n", "one\ntwo\n", prompt),
		paused("a-pause-first", "\x13one", "one\n", "one\n", prompt),
		paused("a-pause-last", "one\x13", "one\n", "one", "\n"+prompt),
		paused("a-pause-alone", "\x13", "", "", prompt),
		paused("two-pauses", "a\x13\x13b", "ab\n", "ab\n", "\n"+prompt+prompt),
		paused("a-pause-after-a-nul", "a\x00\x13", "a\n", "a\n", ""),
		{"bytes-after-it", then(noted("note"), followed("tail")), "note\n", [2]string{"note\n", ""}},
	}
}

// remarked writes a sound archive of two members, and one with each of the
// comments, in a directory: the sound one's name and theirs.
func remarked(t *testing.T, dir string) (sound string, changed map[string]string) {
	t.Helper()

	cases := make([]displaced, 0, len(remarks()))
	for _, remark := range remarks() {
		cases = append(cases, displaced{name: remark.name, change: remark.change})
	}

	return written(t, dir, cases)
}

// TestContractAnArchivesCommentIsDisplayed: the comment of an archive is
// displayed after the line that names the archive, when the archive is
// listed, tested or extracted, as Info-ZIP displays it, and the run goes on
// as on the archive without it. Nothing of it is written under -q, where
// the archive is not named, nor under -p.
func TestContractAnArchivesCommentIsDisplayed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound, changed := remarked(t, dir)

	for _, remark := range remarks() {
		archive := changed[remark.name]
		named := "Archive:  " + archive + "\n"
		without := func(args ...string) string {
			return of(mustRun(t, append(args, sound)...), sound, archive)
		}

		for _, flag := range []string{"-l", "-t"} {
			want := strings.Replace(without(flag), named, named+remark.shown, 1)

			if status, stdout, stderr := run(
				t,
				flag,
				archive,
			); status != unzipcmd.ExitOK || stdout != want ||
				stderr != "" {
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
		if status != unzipcmd.ExitOK || stdout != want || stderr != remark.extracted[1] {
			t.Errorf("%s: unzip -o -d: exit %d\nstdout %q\nstderr %q", remark.name, status, stdout, stderr)
		}

		if status, stdout, stderr := run(t, "-oq", "-d", out, archive); status != unzipcmd.ExitOK ||
			stdout != "" || stderr != "" {
			t.Errorf("%s: unzip -oq -d: exit %d\nstdout %q\nstderr %q", remark.name, status, stdout, stderr)
		}
	}
}

// TestContractAnArchivesCommentAsInfoZIP: an archive with a comment is
// listed, tested and extracted with Info-ZIP's status, standard output and
// standard error, the prompt of a pause included: Info-ZIP is given no key
// to read, and goes on.
func TestContractAnArchivesCommentAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, changed := remarked(t, dir)

	for _, remark := range remarks() {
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
			wantStatus, wantStdout, wantStderr := theirs(t, args...)

			status, stdout, stderr := run(t, args...)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					remark.name, args[0], status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}

// TestContractACommentComesBeforeWhatIsSaidOfAnArchive: the comment is
// displayed before anything is said of the archive it is the comment of:
// here, that the archive has no member.
func TestContractACommentComesBeforeWhatIsSaidOfAnArchive(t *testing.T) {
	t.Parallel()

	archive := build(t, filepath.Join(t.TempDir(), "empty.zip"))

	if err := os.WriteFile(archive, noted("of an empty one")([]byte(readFile(t, archive))), 0o644); err != nil {
		t.Fatal(err)
	}

	named := "Archive:  " + archive + "\nof an empty one\n"
	empty := "warning [" + archive + "]:  zipfile is empty\n"

	for flag, want := range map[string][2]string{
		"-l": {named, empty}, "-t": {named + empty, ""}, "-ql": {"", empty}, "-tq": {empty, ""},
	} {
		status, stdout, stderr := run(t, flag, archive)
		if status != unzipcmd.ExitWarning || stdout != want[0] || stderr != want[1] {
			t.Errorf("unzip %s: exit %d\nstdout %q\nstderr %q", flag, status, stdout, stderr)
		}
	}
}
