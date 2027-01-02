package unzipcmd

// The archives a run works on: what the archive's name stands for, how each
// name is tried, and what is said of them all at the end.

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/forkcloser/go-xos"

	"github.com/forkcloser/go-compress/internal/inflate"
)

// noArchiveIn is what Info-ZIP says of a file it finds no archive in.
const noArchiveIn = "  End-of-central-directory signature not found.  Either this file is not\n" +
	"  a zipfile, or it constitutes one disk of a multi-part archive.  In the\n" +
	"  latter case the central directory and zipfile comment will be found on\n" +
	"  the last disk(s) of this archive.\n"

// What Info-ZIP says of a zip64 end record that is not where its locator
// says: found before the locator, and found at neither place.
const (
	recordElsewhere = "error: End-of-centdir-64 signature not where expected (prepended bytes?)\n" +
		"  (attempting to process anyway)\n"
	noRecord64 = "fatal error: read failure while seeking for End-of-centdir-64 signature.\n" +
		"  This zipfile is corrupt.\n"
)

// archive is an archive opened: its members, none when its directory is
// not found; the file they are read from; its end record and where that
// puts the directory; what stopped the reading of the directory before its
// end; the status the end record and the directory's place earn before any
// member is looked at; which headers of the directory have a zip64 field
// that is too short; where the directory puts each member's local
// header and where the header was found, once one was asked for, with how
// far every offset is moved now, and how far it was before that was
// undone; and what inflates its members' data, one after the other, with
// the window that data is written from.
type archive struct {
	*zip.Reader

	file   *os.File
	end    ending
	found  located
	fault  fault
	status int
	length int64
	short  []int
	places map[*zip.File]int64
	heads  map[*zip.File]int64
	worked int

	moved, undone int64

	// asks is whether Info-ZIP asks before it writes a member that needs
	// VMS to extract: when it does not test, and was not told to replace
	// files.
	asks bool

	inflater *inflate.Reader
	window   []byte
}

// What a name tried is.
const (
	sound     = iota // an archive, opened and announced: the one that is given
	absent           // no file: nothing is said
	directory        // a directory: nothing is said
	unopened         // a file that cannot be opened, which is said
	hollow           // a file that holds no archive, which is said
)

// tally is the names of a run by how each ended, as Info-ZIP's closing
// lines count them.
type tally struct {
	won, warned, lost, missed, directories int
}

// add counts an archive that was worked on, by the status it ended with.
func (t *tally) add(status int) {
	switch status {
	case ExitOK:
		t.won++
	case ExitWarning:
		t.warned++
	default:
		t.lost++
	}
}

// each is the run on every archive the name stands for, as Info-ZIP's
// process_zipfiles goes: each name tried once, an empty line after an
// archive that another name follows; a lone name that is no archive tried
// again with ".zip" and with ".ZIP"; the highest status of them all; and
// for a pattern the count of how they ended, but under -p or three -q.
func each(opts *options, stdout, stderr io.Writer) int {
	quiet := opts.quiet || opts.pipe
	names := candidates(opts.archive)

	var (
		count  tally
		status int
		parted bool
		empty  bool
	)

	for _, name := range names {
		if parted && !quiet {
			fmt.Fprintln(stdout)
		}

		found, kind := try(opts, name, stdout, stderr)
		parted = found != nil
		empty = empty || kind == hollow

		switch {
		case found != nil:
			ended := work(opts, name, found, stdout, stderr)
			count.add(ended)
			status = max(status, ended)
		case kind == directory:
			count.directories++
		default:
			count.missed++
			status = max(status, ExitArchive)
		}
	}

	if count.won+count.warned+count.lost == 0 && count.missed+count.directories == 1 {
		count, status = again(opts, names[0], empty, stdout, stderr)
	}

	if wild(opts.archive) && !opts.pipe && !opts.quietest {
		count.close(stderr, !opts.test || !opts.quieter)
	}

	return status
}

// again looks for a lone name that was no archive under that name with
// ".zip" added, then with ".ZIP". When the last is no file one line closes,
// but under three -q, which says whether a file was found that holds no
// archive, and the status is 9; when it is a file, the status is what that
// file earned, 2 when it holds no archive. Under -p the line is written,
// where Info-ZIP ends 9 without a word.
func again(opts *options, name string, empty bool, stdout, stderr io.Writer) (tally, int) {
	tried := name + ".zip"

	var count tally

	found, kind := try(opts, tried, stdout, stderr)
	if found == nil {
		if kind == directory {
			count.directories++
		}

		empty = empty || kind == hollow
		tried = name + ".ZIP"

		found, kind = try(opts, tried, stdout, stderr)
	}

	switch {
	case found != nil:
		ended := work(opts, tried, found, stdout, stderr)
		count.add(ended)

		return count, ended
	case kind == hollow:
		count.lost++

		return count, ExitError
	case kind == unopened:
		return count, ExitArchive
	case kind == directory:
		count.directories++
	}

	switch {
	case opts.quietest:
	case empty:
		fmt.Fprintf(stderr, "unzip:  cannot find zipfile directory in one of %[1]s or\n"+
			"        %[1]s.zip, and cannot find %[2]s, period.\n", opts.archive, tried)
	default:
		fmt.Fprintf(stderr, "unzip:  cannot find or open %[1]s, %[1]s.zip or %[2]s.\n", opts.archive, tried)
	}

	return count, ExitArchive
}

