package tarcmd_test

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// TestContractSourceErrorWrappingTheEnd: the archive's end is io.EOF itself.
// A read that fails with an error wrapping it has failed, wherever in the
// archive it does, and the run says so and ends with status 2: it is not
// the end of an archive that was read whole.
func TestContractSourceErrorWrappingTheEnd(t *testing.T) {
	t.Parallel()

	const fatal = "tar: Error is not recoverable: exiting now\n"

	whole := twoMembers(t)
	cause := fmt.Errorf("connection reset: %w", io.EOF)
	want := "tar: -: Cannot read: connection reset: EOF\n" + fatal

	for _, args := range [][]string{{"-t"}, {"-x", "-C", t.TempDir()}} {
		for n := range whole {
			var out, diag bytes.Buffer

			status := tarcmd.Run(args, &failingAfter{data: whole, n: n, err: cause}, &out, &diag, "test")
			if status != tarcmd.ExitError || diag.String() != want {
				t.Fatalf("tar %s of an input that fails after %d of %d bytes: exit %d, stderr %q; want 2 and %q",
					args[0], n, len(whole), status, diag.String(), want)
			}
		}
	}

	// A compressed archive is read to the end of its stream.
	for _, flag := range []string{"-z", "--zstd", "--lz4"} {
		out, _ := mustRun(t, nil, "-c", flag, "-C", tree(t), ".")

		for _, args := range [][]string{{"-t"}, {"-x", "-C", t.TempDir()}} {
			for n := range len(out) {
				var said, diag bytes.Buffer

				status := tarcmd.Run(args, &failingAfter{data: []byte(out), n: n, err: cause}, &said, &diag, "test")
				if status != tarcmd.ExitError || !strings.Contains(diag.String(), "connection reset: EOF\n"+fatal) {
					t.Fatalf(
						"tar %s of a %s input that fails after %d of %d bytes: exit %d, stderr %q; want 2 and the failure",
						args[0],
						flag,
						n,
						len(out),
						status,
						diag.String(),
					)
				}
			}
		}
	}
}
