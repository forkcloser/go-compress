package zipcmd_test

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/forkcloser/go-compress/internal/zipcmd"
)

// TestContractANameTheProcessHasReported: with the process set to have
// archive/zip report the names it calls insecure, an archive that holds one
// is updated as it is without: the entry is kept under its name and the
// new one added.
func TestContractANameTheProcessHasReported(t *testing.T) {
	var held bytes.Buffer

	writer := zip.NewWriter(&held)

	entry, err := writer.Create("../up.txt")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := entry.Write([]byte("up")); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	for _, setting := range []string{"", "zipinsecurepath=0"} {
		dir := t.TempDir()
		archive := filepath.Join(dir, "names.zip")

		if err := os.WriteFile(archive, held.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}

		writeFile(t, filepath.Join(dir, "new.txt"), "new")

		t.Setenv("GODEBUG", setting)

		status, stdout, stderr := run(t, "", "-j", archive, filepath.Join(dir, "new.txt"))

		t.Setenv("GODEBUG", "")

		if status != zipcmd.ExitOK || stderr != "" {
			t.Errorf("GODEBUG=%q: exit %d\nstdout %q\nstderr %q", setting, status, stdout, stderr)
		}

		if got := names(readArchiveFile(t, archive)); !slices.Equal(got, []string{"../up.txt", "new.txt"}) {
			t.Errorf("GODEBUG=%q: the archive holds %q", setting, got)
		}
	}
}
