package unzipcmd_test

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"fmt"
	"hash/crc32"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// The entries of the damaged archive: three whose data is not what the CRC
// stored for them says, one of them deflated and one in a directory, and
// one that is sound.
const (
	storedData   = "stored stored stored\n"
	deepData     = "deep\n"
	soundData    = "fine\n"
	wrongCRC     = 1
	deflatedName = "df"
)

func deflatedData() string {
	return strings.Repeat("deflated line\n", 200)
}

// damagedArchive writes the archive under dir.
func damagedArchive(t *testing.T, dir string) string {
	t.Helper()

	var packed bytes.Buffer

	deflater, err := flate.NewWriter(&packed, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := deflater.Write([]byte(deflatedData())); err != nil {
		t.Fatal(err)
	}

	if err := deflater.Close(); err != nil {
		t.Fatal(err)
	}

	wrong := func(name, content string) zip.FileHeader {
		header := stored(name, content)
		header.CRC32 = wrongCRC

		return header
	}

	deflated := wrong(deflatedName, deflatedData())
	deflated.Method = zip.Deflate

	return buildRaw(t, filepath.Join(dir, "damaged.zip"),
		raw{header: wrong("st", storedData), data: storedData},
		raw{header: deflated, data: packed.String()},
		raw{header: wrong("dir/deep", deepData), data: deepData},
		raw{header: stored("ok", soundData), data: soundData})
}

// badCRC is Info-ZIP's words for data of that content under the wrong CRC.
func badCRC(content string) string {
	return fmt.Sprintf("bad CRC %08x  (should be %08x)", crc32.ChecksumIEEE([]byte(content)), wrongCRC)
}

// TestContractBadCRC: an entry whose data is not what its CRC says is status
// 2, and is said in Info-ZIP's words, with the CRC the data has and the one
// stored: after the entry's line under -t; after its name alone under -tq
// and, on standard error, under -p; when extracting, on standard error
// after the entry's line left open on standard output, and after its path
// when quiet.
func TestContractBadCRC(t *testing.T) {
	t.Parallel()

	archive := damagedArchive(t, t.TempDir())
	st, df, deep := badCRC(storedData), badCRC(deflatedData()), badCRC(deepData)

	tested := "    testing: st                       " + st + "\n" +
		"    testing: df                       " + df + "\n" +
		"    testing: dir/deep                 " + deep + "\n"
	quietly := "st                      " + st + "\n" +
		"df                      " + df + "\n" +
		"dir/deep                " + deep + "\n"
	closing := "At least one error was detected in " + archive + ".\n"

	for _, row := range []struct {
		args           []string
		stdout, stderr string
	}{
		{[]string{"-t", archive}, "Archive:  " + archive + "\n" + tested + "    testing: ok                       OK\n" + closing, ""},
		{[]string{"-tq", archive}, quietly + closing, ""},
		{[]string{"-p", archive}, storedData + deflatedData() + deepData + soundData, quietly},
		{[]string{"-p", archive, "ok", "dir/*"}, deepData + soundData, "dir/deep                " + deep + "\n"},
	} {
		status, stdout, stderr := run(t, row.args...)
		if status != unzipcmd.ExitError || stdout != row.stdout || stderr != row.stderr {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nwant\nstdout %q\nstderr %q",
				row.args, status, stdout, stderr, row.stdout, row.stderr)
		}
	}

	into := filepath.Join(t.TempDir(), "o")
	named := func(verb, name string) string { return fmt.Sprintf("%11s: %-22s  ", verb, into+"/"+name) }

	status, stdout, stderr := run(t, archive, "-d", into)
	if want := "Archive:  " + archive + "\n" + named("extracting", "st") + named("inflating", "df") +
		named("extracting", "dir/deep") + named("extracting", "ok") + "\n"; status != unzipcmd.ExitError ||
		stdout != want || stderr != " "+st+"\n "+df+"\n "+deep+"\n" {
		t.Errorf("unzip archive -d dir: exit %d\nstdout %q\nstderr %q\nwant stdout %q", status, stdout, stderr, want)
	}

	if got := readFile(t, filepath.Join(into, "ok")); got != soundData {
		t.Errorf("the sound entry: %q", got)
	}

	path := func(name, words string) string { return into + "/" + name + "  " + words + "\n" }

	status, stdout, stderr = run(t, "-qo", archive, "-d", into)
	if status != unzipcmd.ExitError || stdout != "" ||
		stderr != path("st", st)+path("df", df)+path("dir/deep", deep) {
		t.Errorf("unzip -qo archive -d dir: exit %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
}

// TestContractBadCRCAsInfoZIP: Info-ZIP ends with the same status and writes
// the same on each stream, in each of these modes. What it leaves of a
// damaged entry when extracting is not looked at here.
func TestContractBadCRCAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive := damagedArchive(t, t.TempDir())

	for _, args := range [][]string{{"-t", archive}, {"-tq", archive}, {"-p", archive}, {"-p", archive, "ok", "dir/*"}} {
		wantStatus, wantStdout, wantStderr := theirs(t, args...)

		status, stdout, stderr := run(t, args...)
		if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				args, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}
	}

	// Each into a directory of its own, named in what both write: the
	// directories' paths are as long as each other, and whole, since the
	// system's unzip may write the path it resolved.
	mine, their := resolved(t, t.TempDir()), resolved(t, t.TempDir())

	for _, options := range []string{"-o", "-qo"} {
		wantStatus, wantStdout, wantStderr := theirs(t, options, archive, "-d", their)

		status, stdout, stderr := run(t, options, archive, "-d", mine)
		if status != wantStatus || stdout != strings.ReplaceAll(wantStdout, their, mine) ||
			stderr != strings.ReplaceAll(wantStderr, their, mine) {
			t.Errorf("unzip %s archive -d dir: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				options, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}
	}
}

func resolved(t *testing.T, dir string) string {
	t.Helper()

	path, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}

	return path
}
