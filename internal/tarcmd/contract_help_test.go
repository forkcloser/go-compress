package tarcmd_test

import (
	"regexp"
	"strings"
	"testing"
)

// TestContractHelpNamesEveryOption: --help names every long option the
// command takes, and the command takes every one --help names, with a
// value where --help shows one.
func TestContractHelpNamesEveryOption(t *testing.T) {
	t.Parallel()

	_, help, _ := run(t, nil, "--help")

	// The value of a named option is whether --help shows it one.
	named := map[string]bool{}
	for _, m := range regexp.MustCompile(`--([a-z0-9][a-z0-9-]*)(=?)`).FindAllStringSubmatch(help, -1) {
		named[m[1]] = named[m[1]] || m[2] != ""
	}

	for _, option := range []string{
		"create", "extract", "get", "list",
		"file", "directory", "verbose", "files-from", "strip-components", "no-recursion", "recursion", "sort",
		"exclude", "absolute-names",
		"auto-compress", "bzip2", "xz", "gzip", "gunzip", "ungzip", "zstd", "lz4", "use-compress-program",
		"format", "posix", "group", "owner", "mtime", "numeric-owner", "touch", "preserve-permissions",
		"same-permissions", "no-same-permissions", "no-same-owner", "delay-directory-restore",
		"no-delay-directory-restore",
		"force-local", "help", "version",
	} {
		if _, ok := named[option]; !ok {
			t.Errorf("--help does not name --%s", option)
		}
	}

	for option, value := range named {
		arg := "--" + option
		if value {
			arg += "=x"
		}

		_, _, stderr := run(t, nil, arg)
		for _, refusal := range []string{"unrecognized option", "ambiguous", "requires an argument", "allow an argument"} {
			if strings.Contains(stderr, refusal) {
				t.Errorf("tar %s, which --help names: %q", arg, stderr)
			}
		}
	}
}
