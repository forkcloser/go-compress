package unzipcmd

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// Exit statuses, Info-ZIP's.
const (
	ExitOK          = 0
	ExitWarning     = 1
	ExitError       = 2
	ExitPassword    = 5
	ExitArchive     = 9
	ExitUsage       = 10
	ExitNoMatch     = 11
	ExitDisk        = 50
	ExitUnsupported = 81
)

// worse is the status a run ends with out of two, as Info-ZIP settles it:
// an error by its value, over a pattern that matched nothing, over an entry
// skipped for its method, over a warning.
func worse(one, other int) int {
	severity := []int{ExitOK, ExitWarning, ExitUnsupported, ExitNoMatch, ExitError, ExitPassword, ExitDisk}

	if slices.Index(severity, other) > slices.Index(severity, one) {
		return other
	}

	return one
}

// Run is the unzip command: args follow the command name.
func Run(args []string, stdout, stderr io.Writer, version string) int {
	opts, err := parse(args)

	// A test says everything on standard output, as Info-ZIP's does: what is
	// wrong with the command line and with the archive as much as its report.
	if opts.test {
		stderr = stdout
	}

	if err != nil {
		fmt.Fprintf(stderr, "unzip:  %v\n%s", err, helpText)

		return ExitUsage
	}

	if opts.help {
		fmt.Fprintf(stdout, "unzip (forkcloser/go-compress) %s\n%s", version, helpText)

		return ExitOK
	}

	// Of -l, -t and -p Info-ZIP refuses the one pair that cannot both be
	// done.
	if opts.test && opts.pipe {
		fmt.Fprintf(stderr, "error:  -fn or any combination of -c, -l, -p, -t, -u and -v options invalid\n%s", helpText)

		return ExitUsage
	}

	// Of -n and -o together -n is the one, wherever each stands: the one
	// that loses is the one that would have replaced a file.
	if opts.never && opts.overwrite {
		fmt.Fprint(stderr, "caution:  both -n and -o specified; ignoring -o\n")

		opts.overwrite = false
	}

	if opts.archive == "" {
		fmt.Fprint(stderr, helpText)

		return ExitUsage
	}

	// Said before the archive is looked for, as Info-ZIP says it.
	if opts.exdir != "" && (opts.list || opts.test || opts.pipe) {
		fmt.Fprint(stderr, "caution:  not extracting; -d ignored\n")
	}

	return work(opts, stdout, stderr)
}

// work is the run on the archive, the command line settled.
func work(opts *options, stdout, stderr io.Writer) int {
	name, reader, status := open(opts.archive, stdout, stderr, opts.quiet || opts.pipe)
	if reader == nil {
		return status
	}

	defer func() { _ = reader.Close() }()

	// An archive without a member is Info-ZIP's warning and nothing more,
	// whatever was asked of it; under -t on standard output, with the rest
	// of what -t says.
	if len(reader.File) == 0 {
		out := stderr
		if opts.test {
			out = stdout
		}

		fmt.Fprintf(out, "warning [%s]:  zipfile is empty\n", name)

		return ExitWarning
	}

	files, unmatched := selectFiles(opts, reader.File)

	// Members, and none of them left to work on: Info-ZIP's status 11, with
	// no caution when each pattern did match a member that an exclude took.
	left := ExitOK
	if len(files) == 0 {
		left = ExitNoMatch
	}

	// -l gives way to -t and to -p, as in Info-ZIP: asked with one of them,
	// it is the test or the pipe that runs.
	switch {
	case opts.test:
		return test(opts, name, files, unmatched, left, stdout)
	case opts.pipe:
		return cautions(stderr, unmatched, worse(pipe(files, stdout, stderr), left))
	case opts.list:
		// A listing says nothing of a pattern.
		return worse(list(files, stdout, opts.quieter), left)
	default:
		return cautions(stderr, unmatched, worse(extract(opts, files, stdout, stderr), left))
	}
}

