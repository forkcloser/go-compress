package tarcmd_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// TestContractCompressionThatIsNotWritten: an archive asked for in a
// compression tar does not write is a usage error, by an option, by -I, or
// under -a by a suffix GNU tar gives to bzip2, compress, lzip, lzma or
// lzop. It is refused before the archive's file is touched: one that was
// there keeps its content, and none is made.
func TestContractCompressionThatIsNotWritten(t *testing.T) {
	t.Parallel()

	source := t.TempDir()
	writeFile(t, filepath.Join(source, "x"), "x", 0o644)

	for _, row := range []struct {
		flags []string
		name  string
		kind  string
	}{
		{[]string{"-cj"}, "a.tar", "bzip2"},
		{[]string{"-c", "--bzip2"}, "a.tar", "bzip2"},
		{[]string{"-c", "-I", "bzip2"}, "a.tar", "bzip2"},
		{[]string{"-ca"}, "a.tar.bz2", "bzip2"},
		{[]string{"-ca"}, "a.tbz2", "bzip2"},
		{[]string{"-ca"}, "a.tbz", "bzip2"},
		{[]string{"-ca"}, "a.tz2", "bzip2"},
		{[]string{"-ca"}, "a.TAR.BZ2", "bzip2"},
		{[]string{"-ca"}, "a.tar.Z", "compress"},
		{[]string{"-ca"}, "a.taZ", "compress"},
		{[]string{"-ca"}, "a.tar.lz", "lzip"},
		{[]string{"-ca"}, "a.tar.lzma", "lzma"},
		{[]string{"-ca"}, "a.TAR.LZMA", "lzma"},
		{[]string{"-ca"}, "a.tlz", "lzma"},
		{[]string{"-ca"}, "a.tar.lzo", "lzop"},
		{[]string{"-ca"}, "a.tzo", "lzop"},
	} {
		for _, there := range []bool{false, true} {
			archive := filepath.Join(t.TempDir(), row.name)
			if there {
				writeFile(t, archive, "kept", 0o644)
			}

			args := append(slices.Clone(row.flags), "-f", archive, "-C", source, "x")

			status, _, stderr := run(t, nil, args...)
			if status != tarcmd.ExitUsage || !strings.Contains(stderr, row.kind+" compression is not supported") {
				t.Errorf(
					"%v %s: exit %d, %q; want a usage error that names %s",
					row.flags,
					row.name,
					status,
					stderr,
					row.kind,
				)
			}

			got, err := os.ReadFile(archive)

			switch {
			case there && (err != nil || string(got) != "kept"):
				t.Errorf(
					"%v %s: the archive that was there holds %q, %v; want it as it was",
					row.flags,
					row.name,
					got,
					err,
				)
			case !there && err == nil:
				t.Errorf("%v %s: an archive was made", row.flags, row.name)
			}
		}
	}
}

// TestContractCompressionThatIsOnlyRead: -j is refused on --create alone:
// a listing and an extraction read bzip2.
func TestContractCompressionThatIsOnlyRead(t *testing.T) {
	t.Parallel()

	// A bzip2 stream of a plain text, not of an archive: what matters is
	// that the decompressor is reached and what it gives is read as one.
	fixture, err := os.ReadFile(filepath.Join("..", "..", "testdata", "payload.bz2"))
	if err != nil {
		t.Fatal(err)
	}

	for _, flags := range []string{"-tjf", "-xjf"} {
		status, _, stderr := run(t, fixture, flags, "-", "-C", t.TempDir())
		if status != tarcmd.ExitError || strings.Contains(stderr, "not supported") {
			t.Errorf("%s: exit %d, %q; want the stream read, and refused as no archive", flags, status, stderr)
		}
	}
}

// TestContractAutoCompressSuffixes: under -a the archive's name decides:
// the suffixes GNU tar gives to gzip, xz and zstd, and lz4's, are written
// in that compression, and a name with none of them is written plain. An
// option that names a compression is not overruled by the name.
func TestContractAutoCompressSuffixes(t *testing.T) {
	t.Parallel()

	source := t.TempDir()
	writeFile(t, filepath.Join(source, "x"), "x", 0o644)

	magics := map[string]string{
		"gzip":  "\x1f\x8b",
		"xz":    "\xfd7zXZ\x00",
		"zstd":  "\x28\xb5\x2f\xfd",
		"lz4":   "\x04\x22\x4d\x18",
		"plain": "x\x00",
	}

	for name, want := range map[string]string{
		"a.tar.gz": "gzip", "a.tgz": "gzip", "a.taz": "gzip", "a.tar.z": "gzip", "a.gz": "gzip",
		"a.tar.xz": "xz", "a.txz": "xz",
		"a.tar.zst": "zstd", "a.tzst": "zstd",
		"a.tar.lz4": "lz4",
		"a.tar":     "plain", "a.tar.unknown": "plain", "a": "plain",
	} {
		archive := filepath.Join(t.TempDir(), name)

		mustRun(t, nil, "-caf", archive, "-C", source, "x")

		if got := readFile(t, archive); !strings.HasPrefix(got, magics[want]) {
			t.Errorf("%s: begins %q; want %s", name, got[:min(len(got), 8)], want)
		}
	}

	// The option decides, whatever the name says, and without -a the name
	// says nothing.
	for flags, want := range map[string]string{"-czaf": "gzip", "-cf": "plain"} {
		for _, name := range []string{"a.tar.bz2", "a.tar.lzma", "a.tar.Z"} {
			archive := filepath.Join(t.TempDir(), name)

			mustRun(t, nil, flags, archive, "-C", source, "x")

			if got := readFile(t, archive); !strings.HasPrefix(got, magics[want]) {
				t.Errorf("%s %s: begins %q; want %s", flags, name, got[:min(len(got), 8)], want)
			}
		}
	}
}
