package unzipcmd

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"

	"github.com/forkcloser/go-compress/internal/ziptime"
)

// list is -l: Info-ZIP's short listing, each entry's time in the zone of
// whoever lists it; one with the DOS fields alone has no other zone, and
// reads as stored, a date no calendar has too. After an entry's line comes
// its comment, displayed as the archive's is and never paused, unless -q:
// what the file has of it, for the header the file ends in the comment of.
// Asked to be quieter, it is
// the entries' lines alone, without the heading and the totals. A listing
// that is not whole, its directory having stopped before its end, has no
// totals either. Info-ZIP reads every header of the directory on the way,
// and says of one that its zip64 field is too short before its member's
// line, a warning, whether the member is listed or not: that status.
func (a *archive) list(opts *options, files []*zip.File, stdout, stderr io.Writer, whole bool) int {
	around := stdout
	if opts.quieter {
		around = io.Discard
	}

	fmt.Fprint(around, "  Length      Date    Time    Name\n---------  ---------- -----   ----\n")

	var total uint64

	status := ExitOK

	for headers := (&reading{headers: a.File, asked: files, short: a.short}); !headers.done(); {
		file, earned := headers.next(stderr)
		status = worse(status, earned)

		if file == nil {
			continue
		}

		shown := ziptime.Stored(&file.FileHeader)

		if universal, ok := ziptime.Universal(&file.FileHeader); ok {
			when := universal.Local() //nolint:gosmopolitan // a listing is read in the zone of whoever asks for it
			shown = ziptime.Fields{
				Year: when.Year(), Month: int(when.Month()), Day: when.Day(), Hour: when.Hour(), Minute: when.Minute(),
			}
		}

		total += file.UncompressedSize64

		fmt.Fprintf(stdout, "%9d  %02d-%02d-%04d %02d:%02d   %s\n", file.UncompressedSize64,
			shown.Month, shown.Day, shown.Year, shown.Hour, shown.Minute, file.Name)

		if !opts.quiet {
			cut := a.fault.comment && file == a.File[len(a.File)-1]
			remark{text: []byte(file.Comment), cut: cut}.display(stdout, stderr, false)
		}
	}

	if whole {
		fmt.Fprint(around, "---------                     -------\n")
		fmt.Fprintf(around, "%9d                     %d file%s\n", total, len(files), plural(len(files)))
	}

	return status
}

// test is -t: every entry read through, its CRC checked at its end. An
// entry set aside is no error: it is counted apart from the entries
// tested, and the status says so once nothing worse did. A pattern
// that matched nothing is an error here, in the summary's words; left is
// the status when the patterns and excludes left nothing to test. A run
// given a pattern or an exclude counts the files it tested in its summary,
// whatever they matched, as Info-ZIP does. A directory that no end record
// follows is a warning, which the summary calls a warning-error. Asked to be
// quieter, a test says what is wrong and no summary: the status is the same.
func test(
	opts *options, name string, files []*zip.File, found *archive, missed unmatched, left int, stdout io.Writer,
) int {
	stopped := found.fault
	status := ExitOK
	tested, unsupported := 0, 0
	quiet := opts.quiet

	summary := stdout
	if opts.quieter {
		summary = io.Discard
	}

	for file := range found.read(found.through(files, stdout, &status), stdout, &status) {
		err := found.copyContent(io.Discard, file)

		switch skip := skipped(stdout, file.Name, err, quiet); {
		case skip == ExitUnsupported:
			unsupported++
		case skip != ExitOK:
			status = worse(status, skip)
		default:
			result := verdict(stdout, file.Name, err, quiet)
			if result == ExitOK {
				tested++
			}

			status = worse(status, result)
		}
	}

	status = stopped.noted(stdout, report, worse(cautions(stdout, missed, status), stopped.status))

	return summed(summary, opts, name, status, left, tested, unsupported)
}

