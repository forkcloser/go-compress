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
	ExitFormat      = 3
	ExitPassword    = 5
	ExitArchive     = 9
	ExitUsage       = 10
	ExitNoMatch     = 11
	ExitDisk        = 50
	ExitEnd         = 51
	ExitUnsupported = 81
)

// worse is the status a run ends with out of two, as Info-ZIP settles it:
// an error by its value, over a pattern that matched nothing, over an entry
// set aside, over a warning.
func worse(one, other int) int {
	severity := []int{
		ExitOK, ExitWarning, ExitUnsupported, ExitNoMatch, ExitError, ExitFormat, ExitPassword, ExitDisk, ExitEnd,
	}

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

	return each(opts, stdout, stderr)
}

// work is the run on one archive, found and announced under name: what was
// asked of its members, and the higher of the status that ends with and the
// one the archive's end record earned. An archive whose directory is not
// found has no member to ask anything of.
func work(opts *options, name string, found *archive, stdout, stderr io.Writer) int {
	defer func() { _ = found.file.Close() }()

	if found.Reader == nil {
		return found.status
	}

	return max(found.status, members(opts, name, found, stdout, stderr))
}

// members is what was asked of an archive's members: those of the headers
// that read, when the directory stopped before its end.
func members(opts *options, name string, found *archive, stdout, stderr io.Writer) int {
	all, stopped := found.File, found.fault

	// An archive without a member is Info-ZIP's warning and nothing more,
	// whatever was asked of it; under -t on standard output, with the rest
	// of what -t says.
	if len(all) == 0 && stopped.status == ExitOK {
		out := stderr
		if opts.test {
			out = stdout
		}

		fmt.Fprintf(out, "warning [%s]:  zipfile is empty\n", name)

		return ExitWarning
	}

	files, missed := selectFiles(opts, all)

	// Members, and none of them left to work on: Info-ZIP's status 11, with
	// no caution when each pattern did match a member that an exclude took.
	left := ExitOK
	if len(files) == 0 {
		left = ExitNoMatch
	}

	found.asks = !opts.test && !opts.overwrite

	// -l gives way to -t and to -p, as in Info-ZIP: asked with one of them,
	// it is the test or the pipe that runs.
	switch {
	case opts.test:
		return test(opts, name, files, found, missed, left, stdout)
	case opts.pipe:
		return stopped.noted(stderr, report, cautions(stderr, missed,
			worse(worse(pipe(files, found, stdout, stderr), left), stopped.status)))
	case opts.list && stopped.status != ExitOK:
		// A listing ends where its directory does: no totals, and the
		// status of what stopped it, whatever the patterns left.
		found.list(files, stdout, stderr, opts.quieter, false)
		stopped.say(stderr)

		return stopped.status
	case opts.list:
		// A listing says nothing of a pattern.
		return stopped.noted(stderr, "", worse(found.list(files, stdout, stderr, opts.quieter, true), left))
	default:
		return stopped.noted(stderr, report, cautions(stderr, missed,
			worse(worse(extract(opts, files, found, stdout, stderr), left), stopped.status)))
	}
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
func extract(opts *options, files []*zip.File, found *archive, stdout, stderr io.Writer) int {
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

	run := &extractor{opts: opts, found: found, root: root, stdout: stdout, stderr: stderr}

	for file := range found.read(found.through(files, stderr, &run.status), stderr, &run.status) {
		run.entry(file)
	}

	// The links before the directories' times: making one changes its
	// directory's.
	run.finishLinks()
	run.finishDirs()

	return run.status
}
