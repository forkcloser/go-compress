package tarcmd_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// behindLink is a tree where "l/.." is not the directory l is in: l is a
// symbolic link to real/sub, so l/.. is real, and real/inner has no
// namesake beside l.
func behindLink(t *testing.T) string {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("there a path's \"..\" is resolved by its spelling, by the system itself")
	}

	dir := t.TempDir()

	for _, sub := range []string{"real/sub", "real/inner"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(sub)), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	writeFile(t, filepath.Join(dir, "real", "inner", "f"), "found", 0o644)

	if err := os.Symlink(filepath.Join("real", "sub"), filepath.Join(dir, "l")); err != nil {
		t.Fatal(err)
	}

	return dir
}

// TestContractMemberThroughALinkAndDotDot: a member is the file the system
// finds under its name from -C's directory. A ".." after a symbolic link is
// the parent of the link's target, not of the link: -C and the name reach
// the system as they were given, never shortened by their spelling first.
// The entries are named by what follows the "..", and as the member was
// under -P.
func TestContractMemberThroughALinkAndDotDot(t *testing.T) {
	t.Parallel()

	dir := behindLink(t)
	// Not filepath.Join, which is the shortening under test.
	through := dir + "/l/../inner"

	for _, row := range []struct {
		name string
		args []string
		want []string
	}{
		{"the member", []string{"-C", dir, "l/../inner"}, []string{"inner/", "inner/f"}},
		{"the member, a dot first", []string{"-C", dir, "./l/../inner"}, []string{"inner/", "inner/f"}},
		{"the member, a slash last", []string{"-C", dir, "l/../inner/"}, []string{"inner/", "inner/f"}},
		{"the member, under -P", []string{"-P", "-C", dir, "l/../inner"}, []string{"l/../inner/", "l/../inner/f"}},
		{"the member, absolute", []string{"-P", through}, []string{through + "/", through + "/f"}},
		{"-C", []string{"-C", through, "f"}, []string{"f"}},
		{"-C to the link, -C ..", []string{"-C", dir + "/l", "-C", "..", "inner"}, []string{"inner/", "inner/f"}},
		{"-C, then -C through the link", []string{"-C", dir, "-C", "l/..", "inner"}, []string{"inner/", "inner/f"}},
		{"-C, then -C to the link's target's sibling", []string{"-C", dir, "-C", "l/../inner", "f"}, []string{"f"}},
	} {
		status, stdout, stderr := run(t, nil, append([]string{"-cf", "-"}, row.args...)...)
		if status != tarcmd.ExitOK {
			t.Errorf("%s: exit %d, %q", row.name, status, stderr)

			continue
		}

		if got := names(t, []byte(stdout)); !slices.Equal(got, row.want) {
			t.Errorf("%s: entries %q; want %q", row.name, got, row.want)
		}
	}
}

// TestContractExtractionThroughALinkAndDotDot: extraction lands in the
// directory the system finds under -C's name, with and without -P.
func TestContractExtractionThroughALinkAndDotDot(t *testing.T) {
	t.Parallel()

	source := t.TempDir()
	writeFile(t, filepath.Join(source, "x"), "extracted", 0o644)

	archive, _ := mustRun(t, nil, "-cf", "-", "-C", source, "x")

	for name, args := range map[string][]string{
		"-C":                        {"-C", "/l/.."},
		"-C, then -C":               {"-C", "", "-C", "l/.."},
		"-C to the link, -C ..":     {"-C", "/l", "-C", ".."},
		"-P, -C":                    {"-P", "-C", "/l/.."},
		"-P, -C, then -C":           {"-P", "-C", "", "-C", "l/.."},
		"-P, -C to the link, -C ..": {"-P", "-C", "/l", "-C", ".."},
	} {
		dir := behindLink(t)

		for i, arg := range args {
			if i > 0 && args[i-1] == "-C" && (arg == "" || arg[0] == '/') {
				args[i] = dir + arg
			}
		}

		status, _, stderr := run(t, []byte(archive), append([]string{"-xf", "-"}, args...)...)
		if status != tarcmd.ExitOK {
			t.Errorf("%s: exit %d, %q", name, status, stderr)

			continue
		}

		if _, err := os.Lstat(filepath.Join(dir, "x")); err == nil {
			t.Errorf("%s: extracted beside the link", name)
		}

		if got, err := os.ReadFile(filepath.Join(dir, "real", "x")); err != nil || string(got) != "extracted" {
			t.Errorf("%s: %q, %v beside the link's target; want the member there", name, got, err)
		}
	}
}

