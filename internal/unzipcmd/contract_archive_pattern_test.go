package unzipcmd_test

// The archive's name as a pattern: the archives it stands for, the run on
// each, and what is said of them all at the end.

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// stock writes into dir an archive under each name, of one member that is
// the name with ".txt" and holds the name: no two of them hold the same.
func stock(t *testing.T, dir string, names ...string) {
	t.Helper()

	zone := time.Local //nolint:gosmopolitan // the DOS fields are local time
	when := time.Date(2024, time.May, 6, 7, 8, 10, 0, zone)

	for _, name := range names {
		build(t, filepath.Join(dir, name), member{name: name + ".txt", data: name + "\n", dosOnly: true, when: when})
	}
}

// inOrder is the names of dir among those given, in the order the system
// gives its entries, which is the order a pattern's archives are worked in.
func inOrder(t *testing.T, dir string, names ...string) []string {
	t.Helper()

	file, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = file.Close() }()

	entries, err := file.Readdirnames(-1)
	if err != nil {
		t.Fatal(err)
	}

	return slices.DeleteFunc(entries, func(entry string) bool { return !slices.Contains(names, entry) })
}

// closing is the last lines of a run on a pattern: an empty line, then the
// counts.
func closing(lines ...string) string {
	return "\n" + strings.Join(lines, "\n") + "\n"
}

// nothingAt is the line that closes a lookup when no name tried is a file
// that opens: the name given, with ".zip", and the last name tried.
func nothingAt(given, last string) string {
	return "unzip:  cannot find or open " + given + ", " + given + ".zip or " + last + ".\n"
}

// bare is a pattern for a name that has no ".": where the backslash
// separates, such a name is matched as if it ended with one.
func bare(pattern string) string {
	if runtime.GOOS == "windows" {
		return pattern + "."
	}

	return pattern
}

// TestContractAPatternIsWorkedOnArchiveByArchive: an archive's name with a
// "*" or a "?" in its last element stands for the files of its directory
// that it matches, and the run works on each as it does on one named
// alone, in the directory's order, with an empty line after each but the
// last unless quiet, and Info-ZIP's count of them to close: on standard
// error, on standard output under -t, and not at all under -p.
func TestContractAPatternIsWorkedOnArchiveByArchive(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	out := filepath.Join(dir, "out")

	stock(t, dir, "a1.zip", "a2.zip", "b1.zip")

	found := inOrder(t, dir, "a1.zip", "a2.zip")
	counted := closing("2 archives were successfully processed.")

	for _, tc := range []struct {
		options []string
		rest    []string
		between string
		stdout  string
		stderr  string
	}{
		{[]string{"-l"}, nil, "\n", "", counted},
		{[]string{"-lq"}, nil, "", "", counted},
		{[]string{"-t"}, nil, "\n", counted, ""},
		{[]string{"-tq"}, nil, "", counted, ""},
		{[]string{"-p"}, nil, "", "", ""},
		{[]string{"-o"}, []string{"-d", out}, "\n", "", counted},
		{[]string{"-oq"}, []string{"-d", out}, "", "", counted},
	} {
		line := func(name string) []string {
			return slices.Concat(tc.options, []string{filepath.Join(dir, name)}, tc.rest)
		}

		alone := make([]string, 0, len(found))
		for _, name := range found {
			alone = append(alone, mustRun(t, line(name)...))
		}

		status, stdout, stderr := run(t, line("a?.zip")...)
		if want := strings.Join(alone, tc.between) + tc.stdout; status != unzipcmd.ExitOK || stdout != want ||
			stderr != tc.stderr {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nwant exit 0\nstdout %q\nstderr %q",
				tc.options, status, stdout, stderr, want, tc.stderr)
		}
	}

	for _, name := range found {
		if got := readFile(t, filepath.Join(out, name+".txt")); got != name+"\n" {
			t.Errorf("%s extracted its member as %q", name, got)
		}
	}
}

