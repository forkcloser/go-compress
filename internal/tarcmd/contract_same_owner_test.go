package tarcmd_test

import (
	"archive/tar"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// TestContractSameOwnerIsRefused: "--same-owner ... is a usage error". It
// asks for the owners the archive records, which extraction never
// restores: taking the option and leaving every entry the user's own would
// be a run that says it did what it did not. --no-same-owner, "accepted as
// what is done", extracts.
func TestContractSameOwnerIsRefused(t *testing.T) {
	t.Parallel()

	archive := crafted(t, &tar.Header{
		Name: "theirs.txt", Typeflag: tar.TypeReg, Mode: 0o644, Uid: 0, Gid: 0, Uname: "root", Gname: "wheel",
	})

	for _, option := range []string{"--same-owner", "--same-ow"} {
		dir := t.TempDir()

		status, _, stderr := run(t, archive, "-xf", "-", "-C", dir, option)
		if status != tarcmd.ExitUsage || !strings.Contains(stderr, "--same-owner is not supported") {
			t.Errorf("tar -x %s: exit %d, stderr %q; want a usage error naming the option", option, status, stderr)
		}

		if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
			t.Errorf("tar -x %s: %d entries extracted, %v; want none", option, len(left), err)
		}
	}

	dir := t.TempDir()

	mustRun(t, archive, "-xf", "-", "-C", dir, "--no-same-owner")

	if _, err := os.Stat(filepath.Join(dir, "theirs.txt")); err != nil {
		t.Errorf("tar -x --no-same-owner: %v", err)
	}
}
