package unzipcmd_test

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// carrying is an archive of the members, where a "~" at the end of a name
// is a slash in the archive: a directory entry that carries the member's
// data, which archive/zip does not write.
func carrying(t *testing.T, members ...member) (archive, dir string) {
	t.Helper()

	dir = t.TempDir()
	archive = build(t, filepath.Join(dir, "a.zip"), members...)

	written, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}

	for _, entry := range members {
		if name, marked := strings.CutSuffix(entry.name, "~"); marked {
			written = bytes.ReplaceAll(written, []byte(entry.name), []byte(name+"/"))
		}
	}

	if err := os.WriteFile(archive, written, 0o644); err != nil {
		t.Fatal(err)
	}

	return archive, dir
}

// sound is such an archive whose data is what its headers say: a directory
// entry with stored data, one with deflated data, one whose name ends with
// two slashes, one with no data, and a file.
func sound(t *testing.T) (archive, dir string) {
	t.Helper()

	return carrying(t,
		member{name: "stored~", data: "stored\n", store: true},
		member{name: "deflated~", data: strings.Repeat("deflated\n", 40)},
		member{name: "twice/~", data: "twice\n", store: true},
		member{name: "none/"},
		member{name: "file.txt", data: "file\n", store: true},
	)
}

// TestContractADirectoryEntrysDataIsTested: -t tests the data a directory
// entry carries like a file's, as Info-ZIP does, and finds it sound; data
// that is not what its CRC says is reported as a file's is, status 2. It
// reported every such entry as damaged, "invalid compressed data to
// inflate", whatever its data.
func TestContractADirectoryEntrysDataIsTested(t *testing.T) {
	t.Parallel()

	archive, _ := sound(t)
	lines := "Archive:  " + archive + "\n"

	for _, name := range []string{"stored/", "deflated/", "twice//", "none/", "file.txt"} {
		lines += fmt.Sprintf("%11s: %-22s   OK\n", "testing", name)
	}

	lines += "No errors detected in compressed data of " + archive + ".\n"

	if status, stdout, stderr := run(t, "-t", archive); status != unzipcmd.ExitOK || stdout != lines || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q\nwant stdout %q", status, stdout, stderr, lines)
	}

	archive, _ = carrying(t, member{name: "bad~", data: "data\n", badCRC: true})

	status, stdout, stderr := run(t, "-t", archive)
	if status != unzipcmd.ExitError || stderr != "" ||
		!strings.Contains(stdout, fmt.Sprintf("%11s: %-22s   bad CRC ", "testing", "bad/")) {
		t.Errorf("a CRC that is wrong: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// TestContractADirectoryEntrysDataIsWrittenUnderP: -p writes the data a
// directory entry carries, as Info-ZIP does, and nothing for one that
// carries none. It passed every directory entry over.
func TestContractADirectoryEntrysDataIsWrittenUnderP(t *testing.T) {
	t.Parallel()

	archive, _ := sound(t)
	data := "stored\n" + strings.Repeat("deflated\n", 40) + "twice\n" + "file\n"

	if status, stdout, stderr := run(t, "-p", archive); status != unzipcmd.ExitOK || stdout != data || stderr != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	archive, _ = carrying(t, member{name: "bad~", data: "data\n", badCRC: true})

	status, stdout, stderr := run(t, "-p", archive)
	if status != unzipcmd.ExitError || stdout != "data\n" || !strings.HasPrefix(stderr, "bad/ ") ||
		!strings.Contains(stderr, "bad CRC ") {
		t.Errorf("a CRC that is wrong: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// TestContractADirectoryEntrysDataIsNotExtracted: extracting, a directory
// entry that carries data is a directory and its data goes nowhere, sound
// or not, as with Info-ZIP: status 0.
func TestContractADirectoryEntrysDataIsNotExtracted(t *testing.T) {
	t.Parallel()

	archive, dir := sound(t)
	out := filepath.Join(dir, "out")

	status, _, stderr := run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitOK || stderr != "" ||
		!slices.Equal(under(t, out), []string{"deflated/", "file.txt", "none/", "stored/", "twice/"}) {
		t.Errorf("exit %d, stderr %q, created %q", status, stderr, under(t, out))
	}

	archive, dir = carrying(t, member{name: "bad~", data: "data\n", badCRC: true})
	out = filepath.Join(dir, "out")

	status, _, stderr = run(t, "-o", archive, "-d", out)
	if status != unzipcmd.ExitOK || stderr != "" || !slices.Equal(under(t, out), []string{"bad/"}) {
		t.Errorf("a CRC that is wrong: exit %d, stderr %q, created %q", status, stderr, under(t, out))
	}
}

// TestContractADirectoryEntrysDataThatDoesNotInflate: deflate data that
// does not inflate is an error under -t and -p in a directory entry of no
// size too, as it is to Info-ZIP, status 2. Such an entry was found sound.
func TestContractADirectoryEntrysDataThatDoesNotInflate(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	writer := zip.NewWriter(&buf)

	raw, err := writer.CreateRaw(&zip.FileHeader{Name: "bad~", Method: zip.Deflate, CompressedSize64: 4})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := raw.Write([]byte{0xff, 0xff, 0xff, 0xff}); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	archive := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(archive, bytes.ReplaceAll(buf.Bytes(), []byte("bad~"), []byte("bad/")), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, option := range []string{"-t", "-p"} {
		wantStatus, _, _ := theirs(t, option, archive)

		status, stdout, stderr := run(t, option, archive)
		if status != unzipcmd.ExitError || status != wantStatus ||
			!strings.Contains(stdout+stderr, "invalid compressed data to inflate") {
			t.Errorf(
				"unzip %s: exit %d (Info-ZIP: %d)\nstdout %q\nstderr %q",
				option,
				status,
				wantStatus,
				stdout,
				stderr,
			)
		}
	}
}

// TestContractADirectoryEntrysDataAsInfoZIP: Info-ZIP writes the same
// lines on each stream, with the same status, and creates the same
// directories.
func TestContractADirectoryEntrysDataAsInfoZIP(t *testing.T) {
	t.Parallel()

	archives := map[string]func(*testing.T) (string, string){
		"sound": sound,
		"bad": func(t *testing.T) (string, string) {
			t.Helper()

			return carrying(t, member{name: "bad~", data: "data\n", badCRC: true})
		},
	}

	for name, made := range archives {
		for _, option := range []string{"-t", "-tq", "-p", "-l"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				archive, _ := made(t)

				wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

				status, stdout, stderr := run(t, option, archive)
				if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
					t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
						status, stdout, stderr, wantStatus, wantStdout, wantStderr)
				}
			})
		}

		for _, option := range []string{"-o", "-oq"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				archive, dir := made(t)
				out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

				wantStatus, wantStdout, wantStderr := theirs(t, option, archive, "-d", theirOut)
				wantStdout = asTheSource(t, wantStdout)

				status, stdout, stderr := run(t, option, archive, "-d", out)
				if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout ||
					stderr != wantStderr || !slices.Equal(under(t, out), under(t, theirOut)) {
					t.Errorf(
						"exit %d\nstdout %q\nstderr %q\ncreated %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q\ncreated %q",
						status,
						stdout,
						stderr,
						under(t, out),
						wantStatus,
						wantStdout,
						wantStderr,
						under(t, theirOut),
					)
				}
			})
		}
	}
}