// TestContractOneArchiveFoundIsWorkedOnAlone: a pattern that one archive
// matches is a run on that archive and nothing more, with no count.
func TestContractOneArchiveFoundIsWorkedOnAlone(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	stock(t, dir, "a1.zip", "a2.zip", "lit[1].zip")

	for pattern, name := range map[string]string{"a1*": "a1.zip", "*2.zip": "a2.zip", "lit[1].zip": "lit[1].zip"} {
		want := mustRun(t, "-l", filepath.Join(dir, name))

		status, stdout, stderr := run(t, "-l", filepath.Join(dir, pattern))
		if status != unzipcmd.ExitOK || stdout != want || stderr != "" {
			t.Errorf(
				"unzip -l %s: exit %d\nstdout %q\nstderr %q\nwant exit 0\nstdout %q",
				pattern,
				status,
				stdout,
				stderr,
				want,
			)
		}
	}
}

// TestContractWhatAPatternFindsIsCounted: the run on a pattern ends with
// the highest status of its archives, 9 for a file that holds none, and
// counts each name by how it ended: worked on without a word against it,
// with a warning, with an error, a file that holds no archive, a
// directory. A file that holds no archive is announced and said to hold
// none, and no empty line follows it. A directory is passed over, counted,
// and changes no status: the empty line that follows an archive comes
// before a directory as before another archive. One archive, sound, beside
// nothing but directories is counted with no empty line before. Several
// names of which none is an archive are not looked for again: they are
// counted, "No zipfiles found." closes, and the status is 0 when they are
// all directories.
func TestContractWhatAPatternFindsIsCounted(t *testing.T) {
	t.Parallel()

	t.Run("no archive among several", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		under := func(name string) string { return filepath.Join(dir, name) }

		plant(t, under("h1.zip"))
		plant(t, under("h2.zip"))

		for _, name := range []string{"d1.zip", "d2.zip"} {
			if err := os.Mkdir(under(name), 0o700); err != nil {
				t.Fatal(err)
			}
		}

		announced := func(names ...string) string {
			var out strings.Builder

			for _, name := range inOrder(t, dir, names...) {
				out.WriteString("Archive:  " + under(name) + "\n")
			}

			return out.String()
		}

		for _, tc := range []struct {
			pattern string
			status  int
			stdout  string
			stderr  string
		}{
			{
				"h?.zip", unzipcmd.ExitArchive, announced("h1.zip", "h2.zip"),
				noArchiveIn + noArchiveIn + closing("2 files had no zipfile directory.", "No zipfiles found."),
			},
			{"d?.zip", unzipcmd.ExitOK, "", closing(`2 "zipfiles" were directories.`, "No zipfiles found.")},
			{
				"?1.zip", unzipcmd.ExitArchive, announced("h1.zip"),
				noArchiveIn + closing("1 file had no zipfile directory.", `1 "zipfile" was a directory.`, "No zipfiles found."),
			},
		} {
			status, stdout, stderr := run(t, "-l", under(tc.pattern))
			if status != tc.status || stdout != tc.stdout || stderr != tc.stderr {
				t.Errorf("unzip -l %s: exit %d\nstdout %q\nstderr %q\nwant exit %d\nstdout %q\nstderr %q",
					tc.pattern, status, stdout, stderr, tc.status, tc.stdout, tc.stderr)
			}
		}
	})

	t.Run("a file that holds no archive", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		stock(t, dir, "x1.zip", "x2.zip")
		plant(t, filepath.Join(dir, "x3.zip"))

		var want strings.Builder

		parted := false

		for _, name := range inOrder(t, dir, "x1.zip", "x2.zip", "x3.zip") {
			if parted {
				want.WriteString("\n")
			}

			if parted = name != "x3.zip"; parted {
				want.WriteString(mustRun(t, "-l", filepath.Join(dir, name)))
			} else {
				want.WriteString("Archive:  " + filepath.Join(dir, name) + "\n")
			}
		}

		status, stdout, stderr := run(t, "-l", filepath.Join(dir, "x*.zip"))
		if wantErr := noArchiveIn + closing("2 archives were successfully processed.",
			"1 file had no zipfile directory."); status != unzipcmd.ExitArchive || stdout != want.String() ||
			stderr != wantErr {
			t.Errorf("exit %d\nstdout %q\nstderr %q\nwant exit 9\nstdout %q\nstderr %q",
				status, stdout, stderr, want.String(), wantErr)
		}
	})

	t.Run("directories", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		stock(t, dir, "x1.zip")

		for count, want := range []string{
			"1 archive was successfully processed.\n1 \"zipfile\" was a directory.\n",
			"1 archive was successfully processed.\n2 \"zipfiles\" were directories.\n",
		} {
			if err := os.Mkdir(filepath.Join(dir, "x"+string(rune('2'+count))+".zip"), 0o700); err != nil {
				t.Fatal(err)
			}

			alone := mustRun(t, "-l", filepath.Join(dir, "x1.zip"))
			if found := inOrder(t, dir, "x1.zip", "x2.zip", "x3.zip"); found[len(found)-1] != "x1.zip" {
				alone += "\n"
			}

			status, stdout, stderr := run(t, "-l", filepath.Join(dir, "x*.zip"))
			if status != unzipcmd.ExitOK || stdout != alone || stderr != want {
				t.Errorf("%d: exit %d\nstdout %q\nstderr %q\nwant exit 0\nstdout %q\nstderr %q",
					count+1, status, stdout, stderr, alone, want)
			}
		}
	})

	t.Run("an error", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		stock(t, dir, "x1.zip", "x2.zip")

		// A member one archive has and the other has not: 11 for that one.
		status, _, stderr := run(t, "-p", "-q", filepath.Join(dir, "x?.zip"), "x1.zip.txt")
		if status != unzipcmd.ExitNoMatch || stderr != "caution: filename not matched:  x1.zip.txt\n" {
			t.Errorf("under -p: exit %d, stderr %q", status, stderr)
		}

		status, _, stderr = run(t, "-t", "-q", filepath.Join(dir, "x?.zip"), "nowhere")
		if status != unzipcmd.ExitNoMatch || stderr != "" {
			t.Errorf("under -t: exit %d, stderr %q", status, stderr)
		}

		status, stdout, stderr := run(
			t,
			"-o",
			"-q",
			filepath.Join(dir, "x?.zip"),
			"x1.zip.txt",
			"-d",
			filepath.Join(dir, "out"),
		)
		if want := "caution: filename not matched:  x1.zip.txt\n" + closing("1 archive was successfully processed.",
			"1 archive had fatal errors."); status != unzipcmd.ExitNoMatch || stdout != "" || stderr != want {
			t.Errorf("exit %d\nstdout %q\nstderr %q\nwant exit 11\nstderr %q", status, stdout, stderr, want)
		}

		status, _, stderr = run(t, "-o", "-q", filepath.Join(dir, "x?.zip"), "nowhere", "-d", filepath.Join(dir, "out"))
		if want := strings.Repeat("caution: filename not matched:  nowhere\n", 2) +
			closing("2 archives had fatal errors."); status != unzipcmd.ExitNoMatch || stderr != want {
			t.Errorf("exit %d\nstderr %q\nwant exit 11\nstderr %q", status, stderr, want)
		}
	})

	t.Run("a warning", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		out := filepath.Join(dir, "out")

		stock(t, dir, "x1.zip", "x2.zip")
		mustRun(t, "-q", filepath.Join(dir, "x1.zip"), "-d", out)

		// What x1.zip holds is there, and nothing says to replace it.
		status, _, stderr := run(t, "-q", filepath.Join(dir, "x?.zip"), "-d", out)
		if want := closing("1 archive was successfully processed.",
			"1 archive had warnings but no fatal errors."); status != unzipcmd.ExitWarning ||
			!strings.HasSuffix(stderr, want) {
			t.Errorf("exit %d\nstderr %q\nwant exit 1 and stderr to end %q", status, stderr, want)
		}
	})
}

