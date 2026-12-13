package tarcmd_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// TestContractMemberTheFormatCannotCarry: "a member that cannot be archived
// is reported and the run goes on; the archive stays well-formed either
// way". Under --format=ustar that is a name that is not ASCII, a name too
// long to split, and an owner too large for the field: each is reported as
// not dumped and is not listed by -v, the members after it are archived,
// the archive ends with its trailer, and the run exits with failure.
func TestContractMemberTheFormatCannotCarry(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("n", 150)

	src := t.TempDir()
	for _, name := range []string{"a", "b-é", long, "dé/inner", "z"} {
		path := filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		writeFile(t, path, name, 0o644)
	}

	status, archive, stderr := run(t, nil, "-cvf", "-", "--format=ustar", "--sort=name", "-C", src,
		"a", "b-é", long, "dé", "z")
	if status != tarcmd.ExitError || strings.Contains(stderr, "not recoverable") {
		t.Errorf("exit %d, stderr %q", status, stderr)
	}

	// The reason is tar's to give, not a package's.
	if strings.Contains(stderr, "archive/tar") {
		t.Errorf("stderr names a package: %q", stderr)
	}

	// Under -v with the archive on standard output, the names are on
	// standard error with the reports.
	said := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
	for _, name := range []string{"b-é", long, "dé", "dé/inner"} {
		if !slices.ContainsFunc(said, func(line string) bool {
			return strings.HasPrefix(line, "tar: "+name+": ") && strings.HasSuffix(line, "; not dumped")
		}) {
			t.Errorf("%s is not reported as not dumped: %q", name, stderr)
		}

		if slices.Contains(said, name) {
			t.Errorf("-v lists %s, which is not in the archive", name)
		}
	}

	if got := names(t, []byte(archive)); !slices.Equal(got, []string{"a", "z"}) {
		t.Errorf("entries %q", got)
	}

	if len(archive)%512 != 0 || !strings.HasSuffix(archive, strings.Repeat("\x00", 1024)) {
		t.Errorf("no end-of-archive trailer: %d bytes", len(archive))
	}

	// An owner the field cannot hold: every member is refused, and the
	// archive is still one.
	for _, owner := range []string{"--owner=99999999999", "--group=99999999999"} {
		status, archive, stderr = run(t, nil, "-cf", "-", "--format=ustar", owner, "-C", src, "a", "z")
		if status != tarcmd.ExitError || strings.Count(stderr, "; not dumped") != 2 {
			t.Errorf("%s: exit %d, stderr %q", owner, status, stderr)
		}

		if got := names(t, []byte(archive)); len(got) != 0 ||
			!strings.HasSuffix(archive, strings.Repeat("\x00", 1024)) {
			t.Errorf("%s: entries %q in %d bytes", owner, got, len(archive))
		}
	}
}

// fullAfter takes room bytes and then fails every write, as a disk that
// filled does.
type fullAfter struct {
	room int
}

var errFull = errors.New("no space left on device")

func (f *fullAfter) Write(data []byte) (int, error) {
	if len(data) > f.room {
		taken := f.room
		f.room = 0

		return taken, errFull
	}

	f.room -= len(data)

	return len(data), nil
}

// TestContractArchiveErrorAtAHeaderEndsTheRun: an archive that cannot be
// written is not a member's error. Where the write of a header fails, at
// the first member and at a later one, the run stops there, "not
// recoverable", and no member is said to be not dumped.
func TestContractArchiveErrorAtAHeaderEndsTheRun(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	for _, name := range []string{"a", "b", "c"} {
		writeFile(t, filepath.Join(src, name), name, 0o644)
	}

	// Each member is a header block and a block of content: 1024 bytes of
	// room end at the second member's header.
	for _, room := range []int{0, 1024} {
		var stderr bytes.Buffer

		status := tarcmd.Run([]string{"-cf", "-", "--format=ustar", "-C", src, "a", "b", "c"}, nil,
			&fullAfter{room: room}, &stderr, "test")
		if status != tarcmd.ExitError || !strings.Contains(stderr.String(), "not recoverable") ||
			strings.Contains(stderr.String(), "not dumped") {
			t.Errorf("room for %d bytes: exit %d, stderr %q", room, status, stderr.String())
		}
	}
}
