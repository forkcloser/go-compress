package unzipcmd

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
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

	if _, final := errors.AsType[exdirError](err); final {
		fmt.Fprintf(stderr, "error:  %v\n", err)

		return ExitUsage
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

	files, missed := selectFiles(opts, reader.File)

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
		return test(opts, name, files, missed, left, stdout)
	case opts.pipe:
		return cautions(stderr, missed, worse(pipe(files, stdout, stderr), left))
	case opts.list:
		// A listing says nothing of a pattern.
		return worse(list(files, stdout, opts.quieter), left)
	default:
		return cautions(stderr, missed, worse(extract(opts, files, stdout, stderr), left))
	}
}

// noArchiveIn is what Info-ZIP says of a file it finds no archive in.
const noArchiveIn = "  End-of-central-directory signature not found.  Either this file is not\n" +
	"  a zipfile, or it constitutes one disk of a multi-part archive.  In the\n" +
	"  latter case the central directory and zipfile comment will be found on\n" +
	"  the last disk(s) of this archive.\n"

// open finds the archive as Info-ZIP does: under its name, then with ".zip"
// added, then with ".ZIP". With none found the status is the last name's
// when something was said of it, and otherwise 9 after one closing line.
func open(archive string, stdout, stderr io.Writer, quiet bool) (string, *zip.ReadCloser, int) {
	suffixes := []string{"", ".zip", ".ZIP"}
	noArchive := false

	for index, suffix := range suffixes {
		name := archive + suffix

		reader, status := try(name, stdout, stderr, quiet)
		if reader != nil {
			return name, reader, ExitOK
		}

		if status != ExitOK && index == len(suffixes)-1 {
			return "", nil, status
		}

		noArchive = noArchive || status == ExitError
	}

	if noArchive {
		fmt.Fprintf(stderr, "unzip:  cannot find zipfile directory in one of %[1]s or\n"+
			"        %[1]s.zip, and cannot find %[1]s.ZIP, period.\n", archive)
	} else {
		fmt.Fprintf(stderr, "unzip:  cannot find or open %[1]s, %[1]s.zip or %[1]s.ZIP.\n", archive)
	}

	return "", nil, ExitArchive
}

// try opens the archive under one name, announced unless quiet. A name that
// is no file is status 0 with nothing said; a file that cannot be opened is
// 9, and one that holds no archive 2, each with what is wrong with it.
func try(name string, stdout, stderr io.Writer, quiet bool) (*zip.ReadCloser, int) {
	if info, err := os.Stat(name); err != nil || info.IsDir() {
		return nil, ExitOK
	}

	reader, err := openReader(name)
	if err != nil && !errors.Is(err, zip.ErrFormat) {
		fmt.Fprintf(stderr, "error:  cannot open zipfile [ %s ]\n        %v\n", name, reason(err))

		return nil, ExitArchive
	}

	if !quiet {
		fmt.Fprintf(stdout, "Archive:  %s\n", name)
	}

	if err != nil {
		// Not announced, it is named with what is wrong with it, and never
		// on the stream a pipe keeps for the members.
		if quiet {
			fmt.Fprintf(stderr, "[%s]\n", name)
		}

		fmt.Fprint(stderr, noArchiveIn)

		return nil, ExitError
	}

	return reader, ExitOK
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
// not: Info-ZIP looks at the excludes after. An exclude has matched once it
// took an entry that was wanted, and the first exclude that matches an
// entry is the one that takes it.
func selectFiles(opts *options, all []*zip.File) ([]*zip.File, unmatched) {
	matched := make([]bool, len(opts.members))
	took := make([]bool, len(opts.excludes))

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

		if !wanted {
			continue
		}

		if by := excluded(opts.excludes, file.Name); by >= 0 {
			took[by] = true
		} else {
			files = append(files, file)
		}
	}

	return files, unmatched{members: without(opts.members, matched), excludes: without(opts.excludes, took)}
}

// without is the patterns that are not marked.
func without(patterns []string, marked []bool) []string {
	var out []string

	for i, pattern := range patterns {
		if !marked[i] {
			out = append(out, pattern)
		}
	}

	return out
}

// unmatched are the patterns that matched nothing: the members', and the
// excludes'.
type unmatched struct {
	members  []string
	excludes []string
}

// cautions writes Info-ZIP's line for each pattern that matched nothing,
// once the entries are done as it does, the members' before the excludes',
// and is the run's status with them: 11 for a member pattern, unless an
// error is worse; an exclude that matched nothing changes no status.
func cautions(out io.Writer, missed unmatched, status int) int {
	for _, pattern := range missed.members {
		fmt.Fprintf(out, "caution: filename not matched:  %s\n", pattern)

		status = worse(status, ExitNoMatch)
	}

	for _, pattern := range missed.excludes {
		fmt.Fprintf(out, "caution: excluded filename not matched:  %s\n", pattern)
	}

	return status
}

// excluded is the first exclude that matches name, or -1.
func excluded(patterns []string, name string) int {
	for i, pattern := range patterns {
		if match(pattern, name) {
			return i
		}
	}

	return -1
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
