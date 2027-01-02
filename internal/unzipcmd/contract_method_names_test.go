package unzipcmd_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// TestContractAMethodIsSkippedByItsName: a member skipped for a method
// Info-ZIP has a name for is skipped by that name, and any other by its
// number, as Info-ZIP skips every method it has no decompressor for itself.
func TestContractAMethodIsSkippedByItsName(t *testing.T) {
	t.Parallel()

	named := map[uint16]string{
		2: "reduce", 3: "reduce", 4: "reduce", 5: "reduce", 7: "tokenize", 10: "DCL implode", 12: "bzip2",
		14: "LZMA", 18: "IBM/Terse", 19: "IBM LZ77", 97: "WavPack", 98: "PPMd",
	}

	for _, method := range []uint16{
		2, 3, 4, 5, 7, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 93, 94, 95, 96, 97, 98, 99, 100,
	} {
		said := fmt.Sprintf("unsupported compression method %d", method)
		if name, known := named[method]; known {
			said = "`" + name + "' method not supported"
		}

		line := "   skipping: m                       " + said + "\n"
		archive, dir := misplaced(t, "", placed{name: "m", data: "mmmm\n", method: method})
		out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

		wantStatus, wantStdout, _ := theirs(t, "-t", archive)

		status, stdout, _ := run(t, "-t", archive)
		if want := "Archive:  " + archive + "\n" + line + "Caution:  zero files tested in " + archive + ".\n" +
			"1 file skipped because of unsupported compression or encoding.\n"; status != unzipcmd.ExitUnsupported ||
			stdout != want || status != wantStatus || stdout != wantStdout {
			t.Errorf("method %d, -t: exit %d\nstdout %q\nInfo-ZIP: exit %d\nstdout %q",
				method, status, stdout, wantStatus, wantStdout)
		}

		wantStatus, _, wantStderr := theirs(t, "-o", archive, "-d", theirOut)

		status, _, stderr := run(t, "-o", archive, "-d", out)
		if status != unzipcmd.ExitUnsupported || stderr != line || status != wantStatus || stderr != wantStderr {
			t.Errorf("method %d, -o: exit %d\nstderr %q\nInfo-ZIP: exit %d\nstderr %q",
				method, status, stderr, wantStatus, wantStderr)
		}
	}
}

// TestContractAMethodInfoZIPReadsIsSkippedByItsName: the methods Info-ZIP
// has a decompressor for, and this command none, are skipped by the names
// Info-ZIP has for them.
func TestContractAMethodInfoZIPReadsIsSkippedByItsName(t *testing.T) {
	t.Parallel()

	for method, name := range map[uint16]string{1: "shrink", 6: "implode", 9: "deflate64"} {
		archive, dir := misplaced(t, "", placed{name: "m", data: "mmmm\n", method: method})
		line := "   skipping: m                       `" + name + "' method not supported\n"

		status, stdout, _ := run(t, "-t", archive)
		if want := "Archive:  " + archive + "\n" + line + "Caution:  zero files tested in " + archive + ".\n" +
			"1 file skipped because of unsupported compression or encoding.\n"; status != unzipcmd.ExitUnsupported ||
			stdout != want {
			t.Errorf("method %d, -t: exit %d\nstdout %q", method, status, stdout)
		}

		status, _, stderr := run(t, "-o", archive, "-d", filepath.Join(dir, "out"))
		if status != unzipcmd.ExitUnsupported || stderr != line {
			t.Errorf("method %d, -o: exit %d\nstderr %q", method, status, stderr)
		}
	}
}
