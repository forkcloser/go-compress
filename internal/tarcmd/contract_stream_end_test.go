package tarcmd_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// TestContractCompressedStreamIsReadToItsEnd: a compressed archive is good
// when its stream is, to its last byte. What a stream has after the
// archive's last block is its check, and one that does not match, or is
// cut, fails the run with status 2, listed or extracted: the members'
// contents have no other check.
func TestContractCompressedStreamIsReadToItsEnd(t *testing.T) {
	t.Parallel()

	const (
		fatal = "tar: Error is not recoverable: exiting now\n"
		cut   = "tar: Unexpected EOF in archive\n" + fatal
	)

	// tail is how many of the stream's last bytes are its check and its
	// end: gzip's CRC-32 and size, the end of the xz index and its footer,
	// zstd's checksum, lz4's end mark and checksum.
	for _, stream := range []struct {
		flag string
		tail int
	}{{"-z", 8}, {"-J", 32}, {"--zstd", 4}, {"--lz4", 8}} {
		out, _ := mustRun(t, nil, "-c", stream.flag, "-C", tree(t), ".")
		whole := []byte(out)

		for _, args := range [][]string{{"-t"}, {"-x", "-C", t.TempDir()}} {
			if status, _, stderr := run(t, whole, args...); status != tarcmd.ExitOK || stderr != "" {
				t.Fatalf("tar %s of a whole %s archive: exit %d, stderr %q", args[0], stream.flag, status, stderr)
			}

			for back := 1; back <= stream.tail; back++ {
				damaged := bytes.Clone(whole)
				damaged[len(damaged)-back] ^= 1

				// A flipped bit is the decoder's to name, or the end it then
				// waits for in vain.
				status, _, stderr := run(t, damaged, args...)
				if status != tarcmd.ExitError ||
					stderr != cut && (!strings.HasPrefix(stderr, "tar: -: corrupt stream: ") ||
						!strings.HasSuffix(stderr, "\n"+fatal)) {
					t.Errorf("tar %s of a %s archive, a bit flipped %d bytes from its end: exit %d, stderr %q",
						args[0], stream.flag, back, status, stderr)
				}

				status, _, stderr = run(t, whole[:len(whole)-back], args...)
				if status != tarcmd.ExitError || stderr != cut {
					t.Errorf("tar %s of a %s archive cut %d bytes short: exit %d, stderr %q",
						args[0], stream.flag, back, status, stderr)
				}
			}
		}
	}
}

// TestContractPlainArchiveEndsAtItsEnd: nothing after a plain archive's last
// block is the archive's, and an input that fails there has failed nothing
// that was asked of it.
func TestContractPlainArchiveEndsAtItsEnd(t *testing.T) {
	t.Parallel()

	whole := twoMembers(t)

	for _, args := range [][]string{{"-t"}, {"-x", "-C", t.TempDir()}} {
		var out, diag bytes.Buffer

		source := &failingAfter{data: whole, n: len(whole), err: errors.New("source failed")}
		if status := tarcmd.Run(args, source, &out, &diag, "test"); status != tarcmd.ExitOK || diag.String() != "" {
			t.Errorf(
				"tar %s of a plain archive whose input fails after it: exit %d, stderr %q",
				args[0],
				status,
				diag.String(),
			)
		}
	}
}

// TestContractAfterACompressedStream: what follows a compressed archive's
// stream is read as the format's own tool reads it, which GNU tar gives the
// stream to. A second stream is read through. Zeros are padding to gzip,
// whatever their number, and to xz by fours; to zstd and lz4 they are no
// stream, as any other bytes are to all four, and the run ends with
// status 2 once the archive is listed or extracted.
func TestContractAfterACompressedStream(t *testing.T) {
	t.Parallel()

	const fatal = "tar: Error is not recoverable: exiting now\n"

	garbage := []byte("garbage after the stream")

	for _, stream := range []struct {
		flag    string
		padding []int
		refused []int
	}{
		{"-z", []int{1, 2, 7, 512, 10240}, nil},
		{"-J", []int{4, 512, 10240}, []int{1, 7}},
		{"--zstd", nil, []int{1, 4, 512}},
		{"--lz4", nil, []int{1, 4, 512}},
	} {
		out, _ := mustRun(t, nil, "-c", stream.flag, "-C", tree(t), ".")
		whole := []byte(out)
		listed, _ := mustRun(t, whole, "-t")

		good := [][]byte{slices.Concat(whole, whole)}
		for _, zeros := range stream.padding {
			good = append(good, slices.Concat(whole, make([]byte, zeros)))
		}

		bad := [][]byte{slices.Concat(whole, garbage), slices.Concat(whole, make([]byte, 8), garbage)}
		for _, zeros := range stream.refused {
			bad = append(bad, slices.Concat(whole, make([]byte, zeros)))
		}

		for _, args := range [][]string{{"-t"}, {"-x", "-v", "-C", t.TempDir()}} {
			for _, archive := range good {
				status, stdout, stderr := run(t, archive, args...)
				if status != tarcmd.ExitOK || stdout != listed || stderr != "" {
					t.Errorf("tar %s of a %s archive and %d bytes more: exit %d, stderr %q; want it read",
						args[0], stream.flag, len(archive)-len(whole), status, stderr)
				}
			}

			for _, archive := range bad {
				status, stdout, stderr := run(t, archive, args...)
				if status != tarcmd.ExitError || stdout != listed || !strings.HasSuffix(stderr, "\n"+fatal) {
					t.Errorf("tar %s of a %s archive and %d bytes that are none: exit %d, stderr %q; want 2",
						args[0], stream.flag, len(archive)-len(whole), status, stderr)
				}
			}
		}

		if stream.flag != "-z" {
			continue
		}

		_, _, stderr := run(t, slices.Concat(whole, garbage), "-t")
		if want := "tar: -: corrupt stream: gzip: trailing garbage\n" + fatal; stderr != want {
			t.Errorf("tar -t of a gzip archive and garbage says %q; want %q", stderr, want)
		}
	}
}
