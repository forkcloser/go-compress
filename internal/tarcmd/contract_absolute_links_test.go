package tarcmd_test

import (
	"archive/tar"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// behindAbsoluteLink is a tree whose abs is a symbolic link, by its absolute
// path, to deep/real: the link is in the tree's top, its target is not.
func behindAbsoluteLink(t *testing.T) string {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("a symbolic link needs a privilege there")
	}

	// The tree's own path with no link in it, so that the one under test
	// is the only one.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(dir, "deep", "real")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, filepath.Join(dir, "abs")); err != nil {
		t.Fatal(err)
	}

	return dir
}

func file(name string) *tar.Header {
	return &tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644}
}

// wantFile is a regular file at the path under dir, holding content.
func wantFile(t *testing.T, row, dir, path, content string) {
	t.Helper()

	full := filepath.Join(dir, filepath.FromSlash(path))

	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() {
		t.Errorf("%s: %s: %v, %v; want a regular file", row, path, info, err)

		return
	}

	if got := readFile(t, full); got != content {
		t.Errorf("%s: %s holds %q; want %q", row, path, got, content)
	}
}

// TestContractAbsoluteNamesThroughAnAbsoluteLink: under -P a member is
// written where the system finds its name, through any symbolic link on the
// way, one that names its target from the root included. The link stays.
func TestContractAbsoluteNamesThroughAnAbsoluteLink(t *testing.T) {
	t.Parallel()

	for _, row := range []struct {
		name    string
		headers func(dir string) []*tar.Header
		want    map[string]string
	}{
		{
			"a relative member",
			func(string) []*tar.Header { return []*tar.Header{file("abs/y")} },
			map[string]string{"deep/real/y": "abs/y"},
		},
		{
			"an absolute member",
			func(dir string) []*tar.Header { return []*tar.Header{file(dir + "/abs/y")} },
			map[string]string{"deep/real/y": "/abs/y"},
		},
		{
			"directories that are not there yet",
			func(string) []*tar.Header { return []*tar.Header{file("abs/new/deeper/y")} },
			map[string]string{"deep/real/new/deeper/y": "abs/new/deeper/y"},
		},
		{
			"the link as a directory member, and a file in it",
			func(string) []*tar.Header {
				return []*tar.Header{{Name: "abs/", Typeflag: tar.TypeDir, Mode: 0o755}, file("abs/z")}
			},
			map[string]string{"deep/real/z": "abs/z"},
		},
		{
			"a directory under the link, and a file in it",
			func(string) []*tar.Header {
				return []*tar.Header{{Name: "abs/sub/", Typeflag: tar.TypeDir, Mode: 0o755}, file("abs/sub/f")}
			},
			map[string]string{"deep/real/sub/f": "abs/sub/f"},
		},
		{
			"a hard link to a member behind the link",
			func(string) []*tar.Header {
				return []*tar.Header{file("abs/y"), {Name: "abs/h", Typeflag: tar.TypeLink, Linkname: "abs/y"}}
			},
			map[string]string{"deep/real/y": "abs/y", "deep/real/h": "abs/y"},
		},
		{
			"a symbolic link behind the link, and a file through both",
			func(string) []*tar.Header {
				return []*tar.Header{
					{Name: "abs/sub/", Typeflag: tar.TypeDir, Mode: 0o755},
					{Name: "abs/s", Typeflag: tar.TypeSymlink, Linkname: "sub"},
					file("abs/s/f"),
				}
			},
			map[string]string{"deep/real/sub/f": "abs/s/f"},
		},
		{
			"a link made where the last member's directory passed",
			func(dir string) []*tar.Header {
				return []*tar.Header{
					file("new/../a"),
					{Name: "new/../new", Typeflag: tar.TypeSymlink, Linkname: dir + "/deep/real"},
					file("new/../y"),
				}
			},
			map[string]string{"a": "new/../a", "deep/y": "new/../y"},
		},
		{
			"one more name for a link, where the last member's directory passed",
			func(dir string) []*tar.Header {
				return []*tar.Header{
					{Name: "s", Typeflag: tar.TypeSymlink, Linkname: dir + "/deep/real"},
					file("new/../a"),
					{Name: "new/../new", Typeflag: tar.TypeLink, Linkname: "new/../s"},
					file("new/../y"),
				}
			},
			map[string]string{"a": "new/../a", "deep/y": "new/../y"},
		},
		{
			"a member above the link's target",
			func(string) []*tar.Header { return []*tar.Header{file("abs/../up")} },
			map[string]string{"deep/up": "abs/../up"},
		},
		{
			"a member above a directory that is not there yet",
			func(string) []*tar.Header { return []*tar.Header{file("abs/new/../../up")} },
			map[string]string{"deep/up": "abs/new/../../up"},
		},
		{
			"a directory member that ends above the link's target",
			func(string) []*tar.Header {
				return []*tar.Header{{Name: "abs/..", Typeflag: tar.TypeDir, Mode: 0o755}, file("abs/../in")}
			},
			map[string]string{"deep/in": "abs/../in"},
		},
	} {
		dir := behindAbsoluteLink(t)

		status, _, stderr := run(t, crafted(t, row.headers(dir)...), "-xPf", "-", "-C", dir)
		if status != tarcmd.ExitOK {
			t.Errorf("%s: exit %d, %q", row.name, status, stderr)

			continue
		}

		for path, content := range row.want {
			if content[0] == '/' {
				content = dir + content
			}

			wantFile(t, row.name, dir, path, content)
		}

		if info, err := os.Lstat(filepath.Join(dir, "abs")); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%s: abs is %v, %v; want the link it was", row.name, info, err)
		}
	}
}

