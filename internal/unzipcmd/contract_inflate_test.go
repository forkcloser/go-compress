package unzipcmd_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// notInflating is Info-ZIP's words for deflated data that does not inflate.
const notInflating = "invalid compressed data to inflate"

// uninflating writes an archive of a deflated member "g" over those bytes,
// its header that of data which inflates to plain, and a sound member "ok".
func uninflating(t *testing.T, packed, plain string) string {
	t.Helper()

	damaged := stored("g", plain)
	damaged.Method = zip.Deflate

	return buildRaw(t, filepath.Join(t.TempDir(), "a.zip"),
		raw{header: damaged, data: packed}, raw{header: stored("ok", soundData), data: soundData})
}

// unpacked is text that tells where it was cut: lines that count.
func unpacked(lines int) string {
	var text strings.Builder

	for line := range lines {
		fmt.Fprintf(&text, "line %07d\n", line)
	}

	return text.String()
}

// spoiledBlocks is a deflate stream of the text in stored blocks of that
// length, the header of one of them, counted from 0, saying two lengths
// that do not agree: the stream inflates to that block, and no further.
func spoiledBlocks(text string, length, spoiled int) string {
	var stream []byte

	for block := 0; block*length < len(text); block++ {
		chunk := text[block*length : min((block+1)*length, len(text))]
		check := ^uint16(len(chunk))

		if block == spoiled {
			check ^= 0xff
		}

		last := byte(0)
		if (block+1)*length >= len(text) {
			last = 1
		}

		stream = append(stream, last)
		stream = binary.LittleEndian.AppendUint16(stream, uint16(len(chunk)))
		stream = binary.LittleEndian.AppendUint16(stream, check)
		stream = append(stream, chunk...)
	}

	return string(stream)
}

// noStreams is deflated data that does not inflate, by what is wrong with
// it.
func noStreams(t *testing.T) map[string]string {
	t.Helper()

	packed := deflated(t, deflatedData())

	return map[string]string{
		"no stream":          "\xff\xff\xff\xff",
		"a stream cut short": packed[:len(packed)/2],
		"no data":            "",
	}
}

// TestContractDataThatDoesNotInflate: deflated data that does not inflate
// is status 2 and Info-ZIP's words for it, where the reason the
// decompressor gave was written after the member's name: a line of their
// own after the member's under -t; one line, the member's name after the
// words, under -tq and, on standard error, under -p.
func TestContractDataThatDoesNotInflate(t *testing.T) {
	t.Parallel()

	for kind, packed := range noStreams(t) {
		archive := uninflating(t, packed, deflatedData())
		closing := "At least one error was detected in " + archive + ".\n"
		quietly := "  error:  " + notInflating + " g\n"

		for _, row := range []struct {
			option         string
			stdout, stderr string
		}{
			{
				option: "-t",
				stdout: "Archive:  " + archive + "\n" +
					"    testing: g                       \n  error:  " + notInflating + "\n" +
					"    testing: ok                       OK\n" + closing,
			},
			{option: "-tq", stdout: quietly + closing},
			{option: "-tqq", stdout: quietly},
			{option: "-p", stdout: soundData, stderr: quietly},
		} {
			status, stdout, stderr := run(t, row.option, archive)
			if status != unzipcmd.ExitError || stdout != row.stdout || stderr != row.stderr {
				t.Errorf("%s, unzip %s: exit %d\nstdout %q\nstderr %q\nwant\nstdout %q\nstderr %q",
					kind, row.option, status, stdout, stderr, row.stdout, row.stderr)
			}
		}
	}
}