// close writes Info-ZIP's count of how the names a pattern stood for
// ended, after an empty line when parted, unless one archive, sound, was
// all of them.
func (t *tally) close(out io.Writer, parted bool) {
	plural := func(n int, one, many string) string {
		if n == 1 {
			return one
		}

		return many
	}

	if parted && (t.missed+t.lost+t.warned > 0 || t.won != 1) {
		fmt.Fprintln(out)
	}

	if t.won > 1 || t.won == 1 && t.directories+t.missed+t.lost+t.warned > 0 {
		fmt.Fprintf(out, "%d archive%s successfully processed.\n", t.won, plural(t.won, " was", "s were"))
	}

	if t.warned > 0 {
		fmt.Fprintf(out, "%d archive%s had warnings but no fatal errors.\n", t.warned, plural(t.warned, "", "s"))
	}

	if t.lost > 0 {
		fmt.Fprintf(out, "%d archive%s had fatal errors.\n", t.lost, plural(t.lost, "", "s"))
	}

	if t.missed > 0 {
		fmt.Fprintf(out, "%d file%s had no zipfile directory.\n", t.missed, plural(t.missed, "", "s"))
	}

	switch {
	case t.directories == 1:
		fmt.Fprint(out, "1 \"zipfile\" was a directory.\n")
	case t.directories > 1:
		fmt.Fprintf(out, "%d \"zipfiles\" were directories.\n", t.directories)
	}

	if t.won+t.lost+t.warned == 0 {
		fmt.Fprint(out, "No zipfiles found.\n")
	}
}

// try opens the archive under one name, announced unless quiet or under
// -p, with the comment of its end record after its name, as Info-ZIP
// displays it. With none
// opened it says what the name is: a name that is no file, or is a
// directory, with nothing said; a file that cannot be opened, or that
// holds no archive, with what is wrong with it. Of an archive opened it says
// what Info-ZIP says of an end record that is not where it should be, the
// zip64 one first, named when the archive was not announced.
func try(opts *options, name string, stdout, stderr io.Writer) (*archive, int) {
	quiet := opts.quiet || opts.pipe

	info, err := os.Stat(name)
	if err != nil {
		return nil, absent
	}

	if info.IsDir() {
		return nil, directory
	}

	found, comment, err := open(name)
	if err != nil && !errors.Is(err, zip.ErrFormat) {
		fmt.Fprintf(stderr, "error:  cannot open zipfile [ %s ]\n        %v\n", name, reason(err))

		return nil, unopened
	}

	// Info-ZIP finds a comment cut short as it displays it, and not
	// otherwise.
	displayed := ExitOK

	if !quiet {
		fmt.Fprintf(stdout, "Archive:  %s\n", name)

		displayed = comment.archived(stdout, stderr, !opts.list && !opts.test)
	}

	if err != nil {
		// Not announced, it is named with what is wrong with it, and never
		// on the stream a pipe keeps for the members.
		if quiet {
			fmt.Fprintf(stderr, "[%s]\n", name)
		}

		said := noArchiveIn
		if errors.Is(err, errNoRecord64) {
			said = noRecord64
		}

		fmt.Fprint(stderr, said)

		return nil, hollow
	}

	if found.end.elsewhere {
		if quiet {
			fmt.Fprintf(stderr, "[%s]\n", name)
		}

		fmt.Fprint(stderr, recordElsewhere)
	}

	found.status = worse(found.end.misplaced(stderr, name, found.found), displayed)

	return found, sound
}

