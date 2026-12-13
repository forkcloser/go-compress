package compress_test

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/forkcloser/go-compress"
)

// TestContractUntarExtractsAContiguousFile: "a file the archive types as
// contiguous is a regular file": type '7', which POSIX has a reader without
// such files treat as type '0'. It is extracted with its content, under a
// directory no entry made, and so are the entries around it.
func TestContractUntarExtractsAContiguousFile(t *testing.T) {
	t.Parallel()

	members := []struct {
		name string
		kind byte
	}{
		{"before", tar.TypeReg},
		{"d/contiguous", tar.TypeCont},
		{"after", tar.TypeReg},
	}

	var archive bytes.Buffer

	writer := tar.NewWriter(&archive)

	for _, member := range members {
		header := &tar.Header{Name: member.name, Typeflag: member.kind, Mode: 0o644, Size: int64(len(member.name))}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}

		if _, err := writer.Write([]byte(member.name)); err != nil {
			t.Fatal(err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	root, dir := openRoot(t)

	if err := compress.Untar(bytes.NewReader(archive.Bytes()), root); err != nil {
		t.Fatal(err)
	}

	for _, member := range members {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(member.name)))
		if err != nil || string(got) != member.name {
			t.Errorf("%s: %q, %v", member.name, got, err)
		}
	}
}
