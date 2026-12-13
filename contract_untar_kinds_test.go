package compress_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/forkcloser/go-compress"
)

// TestContractUntarSkipsEveryOtherKind: "every other kind of entry,
// symlinks included, is skipped": a hard link, a device of either kind, a
// fifo and a PAX global header leave nothing in the root and fail nothing,
// and the regular file after them is extracted.
func TestContractUntarSkipsEveryOtherKind(t *testing.T) {
	t.Parallel()

	root, dir := openRoot(t)

	archive := archiveOf(t, func(w *tar.Writer) {
		writeEntry(
			t,
			w,
			&tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "x"}},
			"",
		)
		writeEntry(t, w, &tar.Header{Name: "first.txt", Typeflag: tar.TypeReg, Mode: 0o644}, "first")
		writeEntry(t, w, &tar.Header{Name: "symlink", Typeflag: tar.TypeSymlink, Linkname: "first.txt"}, "")
		writeEntry(t, w, &tar.Header{Name: "hardlink", Typeflag: tar.TypeLink, Linkname: "first.txt"}, "")
		writeEntry(t, w, &tar.Header{Name: "char", Typeflag: tar.TypeChar, Devmajor: 1, Devminor: 3}, "")
		writeEntry(t, w, &tar.Header{Name: "block", Typeflag: tar.TypeBlock, Devmajor: 8}, "")
		writeEntry(t, w, &tar.Header{Name: "fifo", Typeflag: tar.TypeFifo}, "")
		writeEntry(t, w, &tar.Header{Name: "last.txt", Typeflag: tar.TypeReg, Mode: 0o644}, "last")
	})

	if err := compress.Untar(bytes.NewReader(archive), root); err != nil {
		t.Fatal(err)
	}

	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, entry := range left {
		names = append(names, entry.Name())
	}

	if len(names) != 2 || names[0] != "first.txt" || names[1] != "last.txt" {
		t.Fatalf("in the root: %q; want the two regular files and nothing else", names)
	}
}

// TestContractUntarRefusesADirectoryOutside: "an entry named to land
// outside ... is refused by root", a directory as a file is: ErrDestination,
// and nothing made beside the root.
func TestContractUntarRefusesADirectoryOutside(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	dir := filepath.Join(parent, "dest")

	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	names := []string{"../escape/", "a/../../escape/", "/escape/", ".."}

	if runtime.GOOS != "windows" {
		if err = os.Symlink(parent, filepath.Join(dir, "out")); err != nil {
			t.Fatal(err)
		}

		names = append(names, "out/escape/")
	}

	for _, name := range names {
		archive := archiveOf(t, func(w *tar.Writer) {
			writeEntry(t, w, &tar.Header{Name: name, Typeflag: tar.TypeDir, Mode: 0o755}, "")
		})

		if err = compress.Untar(bytes.NewReader(archive), root); !errors.Is(err, compress.ErrDestination) {
			t.Errorf("%q: %v; want ErrDestination", name, err)
		}
	}

	beside, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}

	for _, entry := range beside {
		if entry.Name() != "dest" {
			t.Errorf("%q was made beside the root", entry.Name())
		}
	}
}
