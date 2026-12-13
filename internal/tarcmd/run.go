package tarcmd

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/forkcloser/go-xos"

	"github.com/forkcloser/go-compress/internal/codec"
)

// Exit statuses, GNU tar's, but for a usage error's.
const (
	ExitOK = 0
	// ExitChanged is a tree that changed while it was archived: every
	// member is in the archive, and one of them is not what the tree holds.
	ExitChanged = 1
	ExitError   = 2
	ExitUsage   = 64
)

const helpText = `Usage: tar [OPTION...] [FILE]...
A tar archiver for the rig: GNU tar's grammar for the options the rig uses.

Main operation mode:
  -c, --create               create a new archive
  -t, --list                 list the contents of an archive
  -x, --extract, --get       extract files from an archive

Common options:
  -f, --file=ARCHIVE         use archive file ARCHIVE ("-" for standard input or output)
  -C, --directory=DIR        change to directory DIR
  -v, --verbose              verbosely list files processed
  -T, --files-from=FILE      get names to extract or create from FILE
      --strip-components=N   strip N leading components from file names on extraction
      --no-recursion         avoid descending automatically in directories
      --recursion            recurse into directories (default)
      --sort=ORDER           directory sorting order: none (default) or name
      --exclude=PATTERN      exclude files matching PATTERN, a wildcard
  -P, --absolute-names       don't strip leading '/'s or refuse '..' in file names

Compression:
  -a, --auto-compress        use archive suffix to determine the compression program
  -j, --bzip2                filter the archive through bzip2 (reading only)
  -J, --xz                   filter the archive through xz
  -z, --gzip, --gunzip, --ungzip
                             filter the archive through gzip
      --zstd                 filter the archive through zstd
      --lz4                  filter the archive through lz4
  -I, --use-compress-program=PROG
                             filter through PROG (must accept -d); a known
                             compressor (zstd, zstdmt, unzstd, gzip, xz, ...)
                             is its built-in codec

Attributes:
      --format=FORMAT        archive format: ustar, posix (pax) or gnu
      --posix                same as --format=posix
      --group=NAME[:GID]     force NAME as group for added files
      --owner=NAME[:UID]     force NAME as owner for added files
      --mtime=DATE           set mtime for added files from DATE
      --numeric-owner        always use numbers for user/group names
  -m, --touch                don't extract file modified time
  -p, --preserve-permissions, --same-permissions
                             extract information about file permissions
      --no-same-permissions  apply the user's umask when extracting permissions
      --no-same-owner        extract files as yourself (always)
      --delay-directory-restore
                             delay setting modification times and permissions of
                             extracted directories until the end of extraction
                             (always)
      --no-delay-directory-restore
                             accepted: they are set at the end all the same

Other:
      --force-local          archive file is local even if it has a colon (always)
      --help                 give this help
      --version              print program version
`

// Run is the tar command: args are the arguments after the command name,
// stdin and stdout are the archive when -f names "-" or is absent, stderr
// takes the diagnostics. The result is the exit status.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int {
	opts, err := parse(args)
	if err != nil {
		fmt.Fprintf(stderr, "tar: %v\nTry 'tar --help' for more information.\n", err)

		return ExitUsage
	}

	opts.wide = utf8Locale()

	var (
		failed, changed bool
		told            = &lines{to: stdout}
	)

	switch {
	case opts.help:
		fmt.Fprint(told, helpText)
	case opts.version:
		fmt.Fprintf(told, "tar (forkcloser/go-compress) %s\n", version)
	case opts.mode == modeCreate:
		failed, changed, err = create(opts, stdin, told, stderr)
	case opts.mode == modeExtract:
		failed, err = extract(opts, stdin, told, stderr)
	case opts.mode == modeList:
		failed, err = list(opts, stdin, told, stderr)
	}

	if told.err != nil {
		fmt.Fprintf(stderr, "tar: standard output: Cannot write: %v\n", errReason(told.err))

		failed = true
	}

	if err != nil {
		if child, ok := errors.AsType[*childError](err); ok {
			err = child
		}

		fmt.Fprintf(stderr, "tar: %v\ntar: Error is not recoverable: exiting now\n", err)

		return ExitError
	}

	if failed {
		fmt.Fprintln(stderr, "tar: Exiting with failure status due to previous errors")

		return ExitError
	}

	if changed {
		return ExitChanged
	}

	return ExitOK
}

