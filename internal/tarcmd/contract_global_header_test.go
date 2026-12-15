// A pax global header is the archive's own, and no member of it.

package tarcmd_test

import (
	"archive/tar"
	"slices"
	"strings"
	"testing"
)

// globalHeaderName is the name the global headers of withGlobalHeaders
// carry: the one git archive gives its own.
const globalHeaderName = "pax_global_header"

// withGlobalHeaders is an archive of two files, a pax global header
// before each.
func withGlobalHeaders(t *testing.T) []byte {
	t.Helper()

	global := func(comment string) *tar.Header {
		return &tar.Header{
			Typeflag:   tar.TypeXGlobalHeader,
			Name:       globalHeaderName,
			PAXRecords: map[string]string{"comment": comment},
		}
	}

	return crafted(t,
		global("first"),
		&tar.Header{Typeflag: tar.TypeReg, Name: "a.txt", Mode: 0o644},
		global("second"),
		&tar.Header{Typeflag: tar.TypeReg, Name: "b.txt", Mode: 0o644},
	)
}

// globalHeaderRuns are the runs a global header is passed over in: the
// arguments after the mode and the archive's, and what the run prints.
func globalHeaderRuns() []struct {
	mode   string
	args   []string
	status int
	stdout string
	stderr string
} {
	const notFound = "tar: " + globalHeaderName + ": Not found in archive\n" +
		"tar: Exiting with failure status due to previous errors\n"

	return []struct {
		mode   string
		args   []string
		status int
		stdout string
		stderr string
	}{
		{"-tf", nil, 0, "a.txt\nb.txt\n", ""},
		{"-xvf", nil, 0, "a.txt\nb.txt\n", ""},
		{"-tf", []string{"b.txt"}, 0, "b.txt\n", ""},
		{"-xvf", []string{"b.txt"}, 0, "b.txt\n", ""},
		{"-tf", []string{globalHeaderName}, 2, "", notFound},
		{"-xvf", []string{globalHeaderName}, 2, "", notFound},
		{"-tf", []string{"a.txt", globalHeaderName}, 2, "a.txt\n", notFound},
	}
}

// TestContractAGlobalHeaderIsNoMember: a pax global header is neither
// listed nor extracted nor reported, wherever it stands in the archive,
// and its name finds no member.
func TestContractAGlobalHeaderIsNoMember(t *testing.T) {
	t.Parallel()

	for _, row := range globalHeaderRuns() {
		dir := t.TempDir()

		status, stdout, stderr := run(
			t,
			withGlobalHeaders(t),
			append([]string{row.mode, "-", "-C", dir}, row.args...)...,
		)
		if status != row.status || stdout != row.stdout || stderr != row.stderr {
			t.Errorf("%s %q: exit %d, %q, %q; want %d, %q, %q",
				row.mode, row.args, status, stdout, stderr, row.status, row.stdout, row.stderr)
		}

		want := strings.Fields(row.stdout)
		if row.mode == "-tf" {
			want = nil
		}

		if got := found(t, dir); !slices.Equal(got, want) {
			t.Errorf("%s %q: left %q; want %q", row.mode, row.args, got, want)
		}
	}

	status, stdout, stderr := run(t, withGlobalHeaders(t), "-tvf", "-")
	if status != 0 || stderr != "" || strings.Count(stdout, "\n") != 2 || strings.Contains(stdout, globalHeaderName) {
		t.Errorf("-tvf: exit %d, %q, %q; want the two files' lines", status, stdout, stderr)
	}
}

// TestContractInteropGlobalHeader: GNU tar passes over the same headers
// in the same runs.
func TestContractInteropGlobalHeader(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)

	for _, row := range globalHeaderRuns() {
		dir := t.TempDir()

		status, stdout, stderr := gnuWith(t, system, string(withGlobalHeaders(t)),
			append([]string{row.mode, "-", "-C", dir}, row.args...)...)
		if status != row.status || stdout != row.stdout || stderr != row.stderr {
			t.Errorf("GNU tar %s %q: exit %d, %q, %q; want %d, %q, %q",
				row.mode, row.args, status, stdout, stderr, row.status, row.stdout, row.stderr)
		}
	}
}
