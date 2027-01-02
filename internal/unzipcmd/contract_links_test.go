package unzipcmd_test

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// longLink is a link's name longer than the 22 bytes a name is filled to.
const longLink = "ls____________________________"

// linked is the header of a symbolic link to target.
func linked(name, target string) zip.FileHeader {
	header := stored(name, target)
	header.SetMode(fs.ModeSymlink | 0o777)

	return header
}

// linksArchive is two stored links, one of a long name, a deflated one,
// and the file they point at, written to dir.
func linksArchive(t *testing.T, dir string) string {
	t.Helper()

	var packed bytes.Buffer

	deflater, err := flate.NewWriter(&packed, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := deflater.Write([]byte("target")); err != nil {
		t.Fatal(err)
	}

	if err := deflater.Close(); err != nil {
		t.Fatal(err)
	}

	deflated := linked("deflated", "target")
	deflated.Method = zip.Deflate

	return buildRaw(t, filepath.Join(dir, "links.zip"),
		raw{header: linked("ls", "target"), data: "target"},
		raw{header: linked(longLink, "target"), data: "target"},
		raw{header: deflated, data: packed.String()},
		raw{header: stored("target", "data\n"), data: "data\n"})
}

// TestContractLinks: a symbolic link is announced in Info-ZIP's line, its
// name filled to 22 bytes and a space after its target, by its method when
// it is deflated; the links are made once every entry is in place, and
// listed then. Quiet, nothing is written.
func TestContractLinks(t *testing.T) {
	archive := linksArchive(t, t.TempDir())
	into := t.TempDir()
	t.Chdir(into)

	want := "Archive:  " + archive + "\n" +
		"    linking: ls                      -> target \n" +
		"    linking: " + longLink + "  -> target \n" +
		"  inflating: deflated                -> target \n" +
		" extracting: target                  \n" +
		"finishing deferred symbolic links:\n" +
		"  ls                     -> target\n" +
		"  " + longLink + " -> target\n" +
		"  deflated               -> target\n"

	if status, stdout, stderr := run(t, archive); status != unzipcmd.ExitOK || stdout != want || stderr != "" {
		t.Errorf("unzip archive: exit %d\nstdout %q\nstderr %q\nwant stdout %q", status, stdout, stderr, want)
	}

	for _, name := range []string{"ls", longLink, "deflated"} {
		if target, err := os.Readlink(filepath.Join(into, name)); err != nil || target != "target" {
			t.Errorf("%s: a link to %q, %v", name, target, err)
		}
	}

	if status, stdout, stderr := run(t, "-qo", archive); status != unzipcmd.ExitOK || stdout != "" || stderr != "" {
		t.Errorf("unzip -qo archive: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	if target, err := os.Readlink(filepath.Join(into, "ls")); err != nil || target != "target" {
		t.Errorf("after -qo: a link to %q, %v", target, err)
	}
}

// TestContractLinksAsInfoZIP: the same run writes what Info-ZIP writes, to
// the byte, and leaves the same links.
func TestContractLinksAsInfoZIP(t *testing.T) {
	archive := linksArchive(t, t.TempDir())

	their := t.TempDir()
	t.Chdir(their)

	wantStatus, wantStdout, wantStderr := theirs(t, archive)

	mine := t.TempDir()
	t.Chdir(mine)

	status, stdout, stderr := run(t, archive)
	if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
		t.Errorf("unzip archive: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
			status, stdout, stderr, wantStatus, wantStdout, wantStderr)
	}

	for _, name := range []string{"ls", longLink, "deflated"} {
		got, err := os.Readlink(filepath.Join(mine, name))
		want, theirErr := os.Readlink(filepath.Join(their, name))

		if err != nil || theirErr != nil || got != want {
			t.Errorf("%s: a link to %q, %v; Info-ZIP's to %q, %v", name, got, err, want, theirErr)
		}
	}
}

// throughArchive is a file in a directory, a link to that directory, and
// an entry named through the link.
func throughArchive(t *testing.T) string {
	t.Helper()

	return buildRaw(t, filepath.Join(t.TempDir(), "through.zip"),
		raw{header: stored("real/kept", "kept\n"), data: "kept\n"},
		raw{header: linked("via", "real"), data: "real"},
		raw{header: stored("via/file", "through\n"), data: "through\n"})
}

// TestContractNothingIsWrittenThroughALink: an entry named through a link
// the archive brought is not extracted: the link is not one yet when the
// entry is met. The status is 2, the rest is extracted and the link made.
func TestContractNothingIsWrittenThroughALink(t *testing.T) {
	t.Parallel()

	archive := throughArchive(t)
	into := t.TempDir()

	status, _, stderr := run(t, "-q", archive, "-d", into)
	if status != unzipcmd.ExitError || !strings.Contains(stderr, "via") {
		t.Errorf("unzip: exit %d, stderr %q", status, stderr)
	}

	through(t, into)
}

// through looks at what a run left of throughArchive.
func through(t *testing.T, into string) {
	t.Helper()

	if _, err := os.Lstat(filepath.Join(into, "real", "file")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the entry named through the link, in the directory linked to: %v", err)
	}

	if got := readFile(t, filepath.Join(into, "real", "kept")); got != "kept\n" {
		t.Errorf("the file in the directory: %q", got)
	}

	if target, err := os.Readlink(filepath.Join(into, "via")); err != nil || target != "real" {
		t.Errorf("the link: to %q, %v", target, err)
	}
}

// TestContractNothingIsWrittenThroughALinkAsInfoZIP: Info-ZIP ends with the
// same status and leaves the same.
func TestContractNothingIsWrittenThroughALinkAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive := throughArchive(t)
	their := t.TempDir()

	wantStatus, _, _ := theirs(t, "-q", archive, "-d", their)
	through(t, their)

	if status, _, _ := run(t, "-q", archive, "-d", t.TempDir()); status != wantStatus {
		t.Errorf("unzip: exit %d; Info-ZIP: exit %d", status, wantStatus)
	}
}