// TestContractAbsoluteNamesAndTheEntrysOwnLink: the link at an entry's own
// name is not followed. A file there replaces it, and a hard link to a
// link is one more name for the link.
func TestContractAbsoluteNamesAndTheEntrysOwnLink(t *testing.T) {
	t.Parallel()

	dir := behindAbsoluteLink(t)

	mustRun(t, crafted(t,
		&tar.Header{Name: "abs/s", Typeflag: tar.TypeSymlink, Linkname: "y"},
		file("abs/y"),
		&tar.Header{Name: "abs/h", Typeflag: tar.TypeLink, Linkname: "abs/s"},
		file("abs"),
	), "-xPf", "-", "-C", dir)

	wantFile(t, "a file over the link", dir, "abs", "abs")
	wantFile(t, "a file behind the link", dir, "deep/real/y", "abs/y")

	for _, name := range []string{"s", "h"} {
		if target, err := os.Readlink(filepath.Join(dir, "deep", "real", name)); err != nil || target != "y" {
			t.Errorf("%s leads to %q, %v; want a link to y", name, target, err)
		}
	}
}

// TestContractAbsoluteNamesThroughLinksToLinks: under -P a link that leads
// to a link is followed to the end, each target read from where its link
// is, with its ".." and from the root when it says so. One that leads
// nowhere, or back to itself, is not followed: the member is reported, the
// run goes on, and nothing is made where the target would have been.
func TestContractAbsoluteNamesThroughLinksToLinks(t *testing.T) {
	t.Parallel()

	dir := behindAbsoluteLink(t)

	for name, target := range map[string]string{
		"first":  "second",
		"second": "deep/real",
		"toabs":  filepath.Join(dir, "abs"),
		// Spelled, not joined: the ".." after a link is the point.
		"deep/back": "../toabs/../real",
		"gone":      "nowhere/dir",
		"loop":      "loop",
		"ping":      "pong",
		"pong":      "ping",
	} {
		if err := os.Symlink(target, filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}

	followed := map[string]string{
		"first/one":     "deep/real/one",
		"toabs/two":     "deep/real/two",
		"deep/back/tre": "deep/real/tre",
	}
	refused := []string{"gone/y", "loop/y", "ping/y"}

	headers := []*tar.Header{}
	for _, name := range refused {
		headers = append(headers, file(name))
	}

	for name := range followed {
		headers = append(headers, file(name))
	}

	status, _, stderr := run(t, crafted(t, headers...), "-xPf", "-", "-C", dir)
	if status != tarcmd.ExitError {
		t.Errorf("exit %d, %q; want 2", status, stderr)
	}

	for name, path := range followed {
		wantFile(t, name, dir, path, name)
	}

	for _, name := range refused {
		if !strings.Contains(stderr, "tar: "+name+": ") {
			t.Errorf("standard error %q does not name %s", stderr, name)
		}
	}

	if _, err := os.Lstat(filepath.Join(dir, "nowhere")); err == nil {
		t.Error("the target of a link that led nowhere was made")
	}
}

// TestContractAbsoluteLinkWithoutAbsoluteNames: without -P nothing is
// written through a link that leaves -C's directory.
func TestContractAbsoluteLinkWithoutAbsoluteNames(t *testing.T) {
	t.Parallel()

	dir := behindAbsoluteLink(t)

	status, _, stderr := run(t, crafted(t, file("abs/y")), "-xf", "-", "-C", dir)
	if status != tarcmd.ExitError {
		t.Errorf("exit %d, %q; want the member refused", status, stderr)
	}

	if left, err := os.ReadDir(filepath.Join(dir, "deep", "real")); err != nil || len(left) != 0 {
		t.Errorf("the link's target holds %v, %v; want nothing", left, err)
	}
}

// TestContractAbsoluteNamesFromALinkedWorkingDirectory: under -P a relative
// name, a "..", and a relative -C start from the directory the process is
// in, whatever name it was reached by: the parent of a working directory
// entered through a link is its target's.
func TestContractAbsoluteNamesFromALinkedWorkingDirectory(t *testing.T) {
	dir := behindAbsoluteLink(t)
	t.Chdir(filepath.Join(dir, "abs"))

	for _, row := range []struct {
		name string
		args []string
		want string
	}{
		{"a member", nil, "deep/real/m"},
		{"a member, -C ..", []string{"-C", ".."}, "deep/m"},
		{"a member, -C ../real", []string{"-C", "../real"}, "deep/real/m"},
		{"a member, --strip-components and a ..", []string{"--strip-components=1", "-C", "../real/.."}, "deep/m"},
	} {
		member := "m"
		if row.name == "a member, --strip-components and a .." {
			member = "dropped/m"
		}

		status, _, stderr := run(t, crafted(t, file(member)), append([]string{"-xPf", "-"}, row.args...)...)
		if status != tarcmd.ExitOK {
			t.Errorf("%s: exit %d, %q", row.name, status, stderr)

			continue
		}

		wantFile(t, row.name, dir, row.want, member)

		// The next row must put its own there.
		_ = os.Remove(filepath.Join(dir, filepath.FromSlash(row.want)))
	}

	// A ".." in a member's name is from the same directory.
	if status, _, stderr := run(t, crafted(t, file("../up")), "-xPf", "-"); status != tarcmd.ExitOK {
		t.Errorf("a member above: exit %d, %q", status, stderr)
	}

	wantFile(t, "a member above", dir, "deep/up", "../up")
}

// TestContractAbsoluteNamesBackThroughALinkAndDotDot: what -P archived
// through a link and a ".." goes back where it was read, in a tree of the
// same shape: the name is the system's to resolve both ways.
func TestContractAbsoluteNamesBackThroughALinkAndDotDot(t *testing.T) {
	t.Parallel()

	source := behindLink(t)
	archive, _ := mustRun(t, nil, "-cPf", "-", "-C", source, "l/../inner")

	dir := behindLink(t)
	if err := os.Remove(filepath.Join(dir, "real", "inner", "f")); err != nil {
		t.Fatal(err)
	}

	mustRun(t, []byte(archive), "-xPf", "-", "-C", dir)

	wantFile(t, "back", dir, "real/inner/f", "found")

	if _, err := os.Lstat(filepath.Join(dir, "inner")); err == nil {
		t.Error("extracted beside the link, where the name's spelling leads")
	}
}

// TestContractAbsoluteNamesUnderADirectoryFromADrive: -C may name its
// directory from the root of the working directory's drive, or from a
// drive's own working directory. Both are Windows forms, and the first a
// plain absolute path elsewhere.
func TestContractAbsoluteNamesUnderADirectoryFromADrive(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	volume := filepath.VolumeName(dir)

	forms := []string{dir[len(volume):]}
	if strings.HasSuffix(volume, ":") {
		forms = append(forms, volume+".")
	}

	for _, form := range forms {
		status, _, stderr := run(t, crafted(t, file("m")), "-xPf", "-", "-C", form)
		if status != tarcmd.ExitOK {
			t.Errorf("-C %s: exit %d, %q", form, status, stderr)

			continue
		}

		wantFile(t, "-C "+form, dir, "m", "m")

		// The next form must put its own there.
		_ = os.Remove(filepath.Join(dir, "m"))
	}
}
