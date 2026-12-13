//go:build unix

package tarcmd_test

import (
	"archive/tar"
	"path/filepath"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// TestContractReasonIsTheSystemsWords: what the system refuses is said in
// the C library's words for it, as GNU tar says it: of a file that is not
// there, and of a link to one.
func TestContractReasonIsTheSystemsWords(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "missing.tar")

	status, _, stderr := run(t, nil, "-tf", missing)
	if want := "tar: " + missing + ": Cannot open: No such file or directory\n" +
		"tar: Error is not recoverable: exiting now\n"; status != tarcmd.ExitError || stderr != want {
		t.Errorf("tar -tf of no file: exit %d, stderr %q; want 2 and %q", status, stderr, want)
	}

	linked := crafted(t, &tar.Header{Name: "l", Typeflag: tar.TypeLink, Linkname: "nowhere", Mode: 0o644})

	status, _, stderr = run(t, linked, "-x", "-C", t.TempDir())
	if want := "tar: l: Cannot hard link to \"nowhere\": No such file or directory\n" +
		"tar: Exiting with failure status due to previous errors\n"; status != tarcmd.ExitError || stderr != want {
		t.Errorf("tar -x of a link to no file: exit %d, stderr %q; want 2 and %q", status, stderr, want)
	}
}
