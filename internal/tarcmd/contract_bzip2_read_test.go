package tarcmd_test

import (
	"os"
	"path/filepath"
	"testing"
)

// TestContractBzip2ArchiveIsRead: "bzip2 is read and not written". An
// archive bzip2 compressed is listed and extracted, named or on standard
// input, with -j and by its first bytes alone.
func TestContractBzip2ArchiveIsRead(t *testing.T) {
	t.Parallel()

	file := filepath.Join("testdata", "tree.tar.bz2")

	archive, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	const names = "tree/\ntree/a.txt\ntree/sub/\ntree/sub/b.txt\n"

	for _, row := range []struct {
		stdin []byte
		flags string
		from  string
	}{
		{nil, "f", file},
		{nil, "jf", file},
		{archive, "f", "-"},
		{archive, "jf", "-"},
	} {
		if stdout, stderr := mustRun(t, row.stdin, "-t"+row.flags, row.from); stdout != names || stderr != "" {
			t.Errorf("-t%s %s: %q, %q", row.flags, row.from, stdout, stderr)
		}

		dir := t.TempDir()
		mustRun(t, row.stdin, "-x"+row.flags, row.from, "-C", dir)

		if got := readFile(t, filepath.Join(dir, "tree", "sub", "b.txt")); got != "beta\n" {
			t.Errorf("-x%s %s: tree/sub/b.txt holds %q", row.flags, row.from, got)
		}
	}
}
