package tarcmd

import (
	"archive/tar"
	"fmt"
	"io"
	"strconv"
)

// ugsWidth is the width GNU tar starts the "user/group size" columns at and
// widens as entries demand, so a listing's columns stay aligned.
const ugsWidth = 19

// lister prints an archive's entries, names only or the long form of -tv.
type lister struct {
	opts    *options
	members *selection
	stdout  io.Writer
	stderr  io.Writer
	failed  bool
}

func (l *lister) list(reader *tar.Reader) error {
	lines := longLines{out: l.stdout, numeric: l.opts.numericOwner, wide: l.opts.wide}

	for first := true; ; first = false {
		header, err := next(reader)
		if isEOF(err) {
			break
		}

		if err != nil {
			return archiveError(archiveName(l.opts), first, err)
		}

		if header.Typeflag == tar.TypeXGlobalHeader || !l.members.take(header.Name) ||
			excluded(l.opts.excludes, header.Name) {
			continue
		}

		if l.opts.verbosity > 0 {
			lines.print(header)
		} else {
			fmt.Fprintln(l.stdout, quote(header.Name, l.opts.wide))
		}
	}

	for _, name := range l.members.missing() {
		l.failed = true

		fmt.Fprintf(l.stderr, "tar: %s: Not found in archive\n", name)
	}

	return nil
}

// longLines prints entries in the long form, GNU tar's: what -tv lists,
// and what a second -v prints of each entry archived or extracted. width
// is that of the "user/group size" columns so far, ugsWidth at least.
type longLines struct {
	out     io.Writer
	numeric bool // --numeric-owner: the owners by their numbers
	wide    bool // names print as UTF-8
	width   int
}

// print is one entry's line: mode, user/group, size, date, name, and the
// link target of a symlink or hard link.
func (l *longLines) print(header *tar.Header) {
	l.width = max(l.width, ugsWidth)

	owner := l.owner(header.Uname, header.Uid) + "/" + l.owner(header.Gname, header.Gid)

	size := strconv.FormatInt(header.Size, 10)
	if header.Typeflag == tar.TypeChar || header.Typeflag == tar.TypeBlock {
		size = strconv.FormatInt(header.Devmajor, 10) + "," + strconv.FormatInt(header.Devminor, 10)
	}

	if need := len(owner) + 1 + len(size); need > l.width {
		l.width = need
	}

	when := header.ModTime.Local() //nolint:gosmopolitan // local time, as GNU tar lists it

	fmt.Fprintf(l.out, "%s %s %*s %s %s", modeString(header), owner, l.width-len(owner)-1, size,
		when.Format("2006-01-02 15:04"), quote(header.Name, l.wide))

	switch header.Typeflag {
	case tar.TypeSymlink:
		fmt.Fprintf(l.out, " -> %s", quote(header.Linkname, l.wide))
	case tar.TypeLink:
		fmt.Fprintf(l.out, " link to %s", quote(header.Linkname, l.wide))
	}

	fmt.Fprintln(l.out)
}

func (l *longLines) owner(name string, id int) string {
	if name == "" || l.numeric {
		return strconv.Itoa(id)
	}

	return name
}