// TestContractAFileOfDataThatDoesNotInflate: extracting, the member's file
// is left, as Info-ZIP leaves it, with the mode and the time of any other,
// and the words are on standard error: after the member's line, left open
// on standard output, or before its path when quiet. The status is 2 and
// nothing is said of a CRC, whatever the CRC of what was written: the
// build of Info-ZIP that macOS ships goes on to compare the two, and ends
// with 0 where they agree.
func TestContractAFileOfDataThatDoesNotInflate(t *testing.T) {
	t.Parallel()

	for kind, packed := range noStreams(t) {
		for _, plain := range []string{deflatedData(), ""} {
			archive := uninflating(t, packed, plain)
			into := filepath.Join(t.TempDir(), "o")
			named := func(verb, name string) string { return fmt.Sprintf("%11s: %-22s  ", verb, into+"/"+name) }

			status, stdout, stderr := run(t, "-o", archive, "-d", into)
			want := "Archive:  " + archive + "\n" + named("inflating", "g") + named("extracting", "ok") + "\n"

			if status != unzipcmd.ExitError || stdout != want || stderr != "\n  error:  "+notInflating+"\n" {
				t.Errorf("%s: exit %d\nstdout %q\nstderr %q\nwant stdout %q", kind, status, stdout, stderr, want)
			}

			left, err := os.Stat(filepath.Join(into, "g"))
			if err != nil {
				t.Fatalf("%s: %v", kind, err)
			}

			sound, err := os.Stat(filepath.Join(into, "ok"))
			if err != nil {
				t.Fatalf("%s: %v", kind, err)
			}

			if left.Size() != 0 || !left.ModTime().Equal(sound.ModTime()) ||
				runtime.GOOS != "windows" && left.Mode() != sound.Mode() {
				t.Errorf("%s: the file left is %d bytes, %v, %v; the sound one %v, %v",
					kind, left.Size(), left.Mode(), left.ModTime(), sound.Mode(), sound.ModTime())
			}

			status, stdout, stderr = run(t, "-oq", archive, "-d", into)
			if status != unzipcmd.ExitError || stdout != "" || stderr != "  error:  "+notInflating+" "+into+"/g\n" {
				t.Errorf("%s, quiet: exit %d\nstdout %q\nstderr %q", kind, status, stdout, stderr)
			}
		}
	}
}

// TestContractDataThatStopsInflatingIsWrittenByWindows: of data that
// inflates for a while, what is written is the windows of 65536 bytes that
// were filled before it stopped, as Info-ZIP writes them, under -p and in
// the file left: none of a window that was begun, and all of one that the
// last sound byte fills.
func TestContractDataThatStopsInflatingIsWrittenByWindows(t *testing.T) {
	t.Parallel()

	text := unpacked(16000)

	for _, tc := range []struct {
		name            string
		length, spoiled int
		written         int
	}{
		{name: "20000 bytes inflate", length: 20000, spoiled: 1, written: 0},
		{name: "49152 bytes inflate", length: 16384, spoiled: 3, written: 0},
		{name: "65536 bytes inflate", length: 16384, spoiled: 4, written: 65536},
		{name: "100000 bytes inflate", length: 20000, spoiled: 5, written: 65536},
		{name: "131072 bytes inflate", length: 16384, spoiled: 8, written: 131072},
		{name: "140000 bytes inflate", length: 20000, spoiled: 7, written: 131072},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			archive := uninflating(t, spoiledBlocks(text, tc.length, tc.spoiled), text)

			status, stdout, stderr := run(t, "-p", archive)
			if status != unzipcmd.ExitError || stdout != text[:tc.written]+soundData ||
				stderr != "  error:  "+notInflating+" g\n" {
				t.Errorf("-p: exit %d, %d bytes\nstderr %q", status, len(stdout), stderr)
			}

			into := filepath.Join(t.TempDir(), "o")

			status, _, stderr = run(t, "-oq", archive, "-d", into)
			if status != unzipcmd.ExitError || stderr != "  error:  "+notInflating+" "+into+"/g\n" {
				t.Errorf("-oq: exit %d\nstderr %q", status, stderr)
			}

			if left := readFile(t, filepath.Join(into, "g")); left != text[:tc.written] {
				t.Errorf("the file left holds %d bytes", len(left))
			}
		})
	}

	archive := uninflating(t, spoiledBlocks(text, 20000, -1), text)

	status, stdout, stderr := run(t, "-p", archive)
	if status != unzipcmd.ExitOK || stdout != text+soundData || stderr != "" {
		t.Errorf("sound: exit %d, %d bytes\nstderr %q", status, len(stdout), stderr)
	}
}

// refusing is a writer that takes nothing.
type refusing struct{}

var errRefused = errors.New("refused")

func (refusing) Write([]byte) (int, error) { return 0, errRefused }

// TestContractAWriteThatFailsIsNotDataThatDoesNotInflate: what -p could
// not write is reported in the writer's words, of sound deflated data and
// of data that would have stopped inflating after it; neither is said not
// to inflate.
func TestContractAWriteThatFailsIsNotDataThatDoesNotInflate(t *testing.T) {
	t.Parallel()

	text := unpacked(16000)

	for name, packed := range map[string]string{
		"sound":  deflated(t, text),
		"spoilt": spoiledBlocks(text, 20000, 5),
	} {
		damaged := stored("g", text)
		damaged.Method = zip.Deflate

		archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), raw{header: damaged, data: packed})

		var diag bytes.Buffer

		status := unzipcmd.Run([]string{"-p", archive}, refusing{}, &diag, "test")
		if status != unzipcmd.ExitError || diag.String() != "g:  refused\n" {
			t.Errorf("%s: exit %d\nstderr %q", name, status, diag.String())
		}
	}
}