// TestContractTheCountIsQuietWithTheRun: the count stays under one -q and
// two, with no empty line before it under two with -t, and goes under
// three, with the line that closes a lookup which found no file.
func TestContractTheCountIsQuietWithTheRun(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	under := func(name string) string { return filepath.Join(dir, name) }

	stock(t, dir, "x1.zip", "x2.zip")
	plant(t, under("x3.zip"))

	counts := "2 archives were successfully processed.\n1 file had no zipfile directory.\n"
	named := "[" + under("x3.zip") + "]\n" + noArchiveIn

	// What a listing says of the three on standard error, and a test under
	// two -q on standard output, where it names no archive that is sound.
	for option, want := range map[string]string{
		"-lq": named + "\n" + counts, "-lqq": named + "\n" + counts, "-lqqq": named, "-lqqqq": named,
		"-tqq": named + counts, "-tqqq": named,
	} {
		status, stdout, stderr := run(t, option, under("x?.zip"))

		said := stderr
		if strings.Contains(option, "t") {
			said = stdout
		}

		if status != unzipcmd.ExitArchive || said != want {
			t.Errorf("unzip %s x?.zip: exit %d, said %q; want exit 9 and %q", option, status, said, want)
		}
	}

	if status, stdout, _ := run(t, "-tq", under("x?.zip")); status != unzipcmd.ExitArchive ||
		!strings.HasSuffix(stdout, ".\n\n"+counts) {
		t.Errorf("unzip -tq x?.zip: exit %d, stdout %q; want exit 9 and the count after an empty line", status, stdout)
	}

	for option, want := range map[string]string{
		"-l": nothingAt(under("nowhere"), under("nowhere.ZIP")), "-lqq": nothingAt(under("nowhere"), under("nowhere.ZIP")),
		"-lqqq": "", "-qqq": "",
	} {
		if status, stdout, stderr := run(t, option, under("nowhere")); status != unzipcmd.ExitArchive || stdout != "" ||
			stderr != want {
			t.Errorf(
				"unzip %s nowhere: exit %d, stdout %q, stderr %q; want exit 9 and stderr %q",
				option,
				status,
				stdout,
				stderr,
				want,
			)
		}
	}
}

