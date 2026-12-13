package compress_test

import (
	"archive/tar"
	"errors"
	"io"
	"io/fs"
	"testing"

	"github.com/forkcloser/go-compress"
)

// unlinked is a tree without fs.ReadLinkFS, whatever the tree under it is.
type unlinked struct {
	fsys fs.FS
}

func (u unlinked) Open(name string) (fs.File, error) {
	return u.fsys.Open(name)
}

// TestContractTarSymlinkWithoutReadLinkFS: "A symlink is read through
// fs.ReadLinkFS ...: in a tree that is not one, it fails the archive", as
// the tree's failure, after the entries the walk reached before it.
func TestContractTarSymlinkWithoutReadLinkFS(t *testing.T) {
	t.Parallel()

	archive := compress.Tar(unlinked{fsys: tree()})

	var (
		names []string
		err   error
	)

	for reader := tar.NewReader(archive); err == nil; {
		var header *tar.Header

		if header, err = reader.Next(); err == nil {
			names = append(names, header.Name)
		}
	}

	if !errors.Is(err, compress.ErrSource) || errors.Is(err, io.EOF) {
		t.Fatalf("%v after %q; want ErrSource at the symlink", err, names)
	}

	for _, name := range names {
		if name == "link" {
			t.Fatalf("entries %q: the symlink was archived from a tree that cannot read it", names)
		}
	}

	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
}
