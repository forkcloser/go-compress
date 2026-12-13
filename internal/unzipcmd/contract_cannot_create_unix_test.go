//go:build unix

package unzipcmd_test

// Unix alone: what is refused here is refused by permission bits, and the
// words are the C library's.

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// refusal is one extraction that cannot create something: the entries, what
// is under the directory before the run (a name ending in "/" is a
// directory; "!" takes the directory's write permission once the rest is
// made), the options, what is said, "OUT" standing for the directory, and
// what is left there: a file's content, or "/" for a directory.
type refusal struct {
	name    string
	members []member
	before  []string
	opts    []string
	exdir   string
	status  int
	said    string
	left    map[string]string
}

// unable is how checkdir goes on to name the entry.
const unable = "\n                 unable to process "

// aDirectory is the system's reason for not unlinking a directory.
func aDirectory() string {
	if runtime.GOOS == "linux" {
		return "Is a directory"
	}

	return "Operation not permitted"
}

func refusals() []refusal {
	one := []member{{name: "inner.txt", data: "new\n"}}
	three := []member{{name: "a.txt", data: "a\n"}, one[0], {name: "z.txt", data: "z\n"}}
	deep := []member{{name: "sub/deeper/x.txt", data: "x\n"}, {name: "ok.txt", data: "ok\n"}}
	under := []member{{name: "sub/x.txt", data: "x\n"}, {name: "top.txt", data: "t\n"}}
	closed := []string{"!"}
	denied := "\n                 Permission denied"

	return []refusal{
		{
			name: "a file", members: one, before: closed, status: unzipcmd.ExitDisk,
			said: "error:  cannot create OUT/inner.txt\n        Permission denied\n",
		},
		{
			name: "a file, quiet", members: one, before: closed, opts: []string{"-q"}, status: unzipcmd.ExitDisk,
			said: "error:  cannot create OUT/inner.txt\n        Permission denied\n",
		},
		{
			name: "three files", members: three, before: closed, status: unzipcmd.ExitDisk,
			said: "error:  cannot create OUT/a.txt\n        Permission denied\n" +
				"error:  cannot create OUT/inner.txt\n        Permission denied\n" +
				"error:  cannot create OUT/z.txt\n        Permission denied\n",
		},
		{
			name: "the extraction directory", members: one, before: closed, exdir: "new", status: unzipcmd.ExitError,
			said: "checkdir:  cannot create extraction directory: OUT/new\n           Permission denied\n",
		},
		{
			name: "a parent", members: under[:1], before: closed, status: unzipcmd.ExitError,
			said: "checkdir error:  cannot create OUT/sub" + denied + unable + "sub/x.txt.\n",
		},
		{
			name: "a directory entry", members: []member{{name: "sub/"}}, before: closed, status: unzipcmd.ExitError,
			said: "checkdir error:  cannot create OUT/sub" + denied + unable + "sub/.\n",
		},
		{
			name: "a parent, then a file", members: under, before: closed, status: unzipcmd.ExitDisk,
			said: "checkdir error:  cannot create OUT/sub" + denied + unable + "sub/x.txt.\n" +
				"error:  cannot create OUT/top.txt\n        Permission denied\n",
		},
		{
			name: "a link", members: []member{{name: "lnk", link: "target"}}, before: closed, status: unzipcmd.ExitDisk,
			said: "error:  cannot create OUT/lnk\n        Permission denied\n",
		},
		{
			name: "an old file that cannot be deleted", members: one, before: []string{"inner.txt", "!"},
			opts: []string{"-o"}, status: unzipcmd.ExitDisk,
			said: "error:  cannot delete old OUT/inner.txt\n        Permission denied\n",
			left: map[string]string{"inner.txt": "old\n"},
		},
		{
			name: "an old file where a link goes", members: []member{{name: "lnk", link: "target"}},
			before: []string{"lnk", "!"}, opts: []string{"-o"}, status: unzipcmd.ExitDisk,
			said: "error:  cannot delete old OUT/lnk\n        Permission denied\n",
			left: map[string]string{"lnk": "old\n"},
		},
		{
			name: "an empty directory where a file goes, -o", members: three, before: []string{"inner.txt/"},
			opts: []string{"-o"}, status: unzipcmd.ExitDisk,
			said: "error:  cannot delete old OUT/inner.txt\n        " + aDirectory() + "\n",
			left: map[string]string{"a.txt": "a\n", "inner.txt": "/", "z.txt": "z\n"},
		},
		{
			name: "a directory that holds a file where a file goes, -o", members: three,
			before: []string{"inner.txt/", "inner.txt/kept"}, opts: []string{"-o"}, status: unzipcmd.ExitDisk,
			said: "error:  cannot delete old OUT/inner.txt\n        " + aDirectory() + "\n",
			left: map[string]string{"a.txt": "a\n", "inner.txt/kept": "old\n", "z.txt": "z\n"},
		},
		{
			name: "an empty directory where a link goes, -o", members: []member{{name: "lnk", link: "target"}},
			before: []string{"lnk/"}, opts: []string{"-o"}, status: unzipcmd.ExitDisk,
			said: "error:  cannot delete old OUT/lnk\n        " + aDirectory() + "\n",
			left: map[string]string{"lnk": "/"},
		},
		{
			name: "a file where a parent goes", members: deep, before: []string{"sub"}, status: unzipcmd.ExitError,
			said: "checkdir error:  OUT/sub exists but is not directory" + unable + "sub/deeper/x.txt.\n",
			left: map[string]string{"sub": "old\n", "ok.txt": "ok\n"},
		},
		{
			name: "a file where a parent goes, -o", members: deep, before: []string{"sub"}, opts: []string{"-o"},
			status: unzipcmd.ExitError,
			said:   "checkdir error:  OUT/sub exists but is not directory" + unable + "sub/deeper/x.txt.\n",
			left:   map[string]string{"sub": "old\n", "ok.txt": "ok\n"},
		},
		{
			name: "a file where a directory entry goes, -o", members: []member{{name: "sub/"}}, before: []string{"sub"},
			opts: []string{"-o"}, status: unzipcmd.ExitError,
			said: "checkdir error:  OUT/sub exists but is not directory" + unable + "sub/.\n",
			left: map[string]string{"sub": "old\n"},
		},
	}
}