// open finds the archive, under its name or with ".zip" added as Info-ZIP
// tries, and announces it unless quiet. A missing or unreadable archive is
// Info-ZIP's status 9.
func open(archive string, stdout, stderr io.Writer, quiet bool) (string, *zip.ReadCloser, int) {
	name := archive

	reader, err := openReader(name)
	if errors.Is(err, fs.ErrNotExist) && !strings.HasSuffix(strings.ToLower(name), ".zip") {
		name += ".zip"
		reader, err = openReader(name)
	}

	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stderr, "unzip:  cannot find or open %s, %s.zip or %s.ZIP.\n", archive, archive, archive)

		return "", nil, ExitArchive
	}

	if err != nil {
		// Not announced, it is named with what is wrong with it, and never
		// on the stream a pipe keeps for the members.
		if quiet {
			fmt.Fprintf(stderr, "[%s]\n", name)
		} else {
			fmt.Fprintf(stdout, "Archive:  %s\n", name)
		}

		fmt.Fprintf(stderr, "  End-of-central-directory signature not found.  Either this file is not\n"+
			"  a zipfile, or it constitutes one disk of a multi-part archive.\n"+
			"unzip:  cannot find zipfile directory in %s (%v).\n", name, err)

		return "", nil, ExitArchive
	}

	if !quiet {
		fmt.Fprintf(stdout, "Archive:  %s\n", name)
	}

	return name, reader, ExitOK
}

// openReader is zip.OpenReader. A name archive/zip calls insecure, when the
// process is set to have them reported, comes with the archive and is no
// error here: what a name may reach is settled where it is extracted.
func openReader(name string) (*zip.ReadCloser, error) {
	reader, err := zip.OpenReader(name)
	if reader != nil && errors.Is(err, zip.ErrInsecurePath) {
		return reader, nil
	}

	return reader, err //nolint:wrapcheck // as OpenReader returns it, for open to word
}

// selectFiles is the entries to work on: those matching a member pattern
// (all, with none given) and no exclude, and the patterns that matched
// nothing. A pattern has matched once a member bears its name, excluded or
// not: Info-ZIP looks at the excludes after.
func selectFiles(opts *options, all []*zip.File) ([]*zip.File, []string) {
	matched := make([]bool, len(opts.members))

	var files []*zip.File

	for _, file := range all {
		wanted := len(opts.members) == 0

		for i, pattern := range opts.members {
			if match(pattern, file.Name) {
				matched[i] = true
				wanted = true

				break
			}
		}

		if wanted && !excluded(opts.excludes, file.Name) {
			files = append(files, file)
		}
	}

	var unmatched []string

	for i, pattern := range opts.members {
		if !matched[i] {
			unmatched = append(unmatched, pattern)
		}
	}

	return files, unmatched
}

// cautions writes Info-ZIP's line for each pattern that matched nothing,
// once the entries are done as it does, and is the run's status with them:
// 11, unless an error is worse.
func cautions(out io.Writer, unmatched []string, status int) int {
	for _, pattern := range unmatched {
		fmt.Fprintf(out, "caution: filename not matched:  %s\n", pattern)

		status = worse(status, ExitNoMatch)
	}

	return status
}

func excluded(patterns []string, name string) bool {
	for _, pattern := range patterns {
		if match(pattern, name) {
			return true
		}
	}

	return false
}

// extract writes the selected entries under the directory, creating it.
func extract(opts *options, files []*zip.File, stdout, stderr io.Writer) int {
	dir := opts.exdir
	if dir == "" {
		dir = "."
	}

	// #nosec G301 -- the directory extracted into is the user's to share: their umask keeps others out, or not
	if err := os.MkdirAll(dir, anyDirectory); err != nil {
		fmt.Fprintf(stderr, "checkdir:  cannot create extraction directory: %s\n           %v\n", dir, reason(err))

		return ExitError
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		fmt.Fprintf(stderr, "checkdir error:  cannot open %s\n", dir)

		return ExitError
	}

	defer func() { _ = root.Close() }()

	run := &extractor{opts: opts, root: root, stdout: stdout, stderr: stderr}

	for _, file := range files {
		run.entry(file)
	}

	// The links before the directories' times: making one changes its
	// directory's.
	run.finishLinks()
	run.finishDirs()

	return run.status
}
