package tarcmd_test

import (
	"archive/tar"
	"os"
	"path/filepath"
	"testing"
)

// selfLinked is archives whose hard link entry is a name of a file that is
// there when the entry comes, by what they are.
func selfLinked(t *testing.T) map[string][]byte {
	t.Helper()

	file := &tar.Header{Typeflag: tar.TypeReg, Name: "f", Mode: 0o644}
	link := func(name, target string) *tar.Header {
		return &tar.Header{Typeflag: tar.TypeLink, Name: name, Linkname: target, Mode: 0o644}
	}

	return map[string][]byte{
		"a link to its own name":       crafted(t, file, link("f", "f")),
		"its own name, spelled longer": crafted(t, file, link("./f", ".//f")),
		"the same link twice":          crafted(t, file, link("g", "f"), link("g", "f")),
		"a link back to the link":      crafted(t, file, link("g", "f"), link("f", "g")),
		"the name in another case":     crafted(t, file, link("F", "f")),
	}
}

// TestContractHardLinkToAFileThatIsThere: a hard link entry whose name is
// the target's own, or another name the target has, leaves the file as it
// is. GNU tar writes such an entry for a file named twice on the command
// line.
func TestContractHardLinkToAFileThatIsThere(t *testing.T) {
	t.Parallel()

	for what, archive := range selfLinked(t) {
		dir := t.TempDir()

		if _, stderr := mustRun(t, archive, "-xf", "-", "-C", dir); stderr != "" {
			t.Errorf("%s: %q", what, stderr)
		}

		if content, err := os.ReadFile(filepath.Join(dir, "f")); err != nil || string(content) != "f" {
			t.Errorf("%s: the file is left %q, %v", what, content, err)
		}
	}
}

// TestContractInteropHardLinkToAFileThatIsThere: GNU tar extracts the same
// archives without a word and leaves the file.
func TestContractInteropHardLinkToAFileThatIsThere(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)

	for what, archive := range selfLinked(t) {
		dir := t.TempDir()

		status, _, stderr := gnuWith(t, system, string(archive), "-xf", "-", "-C", dir)
		if status != 0 || stderr != "" {
			t.Errorf("GNU tar, %s: exit %d, %q", what, status, stderr)
		}

		if content, err := os.ReadFile(filepath.Join(dir, "f")); err != nil || string(content) != "f" {
			t.Errorf("GNU tar, %s: the file is left %q, %v", what, content, err)
		}
	}
}