// TestContractExtractionThroughARelativeLinkAndDotDot: the same from the
// working directory, where -P has -C's name to make absolute.
func TestContractExtractionThroughARelativeLinkAndDotDot(t *testing.T) {
	source := t.TempDir()
	writeFile(t, filepath.Join(source, "x"), "extracted", 0o644)

	archive, _ := mustRun(t, nil, "-cf", "-", "-C", source, "x")

	dir := behindLink(t)
	t.Chdir(dir)

	for _, flags := range []string{"-xf", "-xPf"} {
		mustRun(t, []byte(archive), flags, "-", "-C", "l/..")

		if _, err := os.Lstat(filepath.Join(dir, "x")); err == nil {
			t.Errorf("%s: extracted beside the link", flags)
		}

		extracted := filepath.Join(dir, "real", "x")
		if got, err := os.ReadFile(extracted); err != nil || string(got) != "extracted" {
			t.Errorf("%s: %q, %v beside the link's target; want the member there", flags, got, err)
		}

		// The next row must put it there itself.
		_ = os.Remove(extracted)
	}
}

// TestContractExtractionIntoAMissingDirectory: -C names a directory that is
// there, with and without -P. A missing one is an error that names it as it
// was given, and it stays missing.
func TestContractExtractionIntoAMissingDirectory(t *testing.T) {
	source := t.TempDir()
	writeFile(t, filepath.Join(source, "x"), "extracted", 0o644)

	archive, _ := mustRun(t, nil, "-cf", "-", "-C", source, "x")

	t.Chdir(t.TempDir())

	for _, missing := range []string{"missing", filepath.Join(t.TempDir(), "missing")} {
		for _, flags := range []string{"-xf", "-xPf"} {
			status, _, stderr := run(t, []byte(archive), flags, "-", "-C", missing)
			if status != tarcmd.ExitError || !strings.HasPrefix(stderr, "tar: "+missing+": Cannot open") {
				t.Errorf("%s -C %s: exit %d, %q; want it refused by its name", flags, missing, status, stderr)
			}

			if _, err := os.Lstat(missing); err == nil {
				t.Errorf("%s -C %s: the directory was made", flags, missing)
			}
		}
	}
}

// TestContractDirectoryThatNeedsNoSeparator: a member is found under a -C
// whose name a separator would turn into another path: a root, and on
// Windows a drive alone, which names that drive's current directory.
func TestContractDirectoryThatNeedsNoSeparator(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "x"), "found", 0o644)
	t.Chdir(dir)

	volume := filepath.VolumeName(dir)
	fromRoot := strings.TrimLeft(dir[len(volume):], `\/`)

	rows := map[string][]string{
		string(filepath.Separator): {fromRoot + string(filepath.Separator) + "x", filepath.ToSlash(fromRoot) + "/x"},
	}
	if strings.HasSuffix(volume, ":") {
		rows[volume] = []string{"x", "x"}
	}

	for directory, row := range rows {
		status, stdout, stderr := run(t, nil, "-cf", "-", "-C", directory, row[0])
		if status != tarcmd.ExitOK {
			t.Errorf("-C %s %s: exit %d, %q", directory, row[0], status, stderr)

			continue
		}

		if got := names(t, []byte(stdout)); !slices.Equal(got, []string{row[1]}) {
			t.Errorf("-C %s %s: entries %q; want %q", directory, row[0], got, row[1])
		}
	}
}
