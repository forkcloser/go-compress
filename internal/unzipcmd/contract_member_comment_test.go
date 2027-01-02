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
