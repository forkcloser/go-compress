package compress_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/forkcloser/go-compress"
)

// TestContractUntarANameTheProcessHasReported: with the process set to have
// archive/tar report the names it calls insecure, Untar ends as it does
// without. A name that would land outside is root's refusal,
// ErrDestination, and not an archive that does not parse; what came before
// it is extracted.
//
//nolint:paralleltest // the setting is the whole process's
func TestContractUntarANameTheProcessHasReported(t *testing.T) {
	archive := archiveOf(t, func(w *tar.Writer) {
		writeEntry(t, w, &tar.Header{Name: "fine.txt", Typeflag: tar.TypeReg, Mode: 0o644}, "fine")
		writeEntry(t, w, &tar.Header{Name: "../up.txt", Typeflag: tar.TypeReg, Mode: 0o644}, "up")
	})

	for _, setting := range []string{"", "tarinsecurepath=0"} {
		t.Setenv("GODEBUG", setting)

		root, dir := openRoot(t)

		err := compress.Untar(bytes.NewReader(archive), root)
		if !errors.Is(err, compress.ErrDestination) || errors.Is(err, compress.ErrCorrupt) {
			t.Errorf("GODEBUG=%q: %v; want ErrDestination", setting, err)
		}

		if content, err := os.ReadFile(filepath.Join(dir, "fine.txt")); err != nil || string(content) != "fine" {
			t.Errorf("GODEBUG=%q: fine.txt holds %q: %v", setting, content, err)
		}
	}
}
