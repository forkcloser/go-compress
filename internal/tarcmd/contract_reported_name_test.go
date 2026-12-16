package tarcmd_test

import (
	"archive/tar"
	"os"
	"path/filepath"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// TestContractANameTheProcessHasReported: with the process set to have
// archive/tar report the names it calls insecure, an archive that holds
// some lists and extracts as it does without: every name listed, the
// leading "/" taken off, the name with ".." refused alone, status 2.
//
//nolint:paralleltest // the setting is the whole process's
func TestContractANameTheProcessHasReported(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "names.tar")

	data := crafted(t,
		&tar.Header{Name: "fine.txt", Typeflag: tar.TypeReg, Mode: 0o644},
		&tar.Header{Name: "/abs.txt", Typeflag: tar.TypeReg, Mode: 0o644},
		&tar.Header{Name: "../up.txt", Typeflag: tar.TypeReg, Mode: 0o644},
	)
	if err := os.WriteFile(archive, data, 0o600); err != nil {
		t.Fatal(err)
	}

	const (
		listing = "fine.txt\n/abs.txt\n../up.txt\n"
		refused = "tar: Removing leading `/' from member names\n" +
			"tar: ../up.txt: Member name contains '..'\n" +
			"tar: Exiting with failure status due to previous errors\n"
	)

	for _, setting := range []string{"", "tarinsecurepath=0"} {
		t.Setenv("GODEBUG", setting)

		if status, stdout, stderr := run(t, nil, "-tf", archive); status != tarcmd.ExitOK || stdout != listing ||
			stderr != "" {
			t.Errorf("GODEBUG=%q: tar -t: exit %d\nstdout %q\nstderr %q", setting, status, stdout, stderr)
		}

		into := t.TempDir()

		if status, stdout, stderr := run(t, nil, "-xf", archive, "-C", into); status != tarcmd.ExitError ||
			stdout != "" || stderr != refused {
			t.Errorf("GODEBUG=%q: tar -x: exit %d\nstdout %q\nstderr %q", setting, status, stdout, stderr)
		}

		// A crafted file holds its name as the archive has it.
		for name, held := range map[string]string{"fine.txt": "fine.txt", "abs.txt": "/abs.txt"} {
			if content := readFile(t, filepath.Join(into, name)); content != held {
				t.Errorf("GODEBUG=%q: %s holds %q", setting, name, content)
			}
		}
	}
}