// lines is the standard output as tar's user reads it: a listing, -v's
// names, the help. It keeps the first failure for Run to report, which the
// many places that write a line do not each look at; nothing is written
// after it.
type lines struct {
	to  io.Writer
	err error
}

func (l *lines) Write(data []byte) (int, error) {
	if l.err != nil {
		return 0, l.err
	}

	var n int

	n, l.err = l.to.Write(data)

	return n, l.err
}

// createWrap is the compression a created archive gets: the option's, or the
// name's under -a, or none.
func createWrap(opts *options) compression {
	if opts.compression != compressAuto {
		return opts.compression
	}

	if opts.autoCompress && opts.archive != "" && opts.archive != "-" {
		return bySuffix(opts.archive)
	}

	return compressNone
}

// archivePermissions is a new archive's mode, before the umask.
const archivePermissions = 0o666

// create writes the archive to the -f file, or to stdout. Its results are
// whether a member failed and whether one changed as it was read.
func create(opts *options, stdin io.Reader, stdout *lines, stderr io.Writer) (failed, changed bool, err error) {
	// On stdout, the archive, whose writer reports its own failure; the
	// names go where they do not corrupt it.
	out, verbose := stdout.to, stderr

	var file *os.File

	if opts.archive != "" && opts.archive != "-" {
		// For writing only: opened for reading too, a fifo does not wait for
		// its reader and the archive is lost with the process, and a file
		// its owner may only write is refused.
		created, createErr := xos.OpenFile(opts.archive, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, archivePermissions)
		if createErr != nil {
			return false, false, fmt.Errorf("%s: Cannot open: %w", opts.archive, errReason(createErr))
		}

		defer func() { _ = created.Close() }() // the explicit close below is the one that reports

		file, out, verbose = created, created, stdout
	}

	compressor, err := openWriter(createWrap(opts), opts.program, out)
	if errors.Is(err, codec.ErrDestination) {
		// The first bytes of a compressed archive, written as it is opened.
		return false, false, cannotWrite(opts, err)
	}

	if err != nil {
		return false, false, err
	}

	archiver := &creator{
		opts: opts, writer: tar.NewWriter(compressor), stdin: stdin, verbose: verbose, stderr: stderr,
		// The owners as the entry has them: no names under --numeric-owner.
		lines:   longLines{out: verbose, wide: opts.wide},
		archive: regular(out),
		alone:   len(opts.members) == 1 && opts.members[0].list == "",
	}

	for _, m := range opts.members {
		if err := archiver.addMember(m); err != nil {
			return archiver.failed, archiver.changed, err
		}
	}

	if err := archiver.writer.Close(); err != nil {
		return archiver.failed, archiver.changed, cannotWrite(opts, err)
	}

	if err := compressor.Close(); err != nil {
		return archiver.failed, archiver.changed, cannotWrite(opts, err)
	}

	if file != nil {
		if err := file.Close(); err != nil {
			return archiver.failed, archiver.changed, fmt.Errorf("%s: Cannot close: %w", opts.archive, errReason(err))
		}
	}

	return archiver.failed, archiver.changed, nil
}

// regular is what out is written to when that is a regular file, the -f
// file or a redirected standard output, and nil otherwise: a pipe or a
// terminal is no member of any tree.
func regular(out io.Writer) os.FileInfo {
	file, ok := out.(*os.File)
	if !ok {
		return nil
	}

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}

	return info
}

