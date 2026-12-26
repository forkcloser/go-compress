package unzipcmd_test

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// endSaying is the end record of an archive without a member, which says
// its comment has that many bytes.
func endSaying(comment uint16) string {
	return "PK\x05\x06" + strings.Repeat("\x00", 16) + string(binary.LittleEndian.AppendUint16(nil, comment))
}

// endPast is an end record with no comment, which puts a directory of no
// length past where the record is.
func endPast() string {
	return "PK\x05\x06" + strings.Repeat("\x00", 12) + "\x00\x00\x01\x00\x00\x00"
}

// followed is the archive with bytes after it.
func followed(by string) func([]byte) []byte {
	return func(sound []byte) []byte {
		return append(bytes.Clone(sound), by...)
	}
}

// noted is the archive, which has no comment, with one.
func noted(comment string) func([]byte) []byte {
	return func(sound []byte) []byte {
		changed := bytes.Clone(sound)

		binary.LittleEndian.PutUint16(changed[endOf(changed)+20:], uint16(len(comment)))

		return append(changed, comment...)
	}
}

// another is an archive of one member, c.txt, as written.
func another(t *testing.T) string {
	t.Helper()

	return readFile(t, build(t, filepath.Join(t.TempDir(), "another.zip"),
		member{name: "c.txt", data: "charlie\n", store: true}))
}

// recordsInComments is the sound archive with a comment that holds the
// signature of an end record, and what the record there would be: an empty
// archive's, with no comment, one too long for the file, one that ends
// where the file ends or before; a record whose directory would be past
// it; all of another archive; two signatures and no record. The archive is sound each time, with a zip64 end record
// too, but after other bytes, which are said.
func recordsInComments(inner string) []displaced {
	sound := func(name string, change func([]byte) []byte) displaced {
		return displaced{name, change, "", unzipcmd.ExitOK, true}
	}

	return []displaced{
		sound("then-more", noted(endSaying(0)+"tail")),
		sound("at-the-end", noted(endSaying(0))),
		sound("too-long", noted(endSaying(500)+"tail")),
		sound("to-the-end", noted(endSaying(4)+"tail")),
		sound("before-the-end", noted(endSaying(2)+"tail")),
		sound("past-itself", noted(endPast())),
		sound("an-archive", noted(inner)),
		sound("an-archive-then-more", noted(inner+"tail")),
		sound("two-signatures", noted("PK\x05\x06 and PK\x05\x06 again, with more than a record is long")),
		sound("zip64-then-more", then(wide(0), noted(endSaying(0)+"tail"))),
		sound("zip64-at-the-end", then(wide(0), noted(endSaying(0)))),
		{
			"after-other-bytes", then(noted(endSaying(0)+"tail"), after("JUNKJUNK")),
			counted(extraBytes, "8 extra bytes"), unzipcmd.ExitWarning, true,
		},
	}
}

// shownOfRecords is what is displayed of the comment of each of
// recordsInComments, which is what the comment has before its first NUL
// byte: a signature, the start of another archive's first header with the
// low byte of the version it needs, or all of a comment that has none.
func shownOfRecords(name string) string {
	switch name {
	case "an-archive", "an-archive-then-more":
		return "PK\x03\x04\x14\n"
	case "two-signatures":
		return "PK\x05\x06 and PK\x05\x06 again, with more than a record is long\n"
	}

	return "PK\x05\x06\n"
}

// TestContractAnEndRecordInAComment: an archive whose comment holds the
// signature of an end record is read by its own end record, the one whose
// comment ends where the file ends, and not by what follows the signature
// in the comment: it is listed, tested, piped and extracted as it is
// without the comment, after the comment is displayed. Info-ZIP reads the record in the comment, and the
// archive is then empty to it, or the other archive, after bytes it does
// not account for.
func TestContractAnEndRecordInAComment(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cases := recordsInComments(another(t))
	sound, changed := written(t, dir, cases)

	for _, tc := range cases {
		tc.readsAfter(t, dir, sound, changed[tc.name], shownOfRecords(tc.name))
	}
}

