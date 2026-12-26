package unzipcmd_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// TestContractANameTheProcessHasReported: with the process set to have
// archive/zip report the names it calls insecure, an archive that holds one
// lists and extracts as it does without: the name listed as it is, and
// extracted under the directory with a warning, status 1.
//
//nolint:paralleltest // the setting is the whole process's
func TestContractANameTheProcessHasReported(t *testing.T) {
	archive := build(t, filepath.Join(t.TempDir(), "names.zip"),
		member{name: "../up.txt", data: "up"}, member{name: "fine.txt", data: "fine"})

	const skipped = "warning:  skipped \"../\" path component(s) in ../up.txt\n"

	for _, setting := range []string{"", "zipinsecurepath=0"} {
		t.Setenv("GODEBUG", setting)

		// Under its name, and under its name less the ".zip".
		for _, name := range []string{archive, strings.TrimSuffix(archive, ".zip")} {
			status, stdout, stderr := run(t, "-l", name)
			if status != unzipcmd.ExitOK || stderr != "" || !strings.Contains(stdout, "   ../up.txt\n") ||
				!strings.Contains(stdout, "2 files\n") {
				t.Errorf("GODEBUG=%q: unzip -l %s: exit %d\nstdout %q\nstderr %q",
					setting, filepath.Base(name), status, stdout, stderr)
			}
		}

		into := filepath.Join(t.TempDir(), "into")

		status, stdout, stderr := run(t, archive, "-d", into)
		if status != unzipcmd.ExitWarning || !strings.Contains(stdout, skipped) || stderr != "" {
			t.Errorf("GODEBUG=%q: unzip: exit %d\nstdout %q\nstderr %q", setting, status, stdout, stderr)
		}

		if up, fine := readFile(
			t,
			filepath.Join(into, "up.txt"),
		), readFile(
			t,
			filepath.Join(into, "fine.txt"),
		); up != "up" ||
			fine != "fine" {
			t.Errorf("GODEBUG=%q: up.txt holds %q, fine.txt %q", setting, up, fine)
		}
	}
}