// openArchive opens the archive to read, -f's file or stdin, through the
// decompressor the options or the magic name. The second result releases
// the file, when there is one.
func openArchive(opts *options, stdin io.Reader) (io.ReadCloser, func(), error) {
	source := stdin
	release := func() {}

	if opts.archive != "" && opts.archive != "-" {
		file, err := xos.Open(opts.archive)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: Cannot open: %w", opts.archive, errReason(err))
		}

		source = file
		release = func() { _ = file.Close() } // read-only: a close error carries nothing
	}

	reader, err := openReader(opts.compression, opts.program, opts.zstdWindow, source)
	if err != nil {
		release()

		return nil, nil, fmt.Errorf("%s: %w", archiveName(opts), err)
	}

	return reader, release, nil
}

func extract(opts *options, stdin io.Reader, stdout, stderr io.Writer) (bool, error) {
	members, err := newSelection(opts.members, stdin)
	if err != nil {
		return false, err
	}

	reader, release, err := openArchive(opts, stdin)
	if err != nil {
		return false, err
	}

	defer release()

	rootDir, base, err := extractionRoot(opts)
	if err != nil {
		return false, err
	}

	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return false, fmt.Errorf("%s: Cannot open: %w", rootDir, errReason(err))
	}

	defer func() { _ = root.Close() }() // a directory handle: a close error carries nothing

	unpacker := &extractor{
		opts: opts, members: members, root: root, base: base, stdout: stdout, stderr: stderr,
		lines: longLines{out: stdout, numeric: opts.numericOwner, wide: opts.wide},
	}

	if err := unpacker.extract(tar.NewReader(reader)); err != nil {
		return unpacker.failed, err
	}

	if err := finish(opts, reader); err != nil {
		return unpacker.failed, err
	}

	return unpacker.failed, nil
}

// extractionRoot is the directory extraction is confined to: -C's, or under
// -P the file system root of -C's volume, the names then resolved against
// -C's absolute path (the second result).
func extractionRoot(opts *options) (rootDir, base string, err error) {
	if !opts.absoluteNames {
		return opts.dir, "", nil
	}

	// The directory the system finds, not the one the name spells: the
	// names are resolved against it by their spelling.
	base, err = fromRoot(opts.dir)
	if err == nil {
		base, err = filepath.EvalSymlinks(base)
	}

	if err != nil {
		return "", "", fmt.Errorf("%s: Cannot open: %w", opts.dir, errReason(err))
	}

	return filepath.VolumeName(base) + string(filepath.Separator), base, nil
}

// fromRoot is dir as an absolute path with nothing shortened. Not
// filepath.Abs: the working directory may be named through a symbolic link,
// and a ".." after it is then not the directory the name spells.
func fromRoot(dir string) (string, error) {
	if filepath.IsAbs(dir) {
		return dir, nil
	}

	// Relative to a drive, or to the root of one: the system resolves
	// these by their spelling.
	if filepath.VolumeName(dir) != "" || dir != "" && os.IsPathSeparator(dir[0]) {
		return filepath.Abs(dir) //nolint:wrapcheck // worded by the caller
	}

	cwd, err := os.Getwd()
	if err != nil {
		return "", err //nolint:wrapcheck // worded by the caller
	}

	return under(cwd, dir), nil
}

func list(opts *options, stdin io.Reader, stdout, stderr io.Writer) (bool, error) {
	members, err := newSelection(opts.members, stdin)
	if err != nil {
		return false, err
	}

	reader, release, err := openArchive(opts, stdin)
	if err != nil {
		return false, err
	}

	defer release()

	printer := &lister{opts: opts, members: members, stdout: stdout, stderr: stderr}

	if err := printer.list(tar.NewReader(reader)); err != nil {
		return printer.failed, err
	}

	if err := finish(opts, reader); err != nil {
		return printer.failed, err
	}

	return printer.failed, nil
}
