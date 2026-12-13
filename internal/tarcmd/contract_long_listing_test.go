package tarcmd_test

import (
	"archive/tar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// listed is an archive of one entry of each kind -tv tells apart, and what
// -tv says of it, with and without --numeric-owner: GNU tar's line, the
// owner and the size in nineteen columns until an entry needs more, and as
// many from then on.
func listed(t *testing.T) (archive []byte, long, numeric string) {
	t.Helper()

	when := time.Date(2024, time.March, 4, 5, 6, 7, 0, time.UTC)
	date := when.Local().Format("2006-01-02 15:04") //nolint:gosmopolitan // local time, as tar lists it

	entry := func(kind byte, name string, mode int64, user, group string) *tar.Header {
		return &tar.Header{Typeflag: kind, Name: name, Mode: mode, Uname: user, Gname: group, ModTime: when}
	}

	link := entry(tar.TypeSymlink, "link", 0o777, "", "")
	link.Uid, link.Gid, link.Linkname = 1000, 1000, "file"

	hard := entry(tar.TypeLink, "hard", 0o644, "root", "root")
	hard.Linkname = "file"

	device := entry(tar.TypeChar, "tty", 0o620, "root", "tty")
	device.Devmajor, device.Devminor = 4, 64

	archive = crafted(t,
		entry(tar.TypeReg, "file", 0o644, "root", "root"),
		entry(tar.TypeDir, "dir/", 0o755, "root", "root"),
		link,
		hard,
		device,
		entry(tar.TypeFifo, "pipe", 0o600, "root", "root"),
		entry(tar.TypeReg, "setuid", 0o4755, "root", "root"),
		entry(tar.TypeReg, "sticky", 0o1644, "root", "root"),
		entry(tar.TypeReg, "wide", 0o644, "averylonguser", "averylonggroup"),
		entry(tar.TypeReg, "after", 0o644, "root", "root"),
	)

	long = strings.Join([]string{
		"-rw-r--r-- root/root         4 " + date + " file",
		"drwxr-xr-x root/root         0 " + date + " dir/",
		"lrwxrwxrwx 1000/1000         0 " + date + " link -> file",
		"hrw-r--r-- root/root         0 " + date + " hard link to file",
		"crw--w---- root/tty       4,64 " + date + " tty",
		"prw------- root/root         0 " + date + " pipe",
		"-rwsr-xr-x root/root         6 " + date + " setuid",
		"-rw-r--r-T root/root         6 " + date + " sticky",
		"-rw-r--r-- averylonguser/averylonggroup 4 " + date + " wide",
		"-rw-r--r-- root/root                    5 " + date + " after",
		"",
	}, "\n")

	numeric = strings.Join([]string{
		"-rw-r--r-- 0/0               4 " + date + " file",
		"drwxr-xr-x 0/0               0 " + date + " dir/",
		"lrwxrwxrwx 1000/1000         0 " + date + " link -> file",
		"hrw-r--r-- 0/0               0 " + date + " hard link to file",
		"crw--w---- 0/0            4,64 " + date + " tty",
		"prw------- 0/0               0 " + date + " pipe",
		"-rwsr-xr-x 0/0               6 " + date + " setuid",
		"-rw-r--r-T 0/0               6 " + date + " sticky",
		"-rw-r--r-- 0/0               4 " + date + " wide",
		"-rw-r--r-- 0/0               5 " + date + " after",
		"",
	}, "\n")

	return archive, long, numeric
}

// TestContractLongListing: -tv prints GNU tar's line for each kind of
// entry, the owner and the size in its nineteen columns, widened for good
// by an entry that needs more.
func TestContractLongListing(t *testing.T) {
	t.Parallel()

	archive, long, numeric := listed(t)

	if stdout, _ := mustRun(t, archive, "-tvf", "-"); stdout != long {
		t.Errorf("-tv lists\n%s\nwant\n%s", stdout, long)
	}

	if stdout, _ := mustRun(t, archive, "-tvf", "-", "--numeric-owner"); stdout != numeric {
		t.Errorf("-tv --numeric-owner lists\n%s\nwant\n%s", stdout, numeric)
	}
}

// TestContractInteropLongListing: GNU tar lists the same archive in the
// same lines.
func TestContractInteropLongListing(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	archive, long, numeric := listed(t)

	file := filepath.Join(t.TempDir(), "a.tar")
	if err := os.WriteFile(file, archive, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, stdout, stderr := gnuWith(t, system, "", "-tvf", file); stdout != long {
		t.Errorf("GNU tar -tv lists\n%s%s\nwant\n%s", stdout, stderr, long)
	}

	if _, stdout, stderr := gnuWith(t, system, "", "-tvf", file, "--numeric-owner"); stdout != numeric {
		t.Errorf("GNU tar -tv --numeric-owner lists\n%s%s\nwant\n%s", stdout, stderr, numeric)
	}
}
