package tarcmd_test

import (
	"bytes"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// TestContractInteropPrefixes: every prefix of every long option --help
// names is ambiguous here where it is ambiguous for the GNU tar on PATH,
// and nowhere else. What either command does with a prefix it takes is not
// compared: each is run with that one argument, on no input.
func TestContractInteropPrefixes(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	_, help, _ := run(t, nil, "--help")

	prefixes := map[string]bool{}

	for _, m := range regexp.MustCompile(`--([a-z0-9][a-z0-9-]*)`).FindAllStringSubmatch(help, -1) {
		for end := 1; end < len(m[1]); end++ {
			prefixes[m[1][:end]] = true
		}
	}

	dir := t.TempDir()

	for prefix := range prefixes {
		var diag bytes.Buffer

		cmd := exec.CommandContext(t.Context(), system, "--"+prefix)
		cmd.Dir = dir

		cmd.Env = append(os.Environ(), "LC_ALL=C")
		cmd.Stderr = &diag
		// Its status is not compared: a prefix it takes is no whole command.
		_ = cmd.Run()

		_, _, stderr := run(t, nil, "--"+prefix)

		if theirs, ours := strings.Contains(
			diag.String(),
			"ambiguous",
		), strings.Contains(
			stderr,
			"ambiguous",
		); theirs != ours {
			t.Errorf("--%s: GNU tar says %q, this command %q", prefix, diag.String(), stderr)
		}
	}
}

// TestContractPrefixesAreGNUTars: long options "may be given as any prefix
// of their name GNU tar takes: one that begins no other of all the options
// GNU tar has", the ones this command does not take included. So a prefix
// GNU tar finds ambiguous is ambiguous here, though one option of this
// command begins with it; an option of GNU tar's that this command does
// not take is refused under its name as not supported, whole or by a
// prefix, where a name GNU tar has not is unrecognized; a whole name is
// itself, whatever it begins; and every other prefix of an option of this
// command is that option.
func TestContractPrefixesAreGNUTars(t *testing.T) {
	t.Parallel()

	for prefix, among := range map[string]string{
		"--li":   "'--list' '--listed-incremental'",
		"--exc":  "'--exclude' '--exclude-backups'",
		"--verb": "'--verbatim-files-from' '--verbose'",
		"--us":   "'--usage' '--use-compress-program'",
		"--nu":   "'--null' '--numeric-owner'",
		"--po":   "'--portability' '--posix'",
		"--lz":   "'--lz4' '--lzip' '--lzma' '--lzop'",
		"--g":    "'--get' '--group' '--group-map' '--gunzip' '--gzip'",
	} {
		status, _, stderr := run(t, nil, "-t", prefix)

		want := "option '" + prefix + "' is ambiguous; possibilities: " + among
		if status != tarcmd.ExitUsage || !strings.Contains(stderr, want) {
			t.Errorf("tar -t %s: exit %d, %q; want a usage error with %q", prefix, status, stderr, want)
		}
	}

	for given, name := range map[string]string{
		"--acls":           "acls",
		"--listed":         "listed-incremental",
		"--tota":           "totals",
		"--usa":            "usage",
		"--H":              "HANG",
		"--one-file-syste": "one-file-system",
	} {
		status, _, stderr := run(t, nil, "-t", given)
		if want := "option --" + name + " is not supported"; status != tarcmd.ExitUsage ||
			!strings.Contains(stderr, want) {
			t.Errorf("tar -t %s: exit %d, %q; want a usage error with %q", given, status, stderr, want)
		}
	}

	for _, given := range []string{"--no-such", "--listed-incrementals", "--lz5"} {
		status, _, stderr := run(t, nil, "-t", given)
		if want := "unrecognized option '" + given + "'"; status != tarcmd.ExitUsage ||
			!strings.Contains(stderr, want) {
			t.Errorf("tar -t %s: exit %d, %q; want a usage error with %q", given, status, stderr, want)
		}
	}

	// Taken: what is refused after it is the value, the mode that is
	// missing or the archive, never the option.
	for _, args := range [][]string{
		{"--list", "--exclude", "x"},
		{"--file", "-", "--lz4"},
		{"--help"},
		{"--version"},
		{"--verbo"},
		{"--use", "gzip"},
		{"--num"},
		{"--pos"},
		{"--no-r"},
		{"--strip", "1"},
		{"--cre"},
		{"--extr"},
		{"--no-same-o"},
		{"--auto"},
		{"--abs"},
		{"--delay"},
		{"--hel"},
		{"--vers"},
		{"--z"},
		{"--gu"},
	} {
		_, _, stderr := run(t, nil, args...)
		if strings.Contains(stderr, "unrecognized option") || strings.Contains(stderr, "ambiguous") ||
			strings.Contains(stderr, "is not supported") {
			t.Errorf("tar %v: %q; want the option taken", args, stderr)
		}
	}
}
