package tarcmd_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// failingAfter serves n bytes of data, then fails with err.
type failingAfter struct {
	data []byte
	n    int
	err  error
}

func (f *failingAfter) Read(p []byte) (int, error) {
	if f.n == 0 {
		return 0, f.err
	}

	k := copy(p[:min(len(p), f.n)], f.data)
	f.data, f.n = f.data[k:], f.n-k

	return k, nil
}

// twoMembers is an archive of "a", six bytes, and "b", three thousand: b's
// header is at byte 1024 and its content from 1536 to 4536.
func twoMembers(t *testing.T) []byte {
	t.Helper()

	var buf bytes.Buffer

	writer := tar.NewWriter(&buf)

	for _, member := range []struct{ name, content string }{
		{"a", "hello\n"}, {"b", strings.Repeat("0123456789", 300)},
	} {
		header := &tar.Header{Name: member.name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(member.content))}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}

		if _, err := writer.Write([]byte(member.content)); err != nil {
			t.Fatal(err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

// TestContractReaderWords: an archive that cannot be read is said to be
// what it is, in GNU tar's words where it has them, and ends the run with
// status 2. One that starts with no header "does not look like a tar
// archive"; one that ends early, plain or compressed, in a header or in a
// member's content, listed or extracted, is an "Unexpected EOF in archive",
// and no failure to write the member it ends in; a later header that is
// none is an invalid header; a stream its decoder refuses is named with
// the decoder's reason; and a read that fails is "Cannot read" with the
// reader's reason. The archive is named as it was given, standard input as
// "-".
func TestContractReaderWords(t *testing.T) {
	t.Parallel()

	const fatal = "tar: Error is not recoverable: exiting now\n"

	whole := twoMembers(t)
	notOne := []byte(strings.Repeat("this is not an archive\n", 100))

	later := bytes.Clone(whole)
	later[1024+150] ^= 0x55

	dir := t.TempDir()
	file := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}

		return path
	}

	// half is the first half of the tree's archive, compressed as flag says.
	half := func(flag string) io.Reader {
		out, _ := mustRun(t, nil, "-c", flag, "-C", tree(t), ".")

		return strings.NewReader(out[:len(out)/2])
	}

	errSource := errors.New("source failed")

	for _, tc := range []struct {
		name  string
		args  []string
		stdin io.Reader
		want  string
	}{
		{"not an archive, listed", []string{"-t"}, bytes.NewReader(notOne), "tar: This does not look like a tar archive\n"},
		{
			"not an archive, extracted",
			[]string{"-x", "-C", t.TempDir()},
			bytes.NewReader(notOne),
			"tar: This does not look like a tar archive\n",
		},
		{
			"not an archive, a file",
			[]string{"-tf", file("not.tar", notOne)},
			nil,
			"tar: This does not look like a tar archive\n",
		},
		{"cut in a header", []string{"-t"}, bytes.NewReader(whole[:1024+200]), "tar: Unexpected EOF in archive\n"},
		{"cut in a member, listed", []string{"-t"}, bytes.NewReader(whole[:2000]), "tar: Unexpected EOF in archive\n"},
		{
			"cut in a member, extracted",
			[]string{"-x", "-C", t.TempDir()},
			bytes.NewReader(whole[:2000]),
			"tar: Unexpected EOF in archive\n",
		},
		{
			"cut in a member, a file",
			[]string{"-xf", file("cut.tar", whole[:2000]), "-C", t.TempDir()},
			nil,
			"tar: Unexpected EOF in archive\n",
		},
		{"a later header that is none", []string{"-t"}, bytes.NewReader(later), "tar: Invalid header in archive\n"},
		{
			"a later header that is none, extracted",
			[]string{"-x", "-C", t.TempDir()},
			bytes.NewReader(later),
			"tar: Invalid header in archive\n",
		},
		{
			"gzip, cut",
			[]string{"-t"},
			half("-z"),
			"tar: Unexpected EOF in archive\n",
		},
		{
			"xz, cut",
			[]string{"-t"},
			half("-J"),
			"tar: Unexpected EOF in archive\n",
		},
		{
			"zstd, cut",
			[]string{"-t"},
			half("--zstd"),
			"tar: Unexpected EOF in archive\n",
		},
		{
			"lz4, cut",
			[]string{"-t"},
			half("--lz4"),
			"tar: Unexpected EOF in archive\n",
		},
		{
			"gzip, cut, extracted",
			[]string{"-x", "-C", t.TempDir()},
			half("-z"), "tar: Unexpected EOF in archive\n",
		},
		{"not gzip", []string{"-tz"}, bytes.NewReader(notOne), "tar: -: corrupt stream: "},
		{"not gzip, -f -", []string{"-tzf", "-"}, bytes.NewReader(notOne), "tar: -: corrupt stream: "},
		{
			"not gzip, a file",
			[]string{"-tzf", file("not.tar.gz", notOne)},
			nil,
			"tar: " + filepath.Join(dir, "not.tar.gz") + ": corrupt stream: ",
		},
		{"not zstd", []string{"-t", "--zstd"}, bytes.NewReader(whole), "tar: -: corrupt stream: "},
		{
			"not zstd, a file",
			[]string{"-t", "--zstd", "-f", file("plain.tar", whole)},
			nil,
			"tar: " + filepath.Join(dir, "plain.tar") + ": corrupt stream: ",
		},
		{
			"a read that fails at once",
			[]string{"-t"},
			&failingAfter{data: whole, n: 0, err: errSource},
			"tar: -: Cannot read: source failed\n",
		},
		{
			"a read that fails as a file's does",
			[]string{"-t"},
			&failingAfter{data: whole, n: 700, err: &os.PathError{Op: "read", Path: "/dev/stdin", Err: errSource}},
			"tar: -: Cannot read: source failed\n",
		},
		{
			"a read that fails in a header",
			[]string{"-t"},
			&failingAfter{data: whole, n: 1024 + 200, err: errSource},
			"tar: -: Cannot read: source failed\n",
		},
		{
			"a read that fails in a member, listed",
			[]string{"-t"},
			&failingAfter{data: whole, n: 2000, err: errSource},
			"tar: -: Cannot read: source failed\n",
		},
		{
			"a read that fails in a member, extracted",
			[]string{"-x", "-C", t.TempDir()},
			&failingAfter{data: whole, n: 2000, err: errSource}, "tar: -: Cannot read: source failed\n",
		},
		{
			"a read that fails in a member, -f -",
			[]string{"-xf", "-", "-C", t.TempDir()},
			&failingAfter{data: whole, n: 2000, err: errSource}, "tar: -: Cannot read: source failed\n",
		},
	} {
		var out, diag bytes.Buffer

		status := tarcmd.Run(tc.args, tc.stdin, &out, &diag, "test")

		stderr := diag.String()

		// A want that ends in ": " is followed by the decoder's own reason.
		if line, rest, _ := strings.Cut(
			stderr,
			"\n",
		); strings.HasSuffix(tc.want, ": ") &&
			strings.HasPrefix(line, tc.want) {
			stderr = tc.want + rest
		}

		if status != tarcmd.ExitError || stderr != tc.want+fatal {
			t.Errorf(
				"%s: tar %v: exit %d, stderr %q; want 2 and %q",
				tc.name,
				tc.args,
				status,
				diag.String(),
				tc.want+fatal,
			)
		}
	}
}

// TestContractReaderWordsOfAFilter: a decompression program that fails is
// reported against the archive as it was given, standard input as "-".
func TestContractReaderWordsOfAFilter(t *testing.T) {
	t.Parallel()

	filter, err := exec.LookPath("false")
	if err != nil {
		t.Skip("no false to run: ", err)
	}

	want := "tar: -: " + filter + ": Child returned status 1\ntar: Error is not recoverable: exiting now\n"

	for _, args := range [][]string{
		{"-t", "-I", "false"},
		{"-tf", "-", "-I", "false"},
		{"-x", "-I", "false", "-C", t.TempDir()},
	} {
		var out, diag bytes.Buffer

		status := tarcmd.Run(args, bytes.NewReader(twoMembers(t)), &out, &diag, "test")
		if status != tarcmd.ExitError || diag.String() != want {
			t.Errorf("tar %v: exit %d, stderr %q; want 2 and %q", args, status, diag.String(), want)
		}
	}
}
