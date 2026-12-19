package unzipcmd_test

import (
	"archive/zip"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// linkTarget is where the links of these tests point.
const linkTarget = "some/where/else/"

// damagedLinks is archives of a symbolic link whose data is damaged, and a
// sound file "ok": each with the link's name and whether its target
// inflates, to be found of another CRC than its header's, or does not.
func damagedLinks(t *testing.T) map[string]struct {
	archive  string
	link     string
	inflates bool
} {
	t.Helper()

	dir := t.TempDir()
	packed := deflated(t, linkTarget)
	sound := raw{header: stored("ok", soundData), data: soundData}

	link := func(name string, method uint16, data string, spoiled bool) raw {
		header := linked(name, linkTarget)
		header.Method = method

		if spoiled {
			header.CRC32 ^= 1
		}

		return raw{header: header, data: data}
	}
	archive := func(name string, entries ...raw) string {
		return buildRaw(t, filepath.Join(dir, name+".zip"), entries...)
	}

	return map[string]struct {
		archive  string
		link     string
		inflates bool
	}{
		"a wrong CRC": {archive("crc", link("l", zip.Deflate, packed, true), sound), "l", true},
		"a wrong CRC, stored": {
			archive("stored", link("l", zip.Store, linkTarget, true), sound), "l", true,
		},
		"a wrong CRC, in a directory": {
			archive("crc-in", link("d/l", zip.Deflate, packed, true), sound), "d/l", true,
		},
		"a wrong CRC, the last member": {
			archive("crc-last", sound, link("l", zip.Deflate, packed, true)), "l", true,
		},
		"a wrong CRC, before a sound link": {
			archive("crc-two", link("l", zip.Deflate, packed, true), link("m", zip.Deflate, packed, false), sound),
			"l", true,
		},
		"no stream": {archive("none", link("l", zip.Deflate, "\xff\xff\xff\xff", false), sound), "l", false},
		"a stream cut short": {
			archive("cut", link("l", zip.Deflate, packed[:len(packed)/2], false), sound), "l", false,
		},
		"no stream, in a directory": {
			archive("none-in", link("d/l", zip.Deflate, "\xff\xff\xff\xff", false), sound), "d/l", false,
		},
		"no stream, the last member": {
			archive("none-last", sound, link("l", zip.Deflate, "\xff\xff\xff\xff", false)), "l", false,
		},
		"no stream, before a sound link": {
			archive("none-two",
				link("l", zip.Deflate, "\xff\xff\xff\xff", false), link("m", zip.Deflate, packed, false), sound),
			"l", false,
		},
	}
}

// TestContractALinkWhoseTargetHasAnotherCRC: a symbolic link whose target
// has another CRC than its header's is made all the same, as Info-ZIP
// makes it, with status 2. What is said of the CRC is what is said of a
// file's: after the link's line, which it ends, or on a line with the
// link's path when quiet.
func TestContractALinkWhoseTargetHasAnotherCRC(t *testing.T) {
	t.Parallel()

	for name, tc := range damagedLinks(t) {
		if !tc.inflates {
			continue
		}

		out := filepath.Join(t.TempDir(), "out")
		path := filepath.Join(out, filepath.FromSlash(tc.link))
		sum := crc32.ChecksumIEEE([]byte(linkTarget))
		mismatch := fmt.Sprintf("bad CRC %08x  (should be %08x)\n", sum, sum^1)

		status, stdout, stderr := run(t, "-o", tc.archive, "-d", out)
		if status != unzipcmd.ExitError || stderr != " "+mismatch ||
			!strings.Contains(stdout, ": "+path+"  -> "+linkTarget+" ") ||
			!strings.Contains(stdout, "finishing deferred symbolic links:\n  "+path+" -> "+linkTarget+"\n") ||
			strings.Contains(stdout, "-> "+linkTarget+" \n") != strings.Contains(name, "sound link") {
			t.Errorf("%s, -o: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		if target, err := os.Readlink(path); err != nil || target != linkTarget {
			t.Errorf("%s, -o: a link to %q, %v", name, target, err)
		}

		status, stdout, stderr = run(t, "-oq", tc.archive, "-d", out)
		if status != unzipcmd.ExitError || stdout != "" || stderr != path+"  "+mismatch {
			t.Errorf("%s, -oq: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		if target, err := os.Readlink(path); err != nil || target != linkTarget {
			t.Errorf("%s, -oq: a link to %q, %v", name, target, err)
		}
	}
}

// TestContractALinkWhoseTargetDoesNotInflate: of a symbolic link whose
// target does not inflate no link is made, with status 2: Info-ZIP's lines
// for such data, then its warning that the link failed. The file it was
// writing the target to is left, empty, as Info-ZIP leaves it.
func TestContractALinkWhoseTargetDoesNotInflate(t *testing.T) {
	t.Parallel()

	for name, tc := range damagedLinks(t) {
		if tc.inflates {
			continue
		}

		out := filepath.Join(t.TempDir(), "out")
		path := filepath.Join(out, filepath.FromSlash(tc.link))
		failed := "warning:  symbolic link (" + path + ") failed\n"

		status, stdout, stderr := run(t, "-o", tc.archive, "-d", out)
		if status != unzipcmd.ExitError || stderr != "\n  error:  "+notInflating+"\n"+failed ||
			!strings.Contains(stdout, "  inflating: "+path+"  ") || strings.Contains(stdout, path+"  ->") ||
			strings.Contains(stdout, path+" ->") {
			t.Errorf("%s, -o: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
			t.Errorf("%s, -o: %v, %v", name, info, err)
		}

		status, stdout, stderr = run(t, "-oq", tc.archive, "-d", out)
		if status != unzipcmd.ExitError || stdout != "" || stderr != "  error:  "+notInflating+" "+path+"\n"+failed {
			t.Errorf("%s, -oq: exit %d\nstdout %q\nstderr %q", name, status, stdout, stderr)
		}

		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
			t.Errorf("%s, -oq: %v, %v", name, info, err)
		}
	}
}

// TestContractADamagedLinkAsInfoZIP: Info-ZIP extracts each of those
// archives with the same status and the same lines, and leaves the same
// links and the same files, of the same mode. After a target that does not
// inflate, the build macOS ships adds a line for the CRC, as it does of a
// file: that line is taken out of what is compared.
func TestContractADamagedLinkAsInfoZIP(t *testing.T) {
	t.Parallel()

	for name, tc := range damagedLinks(t) {
		for _, option := range []string{"-o", "-oq"} {
			t.Run(name+" "+option, func(t *testing.T) {
				t.Parallel()

				// Whole, since the system's unzip may write the path it resolved.
				out, theirOut := resolved(t, t.TempDir()), resolved(t, t.TempDir())

				wantStatus, wantStdout, wantStderr := theirs(t, option, tc.archive, "-d", theirOut)

				if lines := strings.SplitAfter(wantStderr, "\n"); !tc.inflates && len(lines) > 1 &&
					strings.Contains(lines[len(lines)-2], "bad CRC 00000000") {
					wantStderr = strings.Join(lines[:len(lines)-2], "")
				}

				status, stdout, stderr := run(t, option, tc.archive, "-d", out)
				if status != wantStatus || stdout != strings.ReplaceAll(wantStdout, theirOut, out) ||
					stderr != strings.ReplaceAll(wantStderr, theirOut, out) {
					t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
						status, stdout, stderr, wantStatus, wantStdout, wantStderr)
				}

				created, wantCreated := under(t, out), under(t, theirOut)
				if !slices.Equal(created, wantCreated) {
					t.Fatalf("created %q, Info-ZIP %q", created, wantCreated)
				}

				for _, file := range created {
					mine, theirFile := left(t, filepath.Join(out, file)), left(t, filepath.Join(theirOut, file))
					if mine != theirFile {
						t.Errorf("%s is %s, Info-ZIP's %s", file, mine, theirFile)
					}
				}
			})
		}
	}
}

// TestContractADamagedLinkWhereAFileStands: a link is not read where a
// file stands at its name and is to be kept, by -n: nothing is said of its
// data, as Info-ZIP says nothing, and the file stays.
func TestContractADamagedLinkWhereAFileStands(t *testing.T) {
	t.Parallel()

	for name, tc := range damagedLinks(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			out, theirOut := resolved(t, t.TempDir()), resolved(t, t.TempDir())

			for _, dir := range []string{out, theirOut} {
				path := filepath.Join(dir, filepath.FromSlash(tc.link))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}

				if err := os.WriteFile(path, []byte("kept"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			wantStatus, wantStdout, wantStderr := theirs(t, "-n", tc.archive, "-d", theirOut)

			status, stdout, stderr := run(t, "-n", tc.archive, "-d", out)
			if status != unzipcmd.ExitOK || stderr != "" || status != wantStatus ||
				stdout != strings.ReplaceAll(wantStdout, theirOut, out) || stderr != wantStderr {
				t.Errorf("exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}

			if kept := readFile(t, filepath.Join(out, filepath.FromSlash(tc.link))); kept != "kept" {
				t.Errorf("the file holds %q", kept)
			}
		})
	}
}

// left is what stands at a path: its mode, and the target of a link or the
// length of a file.
func left(t *testing.T, path string) string {
	t.Helper()

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}

	if info.Mode()&os.ModeSymlink == 0 {
		return fmt.Sprintf("%v, %d bytes", info.Mode(), info.Size())
	}

	target, err := os.Readlink(path)
	if err != nil {
		t.Fatal(err)
	}

	return "a link to " + target
}
