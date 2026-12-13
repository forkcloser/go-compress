package tarcmd_test

import (
	"archive/tar"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forkcloser/go-compress/internal/tarcmd"
)

// conflicting is what GNU tar says of two compression options that are not
// the same one.
const conflicting = "tar: Conflicting compression options\n"

// twoCompressions are compression options that name two programs, and
// oneCompression ones that name the same program twice, each a way to ask
// for gzip but the last, which is zstd.
func twoCompressions() (two, one [][]string) {
	return [][]string{
		{"-zJ"},
		{"-Jz"},
		{"-z", "-J"},
		{"-zj"},
		{"--gzip", "--xz"},
		{"--gunzip", "--zstd"},
		{"--zstd", "--lz4"},
		{"-z", "-I", "xz"},
		{"-I", "gzip -9", "-z"},
		{"-I", "gzip", "--use-compress-program=xz"},
		{"-I", "zstdmt", "--zstd"},
		{"-I", "unzstd --long=30", "-I", "zstd"},
		{"-z", "-I", "cat"},
		{"-I", "cat", "-z"},
	}, [][]string{
		{"-zz"},
		{"-z", "--gzip"},
		{"--gunzip", "--ungzip", "-z"},
		{"-z", "-I", "gzip"},
		{"--use-compress-program=gzip", "-z"},
		{"--zstd", "-I", "zstd"},
	}
}

// compressedPair is an archive of one member, a.tar, in gzip and in zstd.
func compressedPair(t *testing.T) (gzipped, zstded string) {
	t.Helper()

	dir := t.TempDir()
	archive := crafted(t, &tar.Header{Typeflag: tar.TypeReg, Name: "member", Mode: 0o644})
	plain := filepath.Join(dir, "a.tar")

	if err := os.WriteFile(plain, archive, 0o600); err != nil {
		t.Fatal(err)
	}

	gzipped, zstded = filepath.Join(dir, "a.tar.gz"), filepath.Join(dir, "a.tar.zst")

	mustRun(t, nil, "-czf", gzipped, "-C", dir, "a.tar")
	mustRun(t, nil, "-cf", zstded, "--zstd", "-C", dir, "a.tar")

	return gzipped, zstded
}

// TestContractConflictingCompressionOptions: two compression options that
// name different programs are a usage error in GNU tar's words, whichever
// comes last, and nothing is read or written. The same program named twice,
// by any of its options, is that program.
func TestContractConflictingCompressionOptions(t *testing.T) {
	t.Parallel()

	gzipped, zstded := compressedPair(t)
	two, one := twoCompressions()

	for _, options := range two {
		created := filepath.Join(t.TempDir(), "new.tar")

		for _, args := range [][]string{
			append(slices.Clone(options), "-tf", gzipped),
			append(slices.Clone(options), "-xf", gzipped, "-C", t.TempDir()),
			append(slices.Clone(options), "-cf", created, gzipped),
		} {
			status, stdout, stderr := run(t, nil, args...)
			if status != tarcmd.ExitUsage || stdout != "" || !strings.HasPrefix(stderr, conflicting) {
				t.Errorf("tar %v: exit %d, %q, %q; want a usage error, %q", args, status, stdout, stderr, conflicting)
			}
		}

		if _, err := os.Lstat(created); err == nil {
			t.Errorf("tar %v -cf: the archive was made", options)
		}
	}

	for i, options := range one {
		archive := gzipped
		if i == len(one)-1 {
			archive = zstded
		}

		if stdout, _ := mustRun(t, nil, append(slices.Clone(options), "-tf", archive)...); stdout != "a.tar\n" {
			t.Errorf("tar %v -tf: listed %q", options, stdout)
		}
	}
}

// TestContractInteropConflictingCompressionOptions: GNU tar refuses the
// same options with the same line, and takes the same ones.
func TestContractInteropConflictingCompressionOptions(t *testing.T) {
	t.Parallel()

	system := gnuTar(t)
	gzipped, zstded := compressedPair(t)
	two, one := twoCompressions()

	for _, options := range two {
		if slices.Contains(options, "--lz4") {
			continue // GNU tar has no --lz4
		}

		args := append(slices.Clone(options), "-tf", gzipped)

		status, stdout, stderr := gnuWith(t, system, "", args...)
		if status != tarcmd.ExitError || stdout != "" || !strings.HasPrefix(stderr, conflicting) {
			t.Errorf("GNU tar %v: exit %d, %q, %q; want its usage error, %q", args, status, stdout, stderr, conflicting)
		}
	}

	for i, options := range one {
		archive := gzipped
		if i == len(one)-1 {
			archive = zstded
		}

		args := append(slices.Clone(options), "-tf", archive)

		if status, stdout, stderr := gnuWith(t, system, "", args...); status != 0 || stdout != "a.tar\n" {
			t.Errorf("GNU tar %v: exit %d, %q, %q; want the member listed", args, status, stdout, stderr)
		}
	}
}
