//go:build unix

package unzipcmd_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// TestContractReasonIsTheSystemsWords: what the system refuses is said in
// the C library's words for it, as Info-ZIP says it.
func TestContractReasonIsTheSystemsWords(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	out := filepath.Join(base, "out")
	archive := build(t, filepath.Join(base, "a.zip"), member{name: "d/f", data: "x"})

	// A file where the member's directory goes.
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(out, "d"), []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}

	status, _, stderr := run(t, "-o", archive, "-d", out)
	if want := "checkdir error:  cannot create " + filepath.Join(
		out,
		"d",
	) + ": File exists\n"; status != unzipcmd.ExitError ||
		!strings.Contains(stderr, want) {
		t.Errorf("exit %d, stderr %q; want %d and %q", status, stderr, unzipcmd.ExitError, want)
	}

	if os.Getuid() == 0 {
		return // the superuser is refused nothing
	}

	// A link where nothing may be made.
	closed := filepath.Join(base, "closed")
	linked := build(t, filepath.Join(base, "l.zip"), member{name: "l", link: "anywhere"})

	if err := os.Mkdir(closed, 0o555); err != nil {
		t.Fatal(err)
	}

	status, _, stderr = run(t, "-o", linked, "-d", closed)
	if want := filepath.Join(
		closed,
		"l",
	) + ":  cannot create symbolic link: Permission denied\n"; status != unzipcmd.ExitError ||
		!strings.Contains(stderr, want) {
		t.Errorf("exit %d, stderr %q; want %d and %q", status, stderr, unzipcmd.ExitError, want)
	}
}
