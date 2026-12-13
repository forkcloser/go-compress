package compress_test

import (
	"archive/tar"
	"bytes"
	"io"
	"io/fs"
	"testing"
	"testing/fstest"
	"time"

	"github.com/forkcloser/go-compress"
)

// TestContractTarTimeIsTheSecondItIsIn: "A time is carried as the second it
// is in": a file, a directory and a symlink dated anywhere in a second are
// dated that second in the archive, never the next one, so that nothing
// extracted from it is newer than what was archived.
func TestContractTarTimeIsTheSecondItIsIn(t *testing.T) {
	t.Parallel()

	second := time.Unix(1700000000, 0)
	at := func(thousandths int) time.Time { return second.Add(time.Duration(thousandths) * time.Millisecond) }

	archive := compress.Tar(fstest.MapFS{
		"whole": {Data: []byte("whole"), ModTime: at(0)},
		"early": {Data: []byte("early"), ModTime: at(300)},
		"half":  {Data: []byte("half"), ModTime: at(500)},
		"late":  {Data: []byte("late"), ModTime: at(700)},
		"last":  {Data: []byte("last"), ModTime: at(999)},
		"dir":   {Mode: fs.ModeDir | 0o755, ModTime: at(700)},
		"link":  {Data: []byte("late"), Mode: fs.ModeSymlink | 0o777, ModTime: at(700)},
	})

	headers := entries(t, archive)
	if len(headers) != 7 {
		t.Fatalf("%d entries, want 7", len(headers))
	}

	for _, header := range headers {
		if !header.ModTime.Equal(second) {
			t.Errorf("%s is dated %v, want %v", header.Name, header.ModTime.UTC(), second.UTC())
		}
	}

	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestContractTarIsWhatAddFSWrites: "as archive/tar's Writer.AddFS writes
// the tree": of a tree dated in whole seconds, the archive is the one AddFS
// writes, byte for byte.
func TestContractTarIsWhatAddFSWrites(t *testing.T) {
	t.Parallel()

	fsys := tree()
	for _, file := range fsys {
		file.ModTime = time.Unix(1700000000, 0)
	}

	var want bytes.Buffer

	writer := tar.NewWriter(&want)
	if err := writer.AddFS(fsys); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	archive := compress.Tar(fsys)

	got, err := io.ReadAll(archive)
	if err != nil {
		t.Fatal(err)
	}

	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, want.Bytes()) {
		t.Errorf("Tar wrote %d bytes that are not the %d AddFS writes", len(got), want.Len())
	}
}
