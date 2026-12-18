//go:build unix

package tarcmd_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// heldFifo is a new fifo with both of its ends open: the one read from, and
// a writer's, which keeps a read waiting for bytes where it would end.
//
// Neither open waits for the other end. One that waits is interrupted now
// and then where the system does not restart it, as on macOS; os opens
// again, and the other end has by then seen this one come and go: a writer
// is told of a broken pipe, and the open waits for one that has left.
func heldFifo(t *testing.T) (string, *os.File, int) {
	t.Helper()

	fifo := filepath.Join(t.TempDir(), "fifo")

	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Skipf("no fifo here: %v", err)
	}

	reading, err := syscall.Open(fifo, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}

	writing, err := syscall.Open(fifo, syscall.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}

	if err = syscall.SetNonblock(reading, false); err != nil {
		t.Fatal(err)
	}

	return fifo, os.NewFile(uintptr(reading), fifo), writing
}

// TestContractArchiveFileThatCannotBeWritten: the archive named is the -f
// file, and the reason the system's alone, plain or compressed: a fifo
// whose reader went away.
func TestContractArchiveFileThatCannotBeWritten(t *testing.T) {
	t.Parallel()

	dir := unwritten(t, 1<<20)

	for _, flag := range []string{"--no-recursion", "-z", "-J", "--zstd", "--lz4"} {
		fifo, reader, writing := heldFifo(t)

		var diag bytes.Buffer

		status := make(chan int, 1)

		go func() { status <- tarcmd.Run([]string{flag, "-cf", fifo, "-C", dir, "big"}, nil, nil, &diag, "test") }()

		// The archive's first byte says tar has the fifo open, with the file
		// larger than a fifo holds still to come.
		first := make(chan error, 1)

		go func() {
			_, err := reader.Read(make([]byte, 1))
			first <- err
		}()

		select {
		case err := <-first:
			if err != nil {
				t.Fatal(err)
			}
		case got := <-status:
			t.Fatalf("%s: exit %d, %q, with nothing written to the archive", flag, got, diag.String())
		}

		if err := syscall.Close(writing); err != nil {
			t.Fatal(err)
		}

		if err := reader.Close(); err != nil {
			t.Fatal(err)
		}

		want := "tar: " + fifo + ": Cannot write: Broken pipe\ntar: Error is not recoverable: exiting now\n"
		if got := <-status; got != tarcmd.ExitError || diag.String() != want {
			t.Errorf("%s: exit %d, %q; want %d, %q", flag, got, diag.String(), tarcmd.ExitError, want)
		}
	}
}

// TestContractInteropArchiveFileThatCannotBeWritten: GNU tar says the same
// of a device that is full, where there is one.
func TestContractInteropArchiveFileThatCannotBeWritten(t *testing.T) {
	t.Parallel()

	const full = "/dev/full"

	system := gnuTar(t)

	if _, err := os.Stat(full); err != nil {
		t.Skipf("no device that is full here: %v", err)
	}

	dir := unwritten(t, 64<<10)

	theirStatus, _, theirs := gnuWith(t, system, "", "-cf", full, "-C", dir, "big")

	want := "tar: " + full + ": Cannot write: No space left on device\ntar: Error is not recoverable: exiting now\n"

	status, _, ours := run(t, nil, "-cf", full, "-C", dir, "big")
	if status != theirStatus || ours != theirs || ours != want {
		t.Errorf("exit %d, %q; GNU tar exits %d, %q; want %q", status, ours, theirStatus, theirs, want)
	}
}

// TestContractInteropFileThatCannotBeRead: a file whose reading fails is
// its own error, as GNU tar tells it: the entry is in the archive at the
// size the system gave, and the run goes on. The file is an attribute of
// the loopback interface, which Linux gives a size and does not read.
func TestContractInteropFileThatCannotBeRead(t *testing.T) {
	t.Parallel()

	const unread = "/sys/class/net/lo/speed"

	system := gnuTar(t)

	info, err := os.Lstat(unread)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		t.Skipf("no file here whose reading fails: %v", err)
	}

	if _, err = os.ReadFile(unread); err == nil || errors.Is(err, os.ErrPermission) {
		t.Skipf("%s is read, or not opened: %v", unread, err)
	}

	dir := unwritten(t, 1)

	theirStatus, theirArchive, theirs := gnuWith(t, system, "", "-cf", "-", unread, "-C", dir, "big")
	status, archive, ours := run(t, nil, "-cf", "-", unread, "-C", dir, "big")

	want := "tar: Removing leading `/' from member names\n" +
		"tar: " + unread + ": Read error at byte 0, while reading 4096 bytes: Invalid argument\n" +
		"tar: Exiting with failure status due to previous errors\n"
	if status != theirStatus || ours != ofMembers(theirs) || ours != want {
		t.Errorf("exit %d, %q; GNU tar exits %d, %q; want %q", status, ours, theirStatus, theirs, want)
	}

	if got, theirNames := names(t, []byte(archive)), names(t, []byte(theirArchive)); !slices.Equal(got, theirNames) ||
		!slices.Equal(got, []string{unread[1:], "big"}) {
		t.Errorf("entries %q; GNU tar's %q", got, theirNames)
	}
}
