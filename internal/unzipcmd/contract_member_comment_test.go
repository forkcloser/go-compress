package unzipcmd_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// memberRemarks are comments of members, and what a listing displays of
// each after its member's line: what is displayed of an archive's comment,
// as in remarks, a pause byte left out and nothing paused.
func memberRemarks() [][2]string {
	return [][2]string{
		{"about a", "about a\n"},
		{"", ""},
		{"first line\nsecond line", "first line\nsecond line\n"},
		{"ends with a line feed\n", "ends with a line feed\n"},
		{"\n", "\n"},
		{"x\n\n", "x\n\n"},
		{"a\r\nb\r\n", "a\nb\n"},
		{"a\rb", "ab\n"},
		{"\r\r", ""},
		{"x\x1b[31mred\x1b", "x^[[31mred^[\n"},
		{"before\x00after\nnext\n", "before\n"},
		{"\x00hidden\n", ""},
		{"b\x07l\x08k\tt\x0bv\x0cf\x7f", "b\x07l\x08k\tt\x0bv\x0cf\x7f\n"},
		{"c\xc2\x9bx\xe9y\x80\xff", "c\xc2\x9bx\xe9y\x80\xff\n"},
		{"one\x13two", "onetwo\n"},
		{"one\x13\ntwo", "one\ntwo\n"},
		{"\x13", ""},
		{"a\x13", "a\n"},
		{strings.Repeat("x", 65535), strings.Repeat("x", 65535) + "\n"},
	}
}

// commented writes two archives of the same stored members in a directory,
// one with those comments, each on the member numbered as it is, and one
// without any, and gives their names.
func commented(t *testing.T, dir string) (with, without string) {
	t.Helper()

	var noted, bare []member

	for index, remark := range memberRemarks() {
		name := fmt.Sprintf("m%02d.txt", index)
		bare = append(bare, member{name: name, data: name + "\n", store: true})
		noted = append(noted, member{name: name, data: name + "\n", store: true, comment: remark[0]})
	}

	with = build(t, filepath.Join(dir, "with.zip"), noted...)
	without = build(t, filepath.Join(dir, "without.zip"), bare...)

	return with, without
}

// TestContractAMembersCommentIsListed: a listing displays the comment of a
// member after the member's line, as the comment of an archive is
// displayed, and pauses at nothing; a member without one has its line
// alone. No comment of a member is written under -q, nor when the archive
// is tested, piped or extracted, where nothing pauses either.
func TestContractAMembersCommentIsListed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	with, without := commented(t, dir)

	bare := func(args ...string) string {
		return of(mustRun(t, append(args, without)...), without, with)
	}

	want := bare("-l")

	for index, remark := range memberRemarks() {
		line := fmt.Sprintf("   m%02d.txt\n", index)
		want = strings.Replace(want, line, line+remark[1], 1)
	}

	if status, stdout, stderr := run(t, "-l", with); status != unzipcmd.ExitOK || stdout != want || stderr != "" {
		t.Errorf("unzip -l: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	out := filepath.Join(dir, "out")

	for _, args := range [][]string{{"-ql"}, {"-qql"}, {"-t"}, {"-tq"}, {"-p"}, {"-o", "-d", out}, {"-oq", "-d", out}} {
		if status, stdout, stderr := run(t, append(args, with)...); status != unzipcmd.ExitOK ||
			stdout != bare(args...) || stderr != "" {
			t.Errorf("unzip %s: exit %d\nstdout %q\nstderr %q", args[0], status, stdout, stderr)
		}
	}
}

// TestContractOnlyAListedMembersCommentIsDisplayed: the comment displayed
// is that of a member the listing has a line for, and of no member a
// pattern leaves out or -x excludes.
func TestContractOnlyAListedMembersCommentIsDisplayed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	with, without := commented(t, dir)

	for _, args := range [][]string{{"m02.txt"}, {"m0[02].txt"}, {"m0?.txt", "-x", "m00.txt"}, {"m01.txt"}} {
		asked := append([]string{"-l", without}, args...)
		want := of(mustRun(t, asked...), without, with)

		for index, remark := range memberRemarks() {
			line := fmt.Sprintf("   m%02d.txt\n", index)
			want = strings.Replace(want, line, line+remark[1], 1)
		}

		asked[1] = with

		if status, stdout, stderr := run(t, asked...); status != unzipcmd.ExitOK || stdout != want || stderr != "" {
			t.Errorf("unzip %s: exit %d\nstdout %q\nstderr %q", strings.Join(asked, " "), status, stdout, stderr)
		}
	}
}