// TestContractAStreamThatInfoZIPInflates: a stream with eight bytes of its
// middle overwritten, which Info-ZIP's decompressor inflates to its end,
// to 1666 bytes of the 1830 it held, and reports for their CRC. Go's stops
// in it. The status is the same, 2, and the line is not.
func TestContractAStreamThatInfoZIPInflates(t *testing.T) {
	t.Parallel()

	packed, err := hex.DecodeString(
		"95d4cd0dc2301044e13b556c011cd89df0574f70b025134bd852283fa283bcfbbb7d9aa9654d76b1b6d8c8c946fa8db36d" +
			"b9ccd94ab7de3ec9b6f67d75ab6d7d9fea3f7612078945e289c4ffffffffffffffffc44f84c20891a12344478a8e181d" +
			"393a827424e988d2916520cb607b4496812c035906b20c6419c8329065204b214b214bb1734596429642964296429642" +
			"963a6ab903",
	)
	if err != nil {
		t.Fatal(err)
	}

	damaged := stored("g", "")
	damaged.Method, damaged.CRC32, damaged.UncompressedSize64 = zip.Deflate, 0x7039dfd5, 1830

	archive := buildRaw(t, filepath.Join(t.TempDir(), "a.zip"), raw{header: damaged, data: string(packed)})

	closing := "At least one error was detected in " + archive + ".\n"

	status, stdout, _ := run(t, "-tq", archive)
	if status != unzipcmd.ExitError || stdout != "  error:  "+notInflating+" g\n"+closing {
		t.Errorf("exit %d\nstdout %q", status, stdout)
	}

	theirStatus, theirStdout, _ := theirs(t, "-tq", archive)
	if theirStatus != status ||
		theirStdout != "g                       bad CRC 247a458b  (should be 7039dfd5)\n"+closing {
		t.Errorf("Info-ZIP: exit %d\nstdout %q", theirStatus, theirStdout)
	}
}

// TestContractDataThatDoesNotInflateAsInfoZIP: Info-ZIP tests such a member
// with the same status and the same lines, and writes the same under -p;
// extracting, it ends with the same status, writes the same on standard
// output and leaves the same files. What it writes on standard error then
// is not compared: the build macOS ships adds a line for the CRC.
func TestContractDataThatDoesNotInflateAsInfoZIP(t *testing.T) {
	t.Parallel()

	for kind, packed := range noStreams(t) {
		for _, option := range []string{"-t", "-tq", "-tqq", "-p"} {
			t.Run(kind+" "+option, func(t *testing.T) {
				t.Parallel()

				archive := uninflating(t, packed, deflatedData())

				wantStatus, wantStdout, wantStderr := theirs(t, option, archive)

				status, stdout, stderr := run(t, option, archive)
				if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
					t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
						status, stdout, stderr, wantStatus, wantStdout, wantStderr)
				}
			})
		}

		for _, option := range []string{"-o", "-oq"} {
			t.Run(kind+" "+option, func(t *testing.T) {
				t.Parallel()

				archive := uninflating(t, packed, deflatedData())
				dir := t.TempDir()
				out, theirOut := filepath.Join(dir, "out"), filepath.Join(dir, "theirs")

				wantStatus, wantStdout, _ := theirs(t, option, archive, "-d", theirOut)

				status, stdout, _ := run(t, option, archive, "-d", out)
				if status != wantStatus || strings.ReplaceAll(stdout, out, theirOut) != wantStdout {
					t.Errorf("exit %d\nstdout %q\nInfo-ZIP: exit %d\nstdout %q", status, stdout, wantStatus, wantStdout)
				}

				created, wantCreated := under(t, out), under(t, theirOut)
				if !slices.Equal(created, wantCreated) {
					t.Fatalf("created %q, Info-ZIP %q", created, wantCreated)
				}

				for _, file := range created {
					if readFile(t, filepath.Join(out, file)) != readFile(t, filepath.Join(theirOut, file)) {
						t.Errorf("%s holds %q, Info-ZIP's %q", file,
							readFile(t, filepath.Join(out, file)), readFile(t, filepath.Join(theirOut, file)))
					}
				}
			})
		}
	}
}