// open is the archive in a file; the file is closed when it holds none. A
// file with an end record holds one: when archive/zip refuses its
// directory, or reads another end record's, the members are those of the
// headers that read, and none when the directory is not where it is looked
// for. A directory archive/zip
// reads can still hold another number of headers than its zip64 end record
// counts, or end where no end record begins. With the archive comes the
// comment of its end record, and it comes alone from a file whose end
// record has a zip64 locator that leads to no record.
func open(name string) (*archive, remark, error) {
	file, err := xos.Open(name)
	if err != nil {
		return nil, remark{}, err //nolint:wrapcheck // said with the name by the caller, the system's reason alone
	}

	info, err := file.Stat()
	if err != nil {
		_ = file.Close()

		return nil, remark{}, err //nolint:wrapcheck // said with the name by the caller, the system's reason alone
	}

	found := &archive{file: file, length: info.Size()}

	reader, err := newReader(file, info.Size())
	if err != nil && !refused(err) {
		_ = file.Close()

		return nil, remark{}, err // said with the name by the caller: a file that does not read
	}

	var lacking error

	// A locator that leads to no record is no archive to Info-ZIP, in a
	// file archive/zip reads by its plain end record too.
	found.end, lacking = readEnding(file, info.Size())

	switch {
	case errors.Is(lacking, errNoRecord64):
		_ = file.Close()

		return nil, found.end.comment, lacking
	case lacking != nil && err != nil:
		_ = file.Close()

		return nil, remark{}, lacking
	}

	found.found = found.end.directory(file)

	switch {
	case found.found.lost || found.found.before:
	case err == nil && !found.end.covers:
		// archive/zip takes every count in sixteen bits, and looks at nothing
		// after the last header.
		after := found.found.at
		for _, member := range reader.File {
			after += headerLength + int64(len(member.Name)) + int64(len(member.Extra)) + int64(len(member.Comment))
		}

		found.Reader, found.fault = reader, found.end.ended(file, uint64(len(reader.File)), after)
	default:
		if found.Reader, found.fault, err = found.end.salvage(file, found.found); err != nil {
			_ = file.Close()

			return nil, remark{}, zip.ErrFormat
		}
	}

	found.terminate()
	found.number()

	return found, found.end.comment, nil
}

// terminate ends each member's name at its first NUL byte, where a name
// ends to Info-ZIP: in what is listed, matched and created alike.
func (a *archive) terminate() {
	if a.Reader == nil {
		return
	}

	for _, member := range a.File {
		member.Name, _, _ = strings.Cut(member.Name, "\x00")
	}
}

// refused reports whether an error of archive/zip is of what the file
// holds, not of reading it: the end of the file is one of those, plain when
// the directory runs to it.
func refused(err error) bool {
	return errors.Is(err, zip.ErrFormat) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}

// newReader is zip.NewReader. A name archive/zip calls insecure, when the
// process is set to have them reported, comes with the archive and is no
// error here: what a name may reach is settled where it is extracted.
func newReader(file io.ReaderAt, size int64) (*zip.Reader, error) {
	reader, err := zip.NewReader(file, size)
	if reader != nil && errors.Is(err, zip.ErrInsecurePath) {
		return reader, nil
	}

	return reader, err //nolint:wrapcheck // as NewReader returns it, for the caller to word
}

// wild reports whether Info-ZIP takes the archive's name for a pattern: it
// holds a "*", a "?" or a "[" that no backslash stands before. Where the
// backslash separates the elements of a path it stands before nothing.
func wild(name string) bool {
	for i := 0; i < len(name); i++ {
		switch name[i] {
		case '\\':
			if filepath.Separator != '\\' {
				i++
			}
		case '*', '?', '[':
			return true
		}
	}

	return false
}

// candidates is the names the archive's name stands for, as Info-ZIP's
// do_wild gives them: the name itself when it is no pattern; otherwise the
// entries of its directory that its last element stands for, in the order
// the directory gives them, and the name itself when there is none or the
// directory cannot be read. Only the last element is a pattern.
func candidates(name string) []string {
	if !wild(name) {
		return []string{name}
	}

	separators := "/"
	if filepath.Separator == '\\' {
		separators = `/\:`
	}

	cut := strings.LastIndexAny(name, separators) + 1
	within, pattern := name[:cut], name[cut:]

	var found []string

	for _, entry := range entries(within) {
		if stands(pattern, entry) {
			found = append(found, within+entry)
		}
	}

	if len(found) == 0 {
		return []string{name}
	}

	return found
}

// entries is the names in a directory, the one the command runs in for the
// empty name, in the order the system gives them and unsorted: that is the
// order Info-ZIP works in. A directory that cannot be read has none.
func entries(dir string) []string {
	if dir == "" {
		dir = "."
	}

	file, err := xos.Open(dir)
	if err != nil {
		return nil
	}

	defer func() { _ = file.Close() }()

	names, _ := file.Readdirnames(-1)

	return names
}

// stands reports whether the pattern stands for a name of its directory,
// as Info-ZIP's build for the system has it. A name that begins with "." is
// found only by a pattern that does. Where the backslash separates, there
// is no such rule, letters match in either case, and a name without a "."
// is matched with one at its end, so that "*.*" finds it.
func stands(pattern, name string) bool {
	if filepath.Separator == '\\' {
		if !strings.Contains(name, ".") {
			name += "."
		}

		return match(strings.ToLower(pattern), strings.ToLower(name))
	}

	if strings.HasPrefix(name, ".") && !strings.HasPrefix(pattern, ".") {
		return false
	}

	return match(pattern, name)
}
