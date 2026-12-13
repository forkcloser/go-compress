package tarcmd_test

import (
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// TestContractCreateNamesFilesAsGiven: what tar -c says of a file names it
// as the command line did, the member or a file under it: with the leading
// slash its member name loses, and without the slashes it ended with.
func TestContractCreateNamesFilesAsGiven(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	tree := filepath.Join(root, "tree")

	if err := os.Mkdir(tree, 0o755); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(tree, "plain"), "plain", 0o644)
	writeFile(t, filepath.Join(tree, "b-é"), "no ustar name", 0o644)

	archive := filepath.Join(tree, "a.tar")
	given := filepath.ToSlash(root)

	status, _, stderr := run(t, nil, "--format=ustar", "-cf", archive, tree+"/", filepath.Join(root, "missing")+"/")
	if status != tarcmd.ExitError {
		t.Errorf("exit %d, %q; want %d", status, stderr, tarcmd.ExitError)
	}

	for _, want := range []string{
		"tar: " + given + "/tree/a.tar: archive cannot contain itself; not dumped\n",
		"tar: " + given + "/tree/b-é: ",
		"tar: " + given + "/missing: Cannot stat: ",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr %q lacks %q", stderr, want)
		}
	}

	// The names in the archive are the member names all the same.
	member := strings.TrimLeft(given, "/") + "/tree/"

	listed, _ := mustRun(t, nil, "-tf", archive)
	if want := member + "\n" + member + "plain\n"; listed != want {
		t.Errorf("the archive lists %q; want %q", listed, want)
	}

	// And --exclude matches the name given, the member's as an entry's.
	for pattern, want := range map[string][]string{given + "/tree": nil, given + "/tree/plain": {member}} {
		stdout, _ := mustRun(t, nil, "-cf", "-", "--exclude="+pattern, "--exclude=a.tar", "--exclude=b-*", tree)
		if got := names(t, []byte(stdout)); !slices.Equal(got, want) {
			t.Errorf("--exclude=%s leaves %q; want %q", pattern, got, want)
		}
	}
}

// TestContractCreateNamesUnreadableFilesAsGiven: the same of a file and a
// directory that cannot be opened, and of a socket.
func TestContractCreateNamesUnreadableFilesAsGiven(t *testing.T) {
	t.Parallel()

	if os.Getuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("no mode keeps the superuser out, and Windows has neither these modes nor a socket's file")
	}

	root, err := os.MkdirTemp("", "given") //nolint:usetesting // a socket's path is short, t.TempDir's may not be
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(root) })

	writeFile(t, filepath.Join(root, "locked"), "locked", 0o000)

	if err = os.Mkdir(filepath.Join(root, "shut"), 0o000); err != nil {
		t.Fatal(err)
	}

	var config net.ListenConfig

	listener, err := config.Listen(t.Context(), "unix", filepath.Join(root, "socket"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = listener.Close() })

	status, _, stderr := run(t, nil, "-cf", "-", "--sort=name", root)

	want := "tar: Removing leading `/' from member names\n" +
		"tar: " + root + "/locked: Cannot open: Permission denied\n" +
		"tar: " + root + "/shut: Cannot open: Permission denied\n" +
		"tar: " + root + "/socket: socket ignored\n" +
		"tar: Exiting with failure status due to previous errors\n"
	if status != tarcmd.ExitError || stderr != want {
		t.Errorf("exit %d, %q; want %d, %q", status, stderr, tarcmd.ExitError, want)
	}
}

// TestContractCreateNamesChangedFilesAsGiven: the same of a file and a
// directory that changed while they were read.
func TestContractCreateNamesChangedFilesAsGiven(t *testing.T) {
	t.Parallel()

	for name, said := range map[string]string{
		"the file shrank": "/tree/big: File shrank by 0 bytes; padding with zeros\n",
		"the file grew":   "/tree/big: file changed as we read it\n",
		"a name came":     "/tree: file changed as we read it\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root := changing(t)
			tree := filepath.Join(root, "tree")
			read, write := io.Pipe()

			var diag bytes.Buffer

			status := make(chan int, 1)

			go func() {
				status <- tarcmd.Run([]string{"-cf", "-", "--sort=name", tree}, nil, write, &diag, "test")

				_ = write.Close()
			}()

			into(t, read, func() error { return changes()[name](tree) })

			got := digits.ReplaceAllString(diag.String(), "N")
			want := digits.ReplaceAllString("tar: "+filepath.ToSlash(root)+said, "N")

			if exit := <-status; exit != tarcmd.ExitChanged || !strings.HasSuffix(got, want) {
				t.Errorf("exit %d, %q; want %d, and %q last", exit, got, tarcmd.ExitChanged, want)
			}
		})
	}
}
