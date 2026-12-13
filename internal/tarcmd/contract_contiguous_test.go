package tarcmd_test

import (
	"archive/tar"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// contiguousNames is the members of the archive contiguous builds: one
// typed '7' between two regular ones.
func contiguousNames() []string {
	return []string{"before", "d/contiguous", "after"}
}

// contiguous is an archive of those members, each holding its name.
func contiguous(t *testing.T) []byte {
	t.Helper()

	var buf bytes.Buffer

	writer := tar.NewWriter(&buf)

	for _, name := range contiguousNames() {
		header := &tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o640, Size: int64(len(name))}
		if name == "d/contiguous" {
			header.Typeflag = tar.TypeCont
		}

		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}

		if _, err := writer.Write([]byte(name)); err != nil {
			t.Fatal(err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

// landed is what a member is under a directory it was extracted to.
type landed struct {
	content string
	perm    fs.FileMode
}

// extracted is what each of the archive's members is under dir; one that is
// not there is not in it.
func extracted(t *testing.T, dir string) map[string]landed {
	t.Helper()

	found := map[string]landed{}

	for _, name := range contiguousNames() {
		path := filepath.Join(dir, filepath.FromSlash(name))

		content, err := os.ReadFile(path)
		if err != nil {
			continue
		}

		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}

		found[name] = landed{string(content), info.Mode().Perm()}
	}

	return found
}

// TestContractContiguousMember: a member typed '7', a contiguous file, is
// the regular file POSIX has a reader without such files treat it as: it is
// extracted with its content, the run ends 0 and says nothing, and the
// members around it are extracted too.
func TestContractContiguousMember(t *testing.T) {
	t.Parallel()

	dst := t.TempDir()

	if _, stderr := mustRun(t, contiguous(t), "-xf", "-", "-C", dst); stderr != "" {
		t.Errorf("stderr %q", stderr)
	}

	found := extracted(t, dst)

	for _, name := range contiguousNames() {
		if member, ok := found[name]; !ok || member.content != name {
			t.Errorf("%s: there %v, holding %q", name, ok, member.content)
		}
	}
}

// TestContractInteropContiguousMember: GNU tar extracts the same archive to
// the same files, content and permission bits.
func TestContractInteropContiguousMember(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	archive := contiguous(t)

	file := filepath.Join(t.TempDir(), "contiguous.tar")
	if err := os.WriteFile(file, archive, 0o644); err != nil {
		t.Fatal(err)
	}

	ours, theirs := t.TempDir(), t.TempDir()

	mustRun(t, archive, "-xf", "-", "-C", ours)
	gnu(t, system, "-xf", file, "-C", theirs)

	got, want := extracted(t, ours), extracted(t, theirs)
	for _, name := range contiguousNames() {
		if got[name] != want[name] {
			t.Errorf("%s: %+v; GNU tar: %+v", name, got[name], want[name])
		}
	}
}
