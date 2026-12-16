package tarcmd_test

import (
	"archive/tar"
	"bytes"
	"os/user"
	"path/filepath"
	"testing"
)

// owned is the owner and the group of the one entry tar -c writes with
// args: the two ids, and the two names.
type owned struct {
	uid, gid     int
	uname, gname string
}

func ownerOf(t *testing.T, archive []byte) owned {
	t.Helper()

	header, err := tar.NewReader(bytes.NewReader(archive)).Next()
	if err != nil {
		t.Fatal(err)
	}

	return owned{header.Uid, header.Gid, header.Uname, header.Gname}
}

// systemNames is the names the system has for a user's id and a group's,
// each empty when it has none.
func systemNames(id string) (uname, gname string) {
	if u, err := user.LookupId(id); err == nil {
		uname = u.Username
	}

	if g, err := user.LookupGroupId(id); err == nil {
		gname = g.Name
	}

	return uname, gname
}

// byNumber is what --owner and --group are given, with what each is to
// write: the id, and the name, which is the system's own for the id where
// none is given.
func byNumber() map[string]owned {
	root, rootGroup := systemNames("0")
	none, noGroup := systemNames("4242424")

	return map[string]owned{
		"0":        {0, 0, root, rootGroup},
		":0":       {0, 0, root, rootGroup},
		"0:0":      {0, 0, "0", "0"},
		"some:7":   {7, 7, "some", "some"},
		"4242424":  {4242424, 4242424, none, noGroup},
		":4242424": {4242424, 4242424, none, noGroup},
	}
}

// TestContractOwnerByNumberIsNamed: an owner or a group given as a number
// alone is written with the name the system has for that number, as the
// owner of a file is, and with none when the system has none. A name given
// with the number is the name written, and --numeric-owner writes none.
func TestContractOwnerByNumberIsNamed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "f"), "f", 0o644)

	for spec, want := range byNumber() {
		archive, _ := mustRun(t, nil, "-cf", "-", "--owner="+spec, "--group="+spec, "-C", dir, "f")
		if got := ownerOf(t, []byte(archive)); got != want {
			t.Errorf("--owner=%s --group=%s: %+v; want %+v", spec, spec, got, want)
		}

		want.uname, want.gname = "", ""

		archive, _ = mustRun(t, nil, "-cf", "-", "--numeric-owner", "--owner="+spec, "--group="+spec, "-C", dir, "f")
		if got := ownerOf(t, []byte(archive)); got != want {
			t.Errorf("--numeric-owner --owner=%s --group=%s: %+v; want %+v", spec, spec, got, want)
		}
	}
}

// TestContractInteropOwnerByNumber: GNU tar writes the same ids and the
// same names for the same --owner and --group.
func TestContractInteropOwnerByNumber(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "f"), "f", 0o644)

	for spec := range byNumber() {
		for _, numeric := range [][]string{nil, {"--numeric-owner"}} {
			args := append([]string{"-cf", "-", "--owner=" + spec, "--group=" + spec, "-C", dir, "f"}, numeric...)

			ours, _ := mustRun(t, nil, args...)

			status, theirs, stderr := gnuWith(t, system, "", args...)
			if status != 0 {
				t.Fatalf("GNU tar %q: exit %d, %q", args, status, stderr)
			}

			if mine, their := ownerOf(t, []byte(ours)), ownerOf(t, []byte(theirs)); mine != their {
				t.Errorf("%q: %+v; GNU tar's %+v", args, mine, their)
			}
		}
	}
}

// unknownNames is what --owner and --group take as a name the system has
// no id for: one it does not know, and what is no number for not beginning
// with a digit or not ending as one.
func unknownNames() []string {
	return []string{"no-such-name-for-sure", "+5", "-5", "12abc", ""}
}

// TestContractOwnerTheSystemDoesNotKnow: a name the system has no id for
// is the name written, and the entry keeps the id of its file. A number
// too large to be read is no name: it is refused.
func TestContractOwnerTheSystemDoesNotKnow(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "f"), "f", 0o644)

	plain, _ := mustRun(t, nil, "-cf", "-", "-C", dir, "f")
	own := ownerOf(t, []byte(plain))

	for _, name := range unknownNames() {
		want := owned{own.uid, own.gid, name, name}

		archive, _ := mustRun(t, nil, "-cf", "-", "--owner="+name, "--group="+name, "-C", dir, "f")
		if got := ownerOf(t, []byte(archive)); got != want {
			t.Errorf("--owner=%s --group=%s: %+v; want %+v", name, name, got, want)
		}
	}
}

// TestContractInteropOwnerTheSystemDoesNotKnow: GNU tar writes the same
// ids and names for the same names.
func TestContractInteropOwnerTheSystemDoesNotKnow(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "f"), "f", 0o644)

	for _, name := range unknownNames() {
		args := []string{"-cf", "-", "--owner=" + name, "--group=" + name, "-C", dir, "f"}

		ours, _ := mustRun(t, nil, args...)

		status, theirs, stderr := gnuWith(t, system, "", args...)
		if status != 0 {
			t.Fatalf("GNU tar %q: exit %d, %q", args, status, stderr)
		}

		if mine, their := ownerOf(t, []byte(ours)), ownerOf(t, []byte(theirs)); mine != their {
			t.Errorf("%q: %+v; GNU tar's %+v", args, mine, their)
		}
	}
}