// TestContractALinkWithoutATargetIsAFile: an entry typed as a link and
// empty is extracted as the empty file it is, and announced as one.
func TestContractALinkWithoutATargetIsAFile(t *testing.T) {
	t.Parallel()

	archive := buildRaw(t, filepath.Join(t.TempDir(), "empty.zip"), raw{header: linked("none", "")})
	into := t.TempDir()

	want := "Archive:  " + archive + "\n extracting: " + into + "/none  \n"

	status, stdout, stderr := run(t, archive, "-d", into)
	if status != unzipcmd.ExitOK || stdout != want || stderr != "" {
		t.Errorf("unzip: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}

	if info, err := os.Lstat(filepath.Join(into, "none")); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		t.Errorf("the entry: %v, %v", info, err)
	}

	// Info-ZIP writes the same and leaves a file too.
	their := t.TempDir()

	wantStatus, wantStdout, _ := theirs(t, archive, "-d", their)
	if status != wantStatus || strings.ReplaceAll(stdout, into, their) != wantStdout {
		t.Errorf("unzip: exit %d, stdout %q; Info-ZIP: exit %d, stdout %q", status, stdout, wantStatus, wantStdout)
	}

	if info, err := os.Lstat(filepath.Join(their, "none")); err != nil || !info.Mode().IsRegular() {
		t.Errorf("Info-ZIP's entry: %v, %v", info, err)
	}
}

// replacing is what the file of a link's name holds: it begins with the
// link's target, and is not the file that stood for the link.
const replacing = "t, and more\n"

// twice is a link and, after it, a file of the link's name.
func twice(t *testing.T) string {
	t.Helper()

	return buildRaw(t, filepath.Join(t.TempDir(), "twice.zip"),
		raw{header: linked("x", "t"), data: "t"},
		raw{header: stored("x", replacing), data: replacing})
}

// twoLinks is two links of one name, their targets of one length.
func twoLinks(t *testing.T) string {
	t.Helper()

	return buildRaw(t, filepath.Join(t.TempDir(), "links.zip"),
		raw{header: linked("x", "one"), data: "one"},
		raw{header: linked("x", "two"), data: "two"})
}

// TestContractALinkReplacedBeforeTheEnd: under -o an entry of a link's name
// met after it takes the place of the file that stood for the link. That
// entry stays, as the later of two entries of any name does: the link is
// not made and is said to have failed, which is an error: status 2. With
// -n the link is the one that stays.
func TestContractALinkReplacedBeforeTheEnd(t *testing.T) {
	t.Parallel()

	archive := twice(t)

	for _, options := range []string{"-o", "-qo"} {
		into := t.TempDir()
		failed := "warning:  deferred symlink (" + into + "/x) failed:\n          invalid placeholder file\n"

		status, _, stderr := run(t, options, archive, "-d", into)
		if status != unzipcmd.ExitError || stderr != failed {
			t.Errorf("unzip %s: exit %d, stderr %q", options, status, stderr)
		}

		if info, err := os.Lstat(filepath.Join(into, "x")); err != nil || !info.Mode().IsRegular() ||
			readFile(t, filepath.Join(into, "x")) != replacing {
			t.Errorf("unzip %s: the entry met last: %v, %v", options, info, err)
		}
	}

	// Of two links of one name the second is the one made.
	into := t.TempDir()
	failed := "warning:  deferred symlink (" + into + "/x) failed:\n          invalid placeholder file\n"

	if status, _, stderr := run(t, "-qo", twoLinks(t), "-d", into); status != unzipcmd.ExitError || stderr != failed {
		t.Errorf("unzip -qo of two links: exit %d, stderr %q", status, stderr)
	}

	if target, err := os.Readlink(filepath.Join(into, "x")); err != nil || target != "two" {
		t.Errorf("unzip -qo of two links: a link to %q, %v", target, err)
	}

	into = t.TempDir()

	status, _, stderr := run(t, "-n", archive, "-d", into)
	if status != unzipcmd.ExitOK || stderr != "" {
		t.Errorf("unzip -n: exit %d, stderr %q", status, stderr)
	}

	if target, err := os.Readlink(filepath.Join(into, "x")); err != nil || target != "t" {
		t.Errorf("unzip -n: a link to %q, %v", target, err)
	}
}

// TestContractALinkReplacedBeforeTheEndAsInfoZIP: Info-ZIP writes the same
// on both streams, and its build for macOS, which says of itself that it
// is modified, ends with the same status: 2 after the link it does not
// make. The source leaves the status as it was (extract.c:
// set_deferred_symlink returns nothing), and is not followed in that.
func TestContractALinkReplacedBeforeTheEndAsInfoZIP(t *testing.T) {
	t.Parallel()

	_, banner, _ := theirs(t, "-v")
	apple := strings.Contains(banner, "modifications by Apple")

	for _, archive := range []string{twice(t), twoLinks(t)} {
		for _, options := range []string{"-o", "-qo", "-n"} {
			// Whole paths, as long as each other: the system's unzip may
			// write the one it resolved.
			mine, their := resolved(t, t.TempDir()), resolved(t, t.TempDir())

			wantStatus, wantStdout, wantStderr := theirs(t, options, archive, "-d", their)

			if replaced := options != "-n"; replaced && !apple {
				if wantStatus != unzipcmd.ExitOK {
					t.Errorf("unzip %s: Info-ZIP's source: exit %d", options, wantStatus)
				}

				wantStatus = unzipcmd.ExitError
			}

			status, stdout, stderr := run(t, options, archive, "-d", mine)
			if status != wantStatus || stdout != strings.ReplaceAll(wantStdout, their, mine) ||
				stderr != strings.ReplaceAll(wantStderr, their, mine) {
				t.Errorf("unzip %s %s: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					options, filepath.Base(archive), status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}
