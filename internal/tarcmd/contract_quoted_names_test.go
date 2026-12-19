package tarcmd_test

import (
	"archive/tar"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// quotedName is a member's name and what tar prints for it: where the
// locale's characters are ASCII alone, and where they are UTF-8.
type quotedName struct{ name, ascii, utf8 string }

// quotedNames are names of every kind GNU tar's quoting tells apart: what
// prints as it is, the characters C gives a letter, the other controls, the
// characters of UTF-8 that print and the ones that do not, and the bytes
// that are no UTF-8.
func quotedNames() []quotedName {
	same := func(name, quoted string) quotedName { return quotedName{name, quoted, quoted} }

	return []quotedName{
		same("plain name", "plain name"),
		same(`"'*?[]{}$!#~:`, `"'*?[]{}$!#~:`),
		same("new\nline", `new\nline`),
		same("a\ab\bc\fd\re\tf\vg", `a\ab\bc\fd\re\tf\vg`),
		same(`back\slash`, `back\\slash`),
		same(`\n`, `\\n`),
		same("esc\x1b[31m", `esc\033[31m`),
		same("one\x01del\x7f9", `one\001del\1779`),
		same("del\x7f", `del\177`),
		{"café", `caf\303\251`, "café"},
		{"\u65e5\u672c", `\346\227\245\346\234\254`, "\u65e5\u672c"},
		{"nbsp\u00a0", `nbsp\302\240`, "nbsp\u00a0"},
		{"rtl\u202e", `rtl\342\200\256`, "rtl\u202e"},
		{"private\ue000", `private\356\200\200`, "private\ue000"},
		{"replaced\ufffd", `replaced\357\277\275`, "replaced\ufffd"},
		same("next\u0085line", `next\302\205line`),
		same("separator\u2028", `separator\342\200\250`),
		same("unassigned\u0378", `unassigned\315\270`),
		same("bad\xff\xfe", `bad\377\376`),
		same("cut\xc3", `cut\303`),
		same("overlong\xc0\xaf", `overlong\300\257`),
		same("surrogate\xed\xa0\x80", `surrogate\355\240\200`),
	}
}

// quotedWhen is the time of every entry of the archives here.
func quotedWhen() time.Time { return time.Date(2024, time.March, 4, 5, 6, 7, 0, time.UTC) }

// quotedArchive holds one file of each of quotedNames, in that order.
func quotedArchive(t *testing.T) []byte {
	t.Helper()

	var headers []*tar.Header

	for _, entry := range quotedNames() {
		headers = append(headers, &tar.Header{
			Typeflag: tar.TypeReg, Name: entry.name, Mode: 0o644, Uname: "root", Gname: "root", ModTime: quotedWhen(),
		})
	}

	return crafted(t, headers...)
}

// quotedLinks holds a symbolic link and a hard link whose names and targets
// both need quoting.
func quotedLinks(t *testing.T) []byte {
	t.Helper()

	link := func(kind byte, name, target string) *tar.Header {
		return &tar.Header{
			Typeflag: kind,
			Name:     name,
			Linkname: target,
			Mode:     0o644,
			Uname:    "root",
			Gname:    "root",
			ModTime:  quotedWhen(),
		}
	}

	return crafted(t, link(tar.TypeSymlink, "soft\n", "to\there"), link(tar.TypeLink, `hard\`, "café\x01"))
}

// locales are the two the names are read in, and which of a quotedName's
// forms each prints.
func locales() map[string]func(quotedName) string {
	return map[string]func(quotedName) string{
		"C":       func(entry quotedName) string { return entry.ascii },
		"C.UTF-8": func(entry quotedName) string { return entry.utf8 },
	}
}

// inLocale runs the command in that locale: LC_ALL names it, and decides
// alone.
func inLocale(t *testing.T, locale string, stdin []byte, args ...string) string {
	t.Helper()
	t.Setenv("LC_ALL", locale)

	stdout, _ := mustRun(t, stdin, args...)

	return stdout
}

// TestContractNamesAreListedQuoted: --list prints a member's name as GNU
// tar does, in its "escape" style: a backslash doubled, a control character
// as C writes it or in octal, and in octal every byte that is no character
// that prints in the locale's encoding, so that a name is one line whatever
// it holds, and nothing in it reaches a terminal as a control. -tv quotes
// the name the same, and a link's target.
//
//nolint:paralleltest // the environment it sets is the whole program's
func TestContractNamesAreListedQuoted(t *testing.T) {
	archive, links := quotedArchive(t), quotedLinks(t)

	for locale, form := range locales() {
		t.Run(locale, func(t *testing.T) {
			var want []string

			for _, entry := range quotedNames() {
				want = append(want, form(entry))
			}

			if got := inLocale(t, locale, archive, "-t"); got != strings.Join(want, "\n")+"\n" {
				t.Errorf("-t lists\n%s\nwant\n%s", got, strings.Join(want, "\n"))
			}

			long := strings.Split(strings.TrimSuffix(inLocale(t, locale, archive, "-tv"), "\n"), "\n")
			if len(long) != len(want) {
				t.Fatalf("-tv lists %d lines for %d entries:\n%s", len(long), len(want), strings.Join(long, "\n"))
			}

			for i, line := range long {
				if !strings.HasSuffix(line, ":06 "+want[i]) && !strings.HasSuffix(line, ":36 "+want[i]) {
					t.Errorf("-tv lists %q, want the name as %q", line, want[i])
				}
			}

			target := form(quotedName{"café\x01", `caf\303\251\001`, "café" + `\001`})

			got := strings.Split(inLocale(t, locale, links, "-tv"), "\n")
			if len(got) != 3 || !strings.HasSuffix(got[0], ` soft\n -> to\there`) ||
				!strings.HasSuffix(got[1], ` hard\\ link to `+target) {
				t.Errorf("-tv lists the links as %q", got)
			}
		})
	}
}

// TestContractVerboseNamesAreQuoted: the names -v prints of what is
// archived and of what is extracted are quoted as --list's are, and so are
// the lines of a second -v.
//
//nolint:paralleltest // the environment it sets is the whole program's
func TestContractVerboseNamesAreQuoted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a file's name on Windows holds no control character and no backslash")
	}

	src, archive := t.TempDir(), filepath.Join(t.TempDir(), "a.tar")
	names := []quotedName{
		{`back\slash`, `back\\slash`, `back\\slash`},
		{"café", `caf\303\251`, "café"},
		{"new\nline", `new\nline`, `new\nline`},
	}
	create := []string{"-cvf", archive, "-C", src}

	for _, entry := range names {
		writeFile(t, filepath.Join(src, entry.name), "x", 0o644)

		create = append(create, entry.name)
	}

	for locale, form := range locales() {
		var want []string

		for _, entry := range names {
			want = append(want, form(entry))
		}

		// The archive is written before it is read.
		for _, args := range [][]string{
			create,
			{"-xvf", archive, "-C", t.TempDir()},
			append([]string{"-cvvf"}, create[1:]...),
			{"-xvvf", archive, "-C", t.TempDir()},
		} {
			lines := strings.Split(strings.TrimSuffix(inLocale(t, locale, nil, args...), "\n"), "\n")

			for i, line := range lines {
				// One -v prints the name alone, two the line of -tv, which it ends.
				if len(lines) != len(want) || line != want[i] && !strings.HasSuffix(line, " "+want[i]) ||
					strings.Count(args[0], "v") == 1 && line != want[i] {
					t.Errorf("in %s %s prints %q, want the names as %q", locale, args[0], lines, want)

					break
				}
			}
		}
	}
}

// TestContractLocaleNamesTheEncoding: the characters that print are the
// encoding's the environment names, read as the C library reads it: the
// first that is set of LC_ALL, LC_CTYPE and LANG, UTF-8 when it says so
// after its "." or alone, and ASCII for anything else. With none set it is
// ASCII, the C locale, and UTF-8 on Windows.
//
//nolint:paralleltest // the environment it sets is the whole program's
func TestContractLocaleNamesTheEncoding(t *testing.T) {
	archive := crafted(t, &tar.Header{Typeflag: tar.TypeReg, Name: "café", Mode: 0o644})

	for _, row := range []struct {
		all, ctype, lang string
		utf8             bool
	}{
		{"", "", "", runtime.GOOS == "windows"},
		{"", "", "en_US.UTF-8", true},
		{"", "", "en_US.utf8", true},
		{"", "", "en_US.utf-8", true},
		{"", "", "C.UTF-8", true},
		{"", "", "ca_ES.UTF-8@valencia", true},
		{"", "UTF-8", "", true},
		{"", "", "C", false},
		{"", "", "POSIX", false},
		{"", "", "en_US", false},
		{"", "", "en_US.ISO-8859-1", false},
		{"", "", "ca_ES@valencia", false},
		{"", "C", "en_US.UTF-8", false},
		{"", "en_US.UTF-8", "C", true},
		{"C", "en_US.UTF-8", "en_US.UTF-8", false},
		{"en_US.UTF-8", "C", "C", true},
	} {
		t.Setenv("LC_ALL", row.all)
		t.Setenv("LC_CTYPE", row.ctype)
		t.Setenv("LANG", row.lang)

		want := "caf\\303\\251\n"
		if row.utf8 {
			want = "café\n"
		}

		if got, _ := mustRun(t, archive, "-t"); got != want {
			t.Errorf("LC_ALL=%q LC_CTYPE=%q LANG=%q: -t lists %q, want %q", row.all, row.ctype, row.lang, got, want)
		}
	}
}

// TestContractInteropQuotedNames: GNU tar lists the same archives in the
// same words, with -t and with -tv, in the C locale and in a UTF-8 one.
//
//nolint:paralleltest // the environment it sets is the whole program's
func TestContractInteropQuotedNames(t *testing.T) {
	system := gnuTar(t)
	dir := t.TempDir()

	for name, archive := range map[string][]byte{"names.tar": quotedArchive(t), "links.tar": quotedLinks(t)} {
		path := filepath.Join(dir, name)
		writeFile(t, path, string(archive), 0o644)

		for locale := range locales() {
			for _, mode := range []string{"-tf", "-tvf"} {
				cmd := exec.CommandContext(t.Context(), system, mode, path)

				cmd.Env = append(os.Environ(), "LC_ALL="+locale)

				theirs, err := cmd.Output()
				if err != nil {
					t.Fatalf("GNU tar %s %s in %s: %v", mode, name, locale, err)
				}

				if ours := inLocale(t, locale, nil, mode, path); !bytes.Equal([]byte(ours), theirs) {
					t.Errorf("%s %s in %s lists\n%s\nand GNU tar\n%s", mode, name, locale, ours, theirs)
				}
			}
		}
	}
}
