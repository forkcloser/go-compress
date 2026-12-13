package tarcmd_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

var errStdoutGone = errors.New("the reader went away")

// stdoutThatFails takes after bytes, then fails every write, and counts
// the writes it failed.
type stdoutThatFails struct {
	after  int
	took   bytes.Buffer
	failed int
}

func (s *stdoutThatFails) Write(data []byte) (int, error) {
	room := s.after - s.took.Len()
	if room >= len(data) {
		return s.took.Write(data)
	}

	s.took.Write(data[:room])
	s.failed++

	return room, errStdoutGone
}

// TestContractStandardOutputThatFails: what tar writes for its user to read,
// a listing, -v's names, the help and the version, is written or the run
// fails: exit 2 and the reason, once, whether the output failed at its
// first byte or later, and nothing more is written to an output that
// failed. The work itself is still done: -x extracts every member, -c
// writes the whole archive.
func TestContractStandardOutputThatFails(t *testing.T) {
	t.Parallel()

	source := t.TempDir()
	for _, name := range []string{"a", "b", "c"} {
		writeFile(t, filepath.Join(source, name), name, 0o644)
	}

	archive, _ := mustRun(t, nil, "-cf", "-", "-C", source, "a", "b", "c")

	for _, after := range []int{0, 3} {
		for name, args := range map[string][]string{
			"-t":        {"-tf", "-"},
			"-tv":       {"-tvf", "-"},
			"-xv":       {"-xvf", "-", "-C", "<out>"},
			"-cv":       {"-cvf", "<out>/made.tar", "-C", source, "a", "b", "c"},
			"--help":    {"--help"},
			"--version": {"--version"},
		} {
			out := t.TempDir()

			args = append([]string(nil), args...)
			for i, arg := range args {
				args[i] = strings.Replace(arg, "<out>", out, 1)
			}

			var diag bytes.Buffer

			stdout := &stdoutThatFails{after: after}
			status := tarcmd.Run(args, bytes.NewReader([]byte(archive)), stdout, &diag, "test")

			if status != tarcmd.ExitError {
				t.Errorf("%s, failing after %d: exit %d, %q; want an error", name, after, status, diag.String())
			}

			if got := strings.Count(diag.String(), "standard output: Cannot write: "+errStdoutGone.Error()); got != 1 {
				t.Errorf(
					"%s, failing after %d: the reason is given %d times in %q; want once",
					name,
					after,
					got,
					diag.String(),
				)
			}

			if stdout.failed != 1 {
				t.Errorf(
					"%s, failing after %d: %d writes to an output that fails; want the first alone",
					name,
					after,
					stdout.failed,
				)
			}

			switch name {
			case "-xv":
				for _, member := range []string{"a", "b", "c"} {
					if got, err := os.ReadFile(filepath.Join(out, member)); err != nil || string(got) != member {
						t.Errorf(
							"%s, failing after %d: member %s is %q, %v; want it extracted",
							name,
							after,
							member,
							got,
							err,
						)
					}
				}
			case "-cv":
				made, err := os.ReadFile(filepath.Join(out, "made.tar"))
				if err != nil {
					t.Errorf("%s, failing after %d: %v", name, after, err)

					continue
				}

				if got := names(t, made); strings.Join(got, " ") != "a b c" {
					t.Errorf("%s, failing after %d: the archive holds %q; want a, b and c", name, after, got)
				}
			}
		}
	}
}

// TestContractStandardOutputThatFailsAndAnArchiveThatEnds: each failure is
// told, the output's and the archive's.
func TestContractStandardOutputThatFailsAndAnArchiveThatEnds(t *testing.T) {
	t.Parallel()

	source := t.TempDir()
	writeFile(t, filepath.Join(source, "a"), strings.Repeat("a", 4096), 0o644)

	archive, _ := mustRun(t, nil, "-cf", "-", "-C", source, "a")

	var diag bytes.Buffer

	status := tarcmd.Run(
		[]string{"-tf", "-"},
		bytes.NewReader([]byte(archive[:1024])),
		&stdoutThatFails{},
		&diag,
		"test",
	)
	if status != tarcmd.ExitError {
		t.Errorf("exit %d; want an error", status)
	}

	for _, want := range []string{"standard output: Cannot write: " + errStdoutGone.Error(), "Error is not recoverable"} {
		if strings.Count(diag.String(), want) != 1 {
			t.Errorf("%q; want %q once", diag.String(), want)
		}
	}
}

// TestContractArchiveOnStandardOutputThatFails: an archive that could not
// be written is an error named once, by the archive's failure.
func TestContractArchiveOnStandardOutputThatFails(t *testing.T) {
	t.Parallel()

	source := t.TempDir()
	writeFile(t, filepath.Join(source, "a"), "a", 0o644)

	var diag bytes.Buffer

	status := tarcmd.Run([]string{"-cf", "-", "-C", source, "a"}, nil, &stdoutThatFails{after: 100}, &diag, "test")
	if status != tarcmd.ExitError || strings.Count(diag.String(), errStdoutGone.Error()) != 1 {
		t.Errorf("exit %d, %q; want one error with the reason", status, diag.String())
	}
}