// TestContractAMembersCommentAsInfoZIP: an archive whose members have
// comments, and one that has a comment of its own besides, are listed,
// tested, piped and extracted with Info-ZIP's status, standard output and
// standard error.
func TestContractAMembersCommentAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	with, _ := commented(t, dir)

	both := filepath.Join(dir, "both.zip")
	if err := os.WriteFile(both, noted("of the archive")([]byte(readFile(t, with))), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, archive := range []string{with, both} {
		out := archive + ".out"

		for _, args := range [][]string{
			{"-l", archive},
			{"-ql", archive},
			{"-qql", archive},
			{"-l", archive, "m02.txt"},
			{"-l", archive, "m0?.txt", "-x", "m00.txt"},
			{"-t", archive},
			{"-p", archive},
			{"-o", "-d", out, archive},
		} {
			wantStatus, wantStdout, wantStderr := theirs(t, args...)

			status, stdout, stderr := run(t, args...)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					strings.Join(args, " "), status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}

// TestContractCommentsInADirectoryTheFileEndsIn: where the file ends in
// the comment of a header, a listing displays what the file has of that
// comment, the end record's signature after it, with no line feed added,
// and the comments of the members before it whole; where the file ends in
// a header before its comment, here 23 bytes into it, so that the 22 of
// the end record after it leave its fixed part a byte short, the comments
// of the members before it are whole, the last one too. The status is 51,
// and Info-ZIP lists the same;
// it tests the same where the file ends in the comment, and where it ends
// before it names the member before as one with a bad name.
func TestContractCommentsInADirectoryTheFileEndsIn(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sound := build(t, filepath.Join(dir, "sound.zip"),
		member{name: "m0.txt", data: "zero\n", store: true, comment: "one"},
		member{name: "m1.txt", data: "one\n", store: true, comment: "two"},
		member{name: "m2.txt", data: "two\n", store: true, comment: "three"})
	lines := strings.SplitAfter(mustRun(t, "-qql", sound), "\n")

	for name, tc := range map[string]struct {
		change   func([]byte) []byte
		listed   string
		compared []string
	}{
		"in-its-comment": {
			overrun(2, 5), lines[0] + "one\n" + lines[1] + "two\n" + lines[2] + "threePK\x05\x06",
			[]string{"-l", "-ql", "-t"},
		},
		"before-it": {endedAt(23), lines[0] + "one\n" + lines[1] + "two\n", []string{"-l", "-ql"}},
	} {
		archive := filepath.Join(dir, name+".zip")
		if err := os.WriteFile(archive, tc.change([]byte(readFile(t, sound))), 0o644); err != nil {
			t.Fatal(err)
		}

		want := "Archive:  " + archive + "\n  Length      Date    Time    Name\n---------  ---------- -----   ----\n" +
			tc.listed

		status, stdout, stderr := run(t, "-l", archive)
		if status != unzipcmd.ExitEnd || stdout != want || stderr != "" {
			t.Errorf("%s: unzip -l: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		for _, flag := range tc.compared {
			wantStatus, wantStdout, wantStderr := theirs(t, flag, archive)

			status, stdout, stderr := run(t, flag, archive)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					name, flag, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}

// TestContractAHeaderTheFileEndsInTheCommentOfAnywhere: the header the
// file ends in the comment of is read wherever it stands in its directory:
// here with the length it gives its comment from 4084 to 4108 bytes after
// the directory's start, by the length of the name before it.
func TestContractAHeaderTheFileEndsInTheCommentOfAnywhere(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for length := 4006; length <= 4030; length++ {
		long := strings.Repeat("n", length)
		sound := build(t, filepath.Join(dir, fmt.Sprintf("sound%d.zip", length)),
			member{name: long, data: "zero\n", store: true},
			member{name: "m1.txt", data: "one\n", store: true})

		archive := filepath.Join(dir, fmt.Sprintf("far%d.zip", length))
		if err := os.WriteFile(archive, overrun(1, 60000)([]byte(readFile(t, sound))), 0o644); err != nil {
			t.Fatal(err)
		}

		status, stdout, stderr := run(t, "-qql", archive, "m1.txt")
		if status != unzipcmd.ExitEnd || stdout != mustRun(t, "-qql", sound, "m1.txt") || stderr != "" {
			t.Errorf("a name of %d bytes: unzip -qql: exit %d\nstdout %q\nstderr %q", length, status, stdout, stderr)
		}

		status, stdout, stderr = run(t, "-p", archive)
		if status != unzipcmd.ExitEnd || stdout != "zero\none\n" || stderr != "" {
			t.Errorf("a name of %d bytes: unzip -p: exit %d\nstdout %q\nstderr %q", length, status, stdout, stderr)
		}
	}
}