// TestContractAnEndRecordInACommentIsReadByInfoZIP: Info-ZIP reads the
// record a comment holds, which is why it is not followed there: an archive
// of two members is empty to it, after the bytes that are the archive.
func TestContractAnEndRecordInACommentIsReadByInfoZIP(t *testing.T) {
	t.Parallel()

	_, changed := written(t, t.TempDir(), recordsInComments(another(t)))
	archive := changed["then-more"]

	status, stdout, _ := theirs(t, "-tq", archive)
	if status != unzipcmd.ExitWarning || !strings.Contains(stdout, "zipfile is empty") {
		t.Errorf("Info-ZIP -tq: exit %d\nstdout %q", status, stdout)
	}

	if status, stdout, stderr := run(t, "-tq", archive); status != unzipcmd.ExitOK ||
		stdout != "No errors detected in compressed data of "+archive+".\n" || stderr != "" {
		t.Errorf("unzip -tq: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// settledTwice is the sound archive with another archive for its comment,
// whose end record gives its directory the offset it has in the file: each
// of the two end records begins where its directory ends, and has a
// comment that ends where the file ends.
func settledTwice(inner string) func([]byte) []byte {
	return func(sound []byte) []byte {
		return noted(string(field(offsetField, len(sound))([]byte(inner))))(sound)
	}
}

// unsettled is a file no end record of which is the archive's by more than
// its place: other bytes, a zip64 locator that leads past itself, an end
// record whose comment is the rest of the file, and in that comment the
// end record of an archive without a member, then more.
func unsettled([]byte) []byte {
	file := []byte("JUNKJUNKPK\x06\x07\x00\x00\x00\x00")

	file = binary.LittleEndian.AppendUint64(file, 1000)
	file = binary.LittleEndian.AppendUint32(file, 1)

	return append(file, endSaying(26)+endSaying(0)+"tail"...)
}

// lastRecords are the files with more than one end record where the last
// one is the archive's, as it is to Info-ZIP: a signature a comment holds
// in its last bytes, where no record has room, is none; two records that
// both begin where their directory ends, with a comment to the end of the
// file; two that both have that comment, after other bytes; and a record
// that has it, but follows a zip64 locator that leads nowhere, before one
// that does not. The last one stands whatever follows its comment, in an
// archive whose directory is damaged too.
func lastRecords(inner string) []displaced {
	return []displaced{
		{name: "no-room", change: noted("see PK\x05\x06 here")},
		{name: "no-room-by-one", change: noted("PK\x05\x06" + strings.Repeat("c", 17))},
		{name: "settled-twice", change: settledTwice(inner)},
		{name: "after-other-bytes", change: then(noted(endSaying(0)), after("JUNKJUNK"))},
		{name: "after-other-bytes-to-the-end", change: then(noted(endSaying(4)+"tail"), after("JUNKJUNK"))},
		{name: "unsettled", change: unsettled},
		{name: "followed", change: then(unsigned(1), followed("tail"))},
	}
}

// TestContractTheLastEndRecordAsInfoZIP: where no end record is the
// archive's more than another, by where it begins and where its comment
// ends, the last one is, and the file is listed and tested with Info-ZIP's
// status, standard output and standard error.
func TestContractTheLastEndRecordAsInfoZIP(t *testing.T) {
	t.Parallel()

	cases := lastRecords(another(t))
	_, changed := written(t, t.TempDir(), cases)

	for _, tc := range cases {
		// The comment is not printed under -q.
		for _, option := range []string{"-ql", "-tq"} {
			wantStatus, wantStdout, wantStderr := theirs(t, option, changed[tc.name])

			status, stdout, stderr := run(t, option, changed[tc.name])
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("%s: unzip %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					tc.name, option, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}

// TestContractTheLastEndRecord: of two end records that both begin where
// their directory ends and have a comment that ends where the file ends,
// the last is read, and of two after other bytes that both have that
// comment: the listing is of the archive the comment holds, and the
// archive without a member is empty, after the bytes it does not account
// for.
func TestContractTheLastEndRecord(t *testing.T) {
	t.Parallel()

	_, changed := written(t, t.TempDir(), lastRecords(another(t)))

	if status, stdout, stderr := run(t, "-ql", changed["settled-twice"]); status != unzipcmd.ExitOK ||
		!strings.Contains(stdout, "c.txt") || strings.Contains(stdout, "a.txt") || stderr != "" {
		t.Errorf("unzip -ql: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	for name, extra := range map[string]string{
		"after-other-bytes": "282 extra bytes", "after-other-bytes-to-the-end": "282 extra bytes",
		"unsettled": "50 extra bytes",
	} {
		archive := changed[name]
		want := of(counted(extraBytes, extra), "NAME", archive) + "warning [" + archive + "]:  zipfile is empty\n"

		if status, _, stderr := run(t, "-ql", archive); status != unzipcmd.ExitWarning || stderr != want {
			t.Errorf("%s: unzip -ql: exit %d\nstderr %q\nwant %q", name, status, stderr, want)
		}
	}
}
