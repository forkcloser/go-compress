package unzipcmd_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/unzipcmd"
)

// pairsOfModes are -l, -t and -p asked together, each way round and apart.
func pairsOfModes() map[string][][]string {
	return map[string][][]string{
		"-t":      {{"-lt"}, {"-tl"}, {"-l", "-t"}, {"-t", "-l"}},
		"-p":      {{"-lp"}, {"-pl"}, {"-l", "-p"}, {"-p", "-l"}},
		"refused": {{"-tp"}, {"-pt"}, {"-t", "-p"}, {"-ltp"}, {"-plt"}, {"-p", "-l", "-t"}},
	}
}

// refusedPair is Info-ZIP's line for options that cannot be asked together.
const refusedPair = "error:  -fn or any combination of -c, -l, -p, -t, -u and -v options invalid\n"

// TestContractModePairs: -l asked with -t is the test, and with -p the
// pipe, to the byte; -t with -p is a usage error, status 10, Info-ZIP's
// line and the usage after it on standard output, and nothing is read.
func TestContractModePairs(t *testing.T) {
	t.Parallel()

	archive := pair(t)

	for mode, asked := range pairsOfModes() {
		for _, options := range asked {
			status, stdout, stderr := run(t, slices.Concat(options, []string{archive})...)

			if mode == "refused" {
				if status != unzipcmd.ExitUsage || !strings.HasPrefix(stdout, refusedPair+"Usage: unzip ") ||
					stderr != "" {
					t.Errorf(
						"unzip %v: exit %d\nstdout %q\nstderr %q\nwant 10 and %q, then the usage, on standard output",
						options,
						status,
						stdout,
						stderr,
						refusedPair,
					)
				}

				// Refused before the archive is looked for.
				if missing, _, _ := run(
					t,
					slices.Concat(options, []string{"no-such-archive"})...,
				); missing != unzipcmd.ExitUsage {
					t.Errorf("unzip %v of no archive: exit %d, want 10", options, missing)
				}

				continue
			}

			wantStatus, wantStdout, wantStderr := run(t, mode, archive)
			if status != wantStatus || stdout != wantStdout || stderr != wantStderr || stdout == "" {
				t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nunzip %s: exit %d\nstdout %q\nstderr %q",
					options, status, stdout, stderr, mode, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}

// TestContractModePairsAsInfoZIP: Info-ZIP runs the same of each pair, and
// refuses the same ones with that line first, on standard output.
func TestContractModePairsAsInfoZIP(t *testing.T) {
	t.Parallel()

	archive := pair(t)

	for mode, asked := range pairsOfModes() {
		for _, options := range asked {
			args := slices.Concat(options, []string{archive})

			wantStatus, wantStdout, wantStderr := theirs(t, args...)
			status, stdout, stderr := run(t, args...)

			if mode == "refused" {
				first, _, _ := strings.Cut(wantStdout, "\n")
				if status != wantStatus || wantStderr != "" || first+"\n" != refusedPair {
					t.Errorf("unzip %v: exit %d; Info-ZIP: exit %d\nstdout %q\nstderr %q",
						options, status, wantStatus, wantStdout, wantStderr)
				}

				// Refused before the archive is looked for, there too.
				if missing, _, _ := theirs(
					t,
					slices.Concat(options, []string{"no-such-archive"})...,
				); missing != unzipcmd.ExitUsage {
					t.Errorf("Info-ZIP's unzip %v of no archive: exit %d, want 10", options, missing)
				}

				continue
			}

			if status != wantStatus || stdout != wantStdout || stderr != wantStderr {
				t.Errorf("unzip %v: exit %d\nstdout %q\nstderr %q\nInfo-ZIP: exit %d\nstdout %q\nstderr %q",
					options, status, stdout, stderr, wantStatus, wantStdout, wantStderr)
			}
		}
	}
}