// stage builds the case's archive and directory under a fresh one, and
// gives the command line.
func (r refusal) stage(t *testing.T) (out string, args []string) {
	t.Helper()

	base := t.TempDir()
	out = filepath.Join(base, "out")
	archive := build(t, filepath.Join(base, "a.zip"), r.members...)

	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, name := range r.before {
		if name == "!" {
			if err := os.Chmod(out, 0o555); err != nil {
				t.Fatal(err)
			}

			// For the removal of the test's directory.
			t.Cleanup(func() { _ = os.Chmod(out, 0o755) })

			continue
		}

		if strings.HasSuffix(name, "/") {
			if err := os.Mkdir(filepath.Join(out, name), 0o755); err != nil {
				t.Fatal(err)
			}

			continue
		}

		if err := os.WriteFile(filepath.Join(out, name), []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return out, append(append([]string{}, r.opts...), archive, "-d", filepath.Join(out, r.exdir))
}

// TestContractWhatCannotBeCreated: what the system refuses is said in
// Info-ZIP's words, with the system's reason under them, and ends with its
// status: 50 for an entry's own file, or the old one -o cannot delete, 2
// for a directory. What -o cannot delete is a directory too, empty or not:
// it is left as it is. The words were this command's own, the status
// always 2, a failed delete was said to be a failed creation, and the
// extraction directory was given no reason.
func TestContractWhatCannotBeCreated(t *testing.T) {
	t.Parallel()

	if os.Getuid() == 0 {
		t.Skip("the superuser is refused nothing")
	}

	for _, tc := range refusals() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			out, args := tc.stage(t)
			want := strings.ReplaceAll(tc.said, "OUT", out)

			status, _, stderr := run(t, args...)
			if status != tc.status || stderr != want {
				t.Errorf("exit %d, stderr %q\nwant %d, %q", status, stderr, tc.status, want)
			}

			for name, content := range tc.left {
				if content == "/" {
					if info, err := os.Lstat(filepath.Join(out, name)); err != nil || !info.IsDir() {
						t.Errorf("%s is no directory any more", name)
					}

					continue
				}

				if got := readFile(t, filepath.Join(out, name)); got != content {
					t.Errorf("%s holds %q, want %q", name, got, content)
				}
			}
		})
	}

	// The entry is named as Info-ZIP has it by then, its leading slash
	// gone. The end of what is said: the slash has a line of its own.
	rooted := refusal{members: []member{{name: "/sub/x.txt", data: "x\n"}}, before: []string{"!"}}
	out, args := rooted.stage(t)
	want := "checkdir error:  cannot create " + out + "/sub\n                 Permission denied" + unable + "sub/x.txt.\n"

	if status, _, stderr := run(t, args...); status != unzipcmd.ExitError || !strings.HasSuffix(stderr, want) {
		t.Errorf("an entry named from the root: exit %d, stderr %q, want it to end %q", status, stderr, want)
	}
}

// checkdirPath is the path in a line of checkdir's: Apple's build gives it
// whole and resolved, where Info-ZIP's source gives it as it built it.
var checkdirPath = regexp.MustCompile(`(?m)^(checkdir error: {2}(?:cannot create )?)\S*/`)

// TestContractWhatCannotBeCreatedAsInfoZIP: the same runs end with
// Info-ZIP's status and standard error, the directory in a line of
// checkdir's set aside.
func TestContractWhatCannotBeCreatedAsInfoZIP(t *testing.T) {
	t.Parallel()

	if os.Getuid() == 0 {
		t.Skip("the superuser is refused nothing")
	}

	for _, tc := range refusals() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			theirOut, theirArgs := tc.stage(t)
			wantStatus, _, wantStderr := theirs(t, theirArgs...)

			out, args := tc.stage(t)
			status, _, stderr := run(t, args...)

			// Each names its own directory.
			said := checkdirPath.ReplaceAllString(strings.ReplaceAll(stderr, out, "OUT"), "$1")
			want := checkdirPath.ReplaceAllString(strings.ReplaceAll(wantStderr, theirOut, "OUT"), "$1")

			if status != wantStatus || said != want {
				t.Errorf("exit %d, stderr %q\nInfo-ZIP: exit %d, stderr %q", status, said, wantStatus, want)
			}
		})
	}
}
