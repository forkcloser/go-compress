// Package gzipcmd is the gzip command: gzip's file-by-file behavior for the
// options the rig uses, over klauspost/compress. gunzip decompresses, zcat
// decompresses to standard output.
package gzipcmd

import (
	"fmt"
	"io"
	"time"

	kgzip "github.com/klauspost/compress/gzip"

	"github.com/forkcloser/go-compress/internal/filecodec"
	"github.com/forkcloser/go-compress/internal/gzipfile"
)

const helpText = `Usage: gzip [OPTION]... [FILE]...
Compress or uncompress FILEs (by default, compress FILES in-place).

  -c, --stdout      write on standard output, keep original files unchanged
  -d, --decompress  decompress
  -f, --force       force overwrite of output file and compress links
  -k, --keep        keep (don't delete) input files
  -n, --no-name     do not save or restore the original name and timestamp
  -N, --name        save or restore the original name and timestamp
  -q, --quiet       suppress all warnings
  -t, --test        test compressed file integrity
  -1, --fast        compress faster
  -9, --best        compress better
  -h, --help        give this help
  -V, --version     display version number

With no FILE, or when FILE is -, read standard input.
`

// Format is the gzip tool.
func Format() *filecodec.Format {
	// The last of -n and -N decides both directions: what is saved on
	// compression, what is restored on decompression.
	noName := filecodec.Extra{Apply: func(o *filecodec.Options, _ string) error {
		o.NoName, o.Name = true, false

		return nil
	}}
	name := filecodec.Extra{Apply: func(o *filecodec.Options, _ string) error {
		o.NoName, o.Name = false, true

		return nil
	}}

	return &filecodec.Format{
		Name:   "gzip",
		Suffix: ".gz",
		Suffixes: map[string]string{
			".gz": "", ".tgz": ".tar", ".taz": ".tar", "-gz": "", ".z": "", "-z": "", "_z": "",
		},
		FoldSuffix:     true,
		LinkFails:      true,
		SuffixedIsFine: true,
		MinLevel:       1,
		MaxLevel:       9,
		DefaultLevel:   6,
		Warning:        filecodec.ExitWarning,
		Links:          filecodec.LinksToFile,
		SkipSuffixed:   true,
		Lacks:          []string{"z", "compress"},
		Abbreviations:  true,
		Compress: func(w io.Writer, level int, header filecodec.Header) (io.WriteCloser, error) {
			writer, err := kgzip.NewWriterLevel(w, level)
			if err != nil {
				return nil, fmt.Errorf("gzip encoder: %w", err)
			}

			// The epoch, not the zero time: the header field is seconds since
			// the epoch, and the writer encodes whatever time it is given.
			writer.Name = header.Name
			writer.ModTime = time.Unix(header.ModTime, 0)

			return writer, nil
		},
		Decompress: func(r io.Reader) (io.ReadCloser, error) {
			reader, err := gzipfile.NewReader(r, filecodec.ErrTrailingGarbage)
			if err != nil {
				return nil, fmt.Errorf("not in gzip format: %w", err)
			}

			return reader, nil
		},
		Original: func(r io.Reader) (filecodec.Header, error) {
			member, err := kgzip.NewReader(r)
			if err != nil {
				return filecodec.Header{}, fmt.Errorf("not in gzip format: %w", err)
			}

			defer func() { _ = member.Close() }() // read-only: a close error carries nothing

			// The zero time is the header's "no time", not an instant.
			original := filecodec.Header{Name: member.Name}
			if !member.ModTime.IsZero() {
				original.ModTime = member.ModTime.Unix()
			}

			return original, nil
		},
		Extra: map[string]filecodec.Extra{
			"n": noName, "no-name": noName,
			"N": name, "name": name,
		},
		Unsupported: []string{
			"ascii", "bits", "license", "list", "lzw", "recursive", "rsyncable", "silent", "suffix", "synchronous",
		},
		Help: helpText,
	}
}

// Run is the gzip command; name is how it was invoked.
func Run(name string, args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int {
	return Format().Run(name, args, stdin, stdout, stderr, version)
}
