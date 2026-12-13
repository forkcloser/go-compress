package tarcmd_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// headerBlocks is every header block of an archive, each as its magic with
// its version and its type flag.
func headerBlocks(t *testing.T, archive string) []string {
	t.Helper()

	const block = 512

	var out []string

	for at := 0; at+block <= len(archive) && archive[at] != 0; {
		header := archive[at : at+block]

		size, err := strconv.ParseInt(strings.TrimRight(header[124:136], " \x00"), 8, 64)
		if err != nil {
			t.Fatal(err)
		}

		out = append(out, fmt.Sprintf("%q %c", header[257:265], header[156]))
		at += block + int(size+block-1)/block*block
	}

	return out
}

// TestContractFormats: --format writes the format it names, and --posix is
// --format=posix. A ustar archive carries the POSIX magic, has no extended
// header and cannot hold a name that is not ASCII; a posix one carries the
// same magic and holds that name in an extended header; a gnu one carries
// GNU's magic and holds the name as it is.
func TestContractFormats(t *testing.T) {
	t.Parallel()

	const (
		posix    = `"ustar\x0000"`
		gnu      = `"ustar  \x00"`
		accented = "accenté"
	)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "plain"), "plain", 0o644)
	writeFile(t, filepath.Join(dir, accented), accented, 0o644)

	extended := []string{posix + " 0", posix + " x", posix + " 0"}
	raw := []string{gnu + " 0", gnu + " 0"}

	for option, want := range map[string][]string{
		"--format=ustar":  {posix + " 0"},
		"--format=posix":  extended,
		"--format=pax":    extended,
		"--posix":         extended,
		"--format=gnu":    raw,
		"--format=oldgnu": raw,
	} {
		// A time finer than a second would have its extended header too.
		status, archive, stderr := run(t, nil, "-cf", "-", option, "--mtime=@0", "-C", dir, "plain", accented)

		if got := headerBlocks(t, archive); !slices.Equal(got, want) {
			t.Errorf("%s: header blocks %q; want %q", option, got, want)
		}

		wantNames, wantStatus := []string{"plain", accented}, tarcmd.ExitOK
		if option == "--format=ustar" {
			wantNames, wantStatus = []string{"plain"}, tarcmd.ExitError
		}

		if got := names(t, []byte(archive)); status != wantStatus || !slices.Equal(got, wantNames) {
			t.Errorf("%s: exit %d, entries %q, %q", option, status, got, stderr)
		}
	}
}