// TestContractAPatternThatFindsNoArchive: a pattern no name of its
// directory matches is a name like another, looked for as it is written,
// then with ".zip" and with ".ZIP", and the run closes on that lookup's
// line and "No zipfiles found.", status 9. So does one with a "*" before
// its last element, which is no pattern there, and one that a single name
// matches which is no archive: that name is then the one tried with ".zip"
// and ".ZIP", and the last of them is named in the line. A directory met
// in that lookup is counted.
func TestContractAPatternThatFindsNoArchive(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	under := func(name string) string { return filepath.Join(dir, name) }

	stock(t, dir, "a1.zip", "held.zip")
	plant(t, under("junk.zip"))

	for _, name := range []string{"sub", "held", "lone", "nest", "nest.zip"} {
		if err := os.Mkdir(under(name), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	stock(t, under("sub"), "x.zip")

	none := closing("No zipfiles found.")

	// The directory under ".zip" is the one under ".ZIP" too where a name
	// is one file in either case.
	nested := closing(`1 "zipfile" was a directory.`, "No zipfiles found.")
	if oneCase(t, dir) {
		nested = closing(`2 "zipfiles" were directories.`, "No zipfiles found.")
	}

	for _, tc := range []struct {
		pattern string
		status  int
		stdout  string
		stderr  string
	}{
		{"q*.zip", unzipcmd.ExitArchive, "", nothingAt(under("q*.zip"), under("q*.zip.ZIP")) + none},
		{"zz[1].zip", unzipcmd.ExitArchive, "", nothingAt(under("zz[1].zip"), under("zz[1].zip.ZIP")) + none},
		{
			filepath.Join("s*", "x.zip"), unzipcmd.ExitArchive, "",
			nothingAt(under(filepath.Join("s*", "x.zip")), under(filepath.Join("s*", "x.zip.ZIP"))) + none,
		},
		{bare("lon?"), unzipcmd.ExitArchive, "", nothingAt(under(bare("lon?")), under("lone.ZIP")) + none},
		{
			"jun?.zip", unzipcmd.ExitArchive, "Archive:  " + under("junk.zip") + "\n",
			noArchiveIn + "unzip:  cannot find zipfile directory in one of " + under("jun?.zip") + " or\n" +
				"        " + under("jun?.zip") + ".zip, and cannot find " + under("junk.zip.ZIP") + ", period.\n" + none,
		},
		{bare("nes?"), unzipcmd.ExitArchive, "", nothingAt(under(bare("nes?")), under("nest.ZIP")) + nested},
		// A directory alone, and the archive under its name with ".zip".
		{bare("hel?"), unzipcmd.ExitOK, mustRun(t, "-l", under("held.zip")), ""},
	} {
		status, stdout, stderr := run(t, "-l", under(tc.pattern))
		if status != tc.status || stdout != tc.stdout || stderr != tc.stderr {
			t.Errorf("unzip -l %s: exit %d\nstdout %q\nstderr %q\nwant exit %d\nstdout %q\nstderr %q",
				tc.pattern, status, stdout, stderr, tc.status, tc.stdout, tc.stderr)
		}
	}
}

// TestContractAPatternAsUnixNamesFiles: where the slash alone separates,
// a name that begins with "." is found only by a pattern that does, a
// letter matches in its own case alone, and a backslash before a "*" makes
// of it the character: the name is then no pattern.
func TestContractAPatternAsUnixNamesFiles(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("a name with a \"*\" in it is no file's on Windows, where the backslash separates")
	}

	dir := t.TempDir()
	under := func(name string) string { return filepath.Join(dir, name) }

	stock(t, dir, ".hid.zip", "vis.zip", "star*.zip")

	for pattern, name := range map[string]string{"v*.zip": "vis.zip", ".h*.zip": ".hid.zip", "?hid.zip": "", "V*.zip": ""} {
		status, stdout, stderr := run(t, "-l", under(pattern))

		if name == "" {
			if want := nothingAt(under(pattern), under(pattern)+".ZIP") + closing("No zipfiles found."); status !=
				unzipcmd.ExitArchive || stdout != "" || stderr != want {
				t.Errorf(
					"unzip -l %s: exit %d\nstdout %q\nstderr %q\nwant exit 9\nstderr %q",
					pattern,
					status,
					stdout,
					stderr,
					want,
				)
			}

			continue
		}

		if want := mustRun(t, "-l", under(name)); status != unzipcmd.ExitOK || stdout != want || stderr != "" {
			t.Errorf(
				"unzip -l %s: exit %d\nstdout %q\nstderr %q\nwant exit 0\nstdout %q",
				pattern,
				status,
				stdout,
				stderr,
				want,
			)
		}
	}

	// All but the hidden one, counted; and the name with its "*" escaped,
	// which no file bears with the backslash in it.
	status, _, stderr := run(t, "-l", under("*.zip"))
	if want := closing("2 archives were successfully processed."); status != unzipcmd.ExitOK || stderr != want {
		t.Errorf("unzip -l *.zip: exit %d, stderr %q, want 0 and %q", status, stderr, want)
	}

	status, stdout, stderr := run(t, "-l", under(`star\*.zip`))
	if want := nothingAt(
		under(`star\*.zip`),
		under(`star\*.zip.ZIP`),
	); status != unzipcmd.ExitArchive ||
		stdout != "" ||
		stderr != want {
		t.Errorf(
			`unzip -l star\*.zip: exit %d`+"\nstdout %q\nstderr %q\nwant exit 9\nstderr %q",
			status,
			stdout,
			stderr,
			want,
		)
	}
}

// TestContractAPatternAsWindowsNamesFiles: where the backslash separates
// the elements of a path, a pattern matches a name in either case, and one
// with a "." matches a name that has none as if the name ended with one.
func TestContractAPatternAsWindowsNamesFiles(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "windows" {
		t.Skip("Windows names")
	}

	dir := t.TempDir()
	stock(t, dir, "a1.zip", "bare")

	for pattern, name := range map[string]string{"A?.ZIP": "a1.zip", "b*.": "bare", "BAR?.*": "bare"} {
		want := mustRun(t, "-l", filepath.Join(dir, name))

		status, stdout, stderr := run(t, "-l", filepath.Join(dir, pattern))
		if status != unzipcmd.ExitOK || stdout != want || stderr != "" {
			t.Errorf(
				"unzip -l %s: exit %d\nstdout %q\nstderr %q\nwant exit 0\nstdout %q",
				pattern,
				status,
				stdout,
				stderr,
				want,
			)
		}
	}

	status, _, stderr := run(t, "-l", filepath.Join(dir, "*.*"))
	if want := closing("2 archives were successfully processed."); status != unzipcmd.ExitOK || stderr != want {
		t.Errorf("unzip -l *.*: exit %d, stderr %q, want 0 and %q", status, stderr, want)
	}
}

// TestContractAPatternAsInfoZIP: Info-ZIP ends each run on a pattern, a
// bracket list among them, and on a name that is no file, with the same
// status and the same two streams, under one, two and three -q as under
// none.
func TestContractAPatternAsInfoZIP(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	under := func(name string) string { return filepath.Join(dir, name) }

	stock(t, dir, "a1.zip", "a2.zip", "x1.zip", "x2.zip", "d1.zip", "held.zip")

	for _, name := range []string{"x3.zip", "junk.zip", "h1.zip", "h2.zip"} {
		plant(t, under(name))
	}

	for _, name := range []string{"d2.zip", "d3.zip", "e1.zip", "e2.zip", "held", "lone", "nest", "nest.zip"} {
		if err := os.Mkdir(under(name), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	for _, line := range [][]string{
		{"-l", under("a?.zip")},
		{"-lq", under("a?.zip")},
		{"-t", under("a?.zip")},
		{"-tq", under("a?.zip")},
		{"-p", under("a?.zip")},
		{"-o", under("a?.zip"), "-d", under("out")},
		{"-oq", under("a?.zip"), "-d", under("out")},
		{"-l", under("a1*")},
		{"-l", under("x*.zip")},
		{"-t", under("x*.zip")},
		{"-p", under("x*.zip")},
		{"-l", under("d*.zip")},
		{"-oq", under("a?.zip"), "a1.zip.txt", "-d", under("out")},
		{"-oq", under("a?.zip"), "nowhere", "-d", under("out")},
		{"-l", under("q*.zip")},
		{"-t", under("q*.zip")},
		{"-l", under("lon?")},
		{"-l", under("jun?.zip")},
		{"-l", under("hel?")},
		{"-l", under("nes?")},
		{"-l", under("h?.zip")},
		{"-l", under("e?.zip")},
		{"-l", under("?1.zip")},
		{"-l", under("*.zip")},
		{"-l", under("[ax]1.zip")},
		{"-l", under("[!a-h]?.zip")},
		{"-l", under("[q-s]*.zip")},
		{"-tq", under("x*.zip")},
		{"-tqq", under("x*.zip")},
		{"-tqqq", under("x*.zip")},
		{"-tqq", under("a?.zip")},
		{"-lqq", under("x*.zip")},
		{"-lqqq", under("x*.zip")},
		{"-oqq", under("x*.zip"), "-d", under("out")},
		{"-oqqq", under("x*.zip"), "-d", under("out")},
		{"-lqq", under("q*.zip")},
		{"-lqqq", under("q*.zip")},
		{"-lqq", under("lon?")},
		{"-lqqq", under("lon?")},
		{"-lqqq", under("jun?.zip")},
		{"-lqq", under("nowhere")},
		{"-lqqq", under("nowhere")},
		{"-tqqq", under("nowhere")},
	} {
		wantStatus, wantStdout, wantStderr := theirs(t, line...)
		wantStdout = monthFirst(wantStdout)

		status, stdout, stderr := run(t, line...)
		if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
			t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
				line[:len(line)-1], status, stdout, stderr, wantStatus, wantStdout, wantStderr)
		}
	}
}