// summed is the summary a test closes on, and the status it ends with:
// status is what the entries and the archive earned, left what the patterns
// and excludes did when they left nothing to test.
func summed(summary io.Writer, opts *options, name string, status, left, tested, unsupported int) int {
	switch {
	case status == ExitOK && left != ExitOK:
		fmt.Fprintf(summary, "Caution:  zero files tested in %s.\n", name)

		status = left
	case status == ExitWarning:
		fmt.Fprintf(summary, "At least one warning-error was detected in %s.\n", name)

		status = worse(status, left)
	case status != ExitOK:
		fmt.Fprintf(summary, "At least one error was detected in %s.\n", name)
	case unsupported == 0 && len(opts.members) == 0 && len(opts.excludes) == 0:
		fmt.Fprintf(summary, "No errors detected in compressed data of %s.\n", name)
	case tested == 0:
		fmt.Fprintf(summary, "Caution:  zero files tested in %s.\n", name)
	default:
		fmt.Fprintf(summary, "No errors detected in %s for the %d file%s tested.\n", name, tested, plural(tested))
	}

	if unsupported > 0 {
		fmt.Fprintf(summary, "%d file%s skipped because of unsupported compression or encoding.\n",
			unsupported, plural(unsupported))

		status = worse(status, ExitUnsupported)
	}

	return status
}

// verdict says what a test found of a member's data, which was read to
// its end or to that error, and is the status that earns.
func verdict(out io.Writer, name string, err error, quiet bool) int {
	line := fmt.Sprintf("%11s: %-22s  ", "testing", name)
	status := ExitOK

	// Data that needed another number of bytes than it has is said first,
	// and then what its CRC says, on the line that began: nothing, after
	// an error.
	if fit, ok := errors.AsType[*misfit](err); ok {
		if !quiet {
			fmt.Fprint(out, line)
		}

		fmt.Fprint(out, fit.said(quiet, name))

		if status, line, err = fit.status(), "", fit.sum; status == ExitError {
			return status
		}
	}

	switch {
	case errors.Is(err, errUnknown):
		if !quiet {
			fmt.Fprint(out, line)
		}

		fmt.Fprintf(out, "%s:  %v\n", name, err)

		return ExitWarning
	case errors.Is(err, errCRC) && quiet:
		fmt.Fprintf(out, damagedQuietly, name, err)
	case errors.Is(err, errInflate) && quiet:
		fmt.Fprintf(out, uninflatedQuietly, err, name)
	case errors.Is(err, errInflate):
		fmt.Fprint(out, line)
		fmt.Fprintf(out, uninflated, note(err), err)
	case err != nil:
		fmt.Fprintf(out, "%s %v\n", line, err)
	default:
		if !quiet {
			fmt.Fprintf(out, "%s OK\n", line)
		}

		return status
	}

	return ExitError
}

func plural(count int) string {
	if count == 1 {
		return ""
	}

	return "s"
}

// pipe is -p: the files' content to standard output, nothing else; a
// damaged entry is reported in the words extraction and -t use.
func pipe(files []*zip.File, found *archive, stdout, stderr io.Writer) int {
	status := ExitOK

	for file := range found.read(found.through(files, stderr, &status), stderr, &status) {
		err := found.copyContent(stdout, file)

		if fit, ok := errors.AsType[*misfit](err); ok {
			fmt.Fprint(stderr, fit.said(true, file.Name))

			status, err = worse(status, fit.status()), fit.sum
		}

		if err == nil {
			continue
		}

		if errors.Is(err, errUnknown) {
			fmt.Fprintf(stderr, "%s:  %v\n", file.Name, err)

			status = worse(status, ExitWarning)

			continue
		}

		// -p is quiet: the line for a method is not written.
		if skip := skipped(stderr, file.Name, err, true); skip != ExitOK {
			status = worse(status, skip)

			continue
		}

		switch {
		case errors.Is(err, errCRC):
			fmt.Fprintf(stderr, damagedQuietly, file.Name, err)
		case errors.Is(err, errInflate):
			fmt.Fprintf(stderr, uninflatedQuietly, err, file.Name)
		default:
			fmt.Fprintf(stderr, "%s:  %v\n", file.Name, err)
		}

		status = worse(status, ExitError)
	}

	return status
}
