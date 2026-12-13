package tarcmd

import (
	"archive/tar"
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/forkcloser/go-xos"

	"github.com/forkcloser/go-compress/internal/strerror"
)

// creator writes members into one archive. A member that cannot be archived
// is reported and the run goes on; the archive stays well-formed either way.
type creator struct {
	opts    *options
	writer  *tar.Writer
	stdin   io.Reader // where -T - reads names
	verbose io.Writer // where -v prints names: stdout, or stderr when the archive is stdout
	lines   longLines // what a second -v prints there
	stderr  io.Writer
	archive os.FileInfo // the file the archive is written to, nil when it is not a regular file

	alone   bool               // one name was given, and no list: a file with one name comes once
	links   map[fileID]string  // the name given of each file that may come again under another
	removed map[[2]string]bool // the prefixes names lost, each said once of each kind of name
	failed  bool
	changed bool // a member changed while it was read: the archive is whole, and not the tree
}

// addMember archives one command-line member, or every name in its -T list.
func (c *creator) addMember(entry member) error {
	if entry.list == "" {
		return c.add(entry.dir, operand(entry.name))
	}

	names, err := readList(entry.list, c.stdin)
	if err != nil {
		return err
	}

	for _, name := range names {
		if err := c.add(entry.dir, operand(name)); err != nil {
			return err
		}
	}

	return nil
}

// stdio is the name that stands for standard input or output.
const stdio = "-"

// readList reads a -T file, or stdin when it is named "-": one member name
// per line.
func readList(file string, stdin io.Reader) ([]string, error) {
	source := stdin

	if file != stdio {
		f, err := xos.Open(file)
		if err != nil {
			return nil, fmt.Errorf("%s: Cannot open: %w", file, errReason(err))
		}

		defer func() { _ = f.Close() }() // read-only: a close error carries nothing

		source = f
	}

	var names []string

	scanner := bufio.NewScanner(source)
	for scanner.Scan() {
		if line := scanner.Text(); line != "" {
			names = append(names, line)
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%s: Cannot read: %w", file, errReason(err))
	}

	return names, nil
}

// add archives the member named name relative to dir, and what is under it
// unless --no-recursion. given goes down from here with every entry: the
// name as the command line has it, slashes forward, but for those it ends
// with. It is what --exclude matches, what a diagnostic and -v say, and
// what the name in the archive is made from.
func (c *creator) add(dir, name string) error {
	given := filepath.ToSlash(name)
	for len(given) > 1 && strings.HasSuffix(given, "/") {
		given = given[:len(given)-1]
	}

	if excluded(c.opts.excludes, given) {
		return nil
	}

	// An absolute member is where it says, whatever -C is in force, and an
	// empty one is nowhere: joined, it would be -C's directory itself.
	fsPath := name
	if dir != "." && name != "" && !filepath.IsAbs(name) {
		fsPath = under(dir, name)
	}

	info, err := os.Lstat(fsPath)
	if err != nil {
		c.reportf("%s: Cannot stat: %v", given, errReason(err))

		return nil
	}

	return c.addPath(fsPath, given, info)
}

// within names an entry of the directory given names: the root is the one
// name that ends with a slash. Not path.Join: it would clean "./sub" to
// "sub" and "l/../sub" to "sub", and a name is kept as the member was given.
func within(given, entry string) string {
	return strings.TrimSuffix(given, "/") + "/" + entry
}

// fileID is a file, whatever it is named: the volume it is on and what the
// volume knows it as, each a number of the type the system has for it.
type fileID struct {
	volume, file any
}

// The two kinds of name an archive carries, as the removal of a prefix
// says them.
const (
	memberNames = "member names"
	linkTargets = "hard link targets"
)

// memberName is the name an entry gets in the archive: see safer.
func (c *creator) memberName(given string) string {
	return c.safer(given, memberNames)
}

// safer is the name the archive carries for the name given, GNU tar's
// safer suffix of it: what follows its last ".." element and the slashes
// after that, or its leading slashes, and "." when nothing does. Each
// prefix removed is said once of each kind of name. Under -P the name is
// as given.
func (c *creator) safer(given, kind string) string {
	if c.opts.absoluteNames {
		return given
	}

	prefix := given[:unsafePrefix(given)]
	if said := [2]string{kind, prefix}; prefix != "" && !c.removed[said] {
		if c.removed == nil {
			c.removed = map[[2]string]bool{}
		}

		c.removed[said] = true

		fmt.Fprintf(c.stderr, "tar: Removing leading `%s' from %s\n", prefix, kind)
	}

	if prefix == given {
		return "."
	}

	return given[len(prefix):]
}

// slashed is a directory's name: it ends with a slash, the root's own.
func slashed(name string) string {
	if strings.HasSuffix(name, "/") {
		return name
	}

	return name + "/"
}

// unsafePrefix is the length of what a member name loses of name: through
// its last ".." element, and the slashes that follow.
func unsafePrefix(name string) int {
	prefix := 0

	for element := 0; element < len(name); {
		if rest := name[element:]; rest == ".." || strings.HasPrefix(rest, "../") {
			prefix = element + len("..")
		}

		slash := strings.IndexByte(name[element:], '/')
		if slash < 0 {
			break
		}

		element += slash + 1
	}

	for prefix < len(name) && name[prefix] == '/' {
		prefix++
	}

	return prefix
}

// addPath archives one path with the name it gets, then its children for a
// directory. The entry's own error ends the entry, not the run.
func (c *creator) addPath(fsPath, given string, info os.FileInfo) error {
	header, err := c.header(fsPath, given, info)
	if err != nil {
		c.reportf("%s: %v", given, err)

		return nil
	}

	if header == nil {
		return nil
	}

	// The file is opened before its header is written: one that cannot be
	// read leaves no header to fill, and the archive stays whole.
	var content *os.File

	if header.Typeflag == tar.TypeReg {
		content, err = xos.Open(fsPath)
		if err != nil {
			c.reportf("%s: Cannot open: %v", given, errReason(err))

			return nil
		}

		defer func() { _ = content.Close() }() // read-only: a close error carries nothing
	}

	if err := c.write(given, header, content, info); err != nil {
		return err
	}

	if !info.IsDir() || c.opts.noRecursion {
		return nil
	}

	return c.addChildren(fsPath, given)
}

// write puts one entry in the archive: its header, then its content. A
// header the format cannot carry is the entry's own error, reported, and
// the run goes on: archive/tar refuses it before it writes a byte of it and
// takes the next one, where an error of the archive stays with the writer,
// which is what Flush tells. The error returned is the archive's.
//
// A file that came before under another name is a hard link to that one,
// and has no content of its own.
func (c *creator) write(given string, header *tar.Header, content *os.File, info os.FileInfo) error {
	file, counted := c.counted(info, content)

	first, again := c.links[file]
	if counted && again {
		header.Typeflag, header.Linkname, header.Size = tar.TypeLink, c.safer(first, linkTargets), 0
		content = nil
	}

	if err := c.writer.WriteHeader(header); err != nil {
		if c.writer.Flush() != nil {
			return cannotWrite(c.opts, err)
		}

		c.reportf("%s: %s; not dumped", given, strings.TrimPrefix(err.Error(), "archive/tar: "))

		return nil
	}

	c.show(given, header, info)

	// Once it has an entry: a link to a name the archive lacks is no link.
	if counted && !again {
		if c.links == nil {
			c.links = map[fileID]string{}
		}

		c.links[file] = given
	}

	if content == nil {
		return nil
	}

	return c.copyContent(given, content, header, info)
}

// show is -v: the entry's name, a directory's with its slash, and under a
// second -v its line.
func (c *creator) show(given string, header *tar.Header, info os.FileInfo) {
	if c.opts.verbosity == 0 {
		return
	}

	shown := given
	if info.IsDir() {
		shown = slashed(given)
	}

	if c.opts.verbosity == 1 {
		fmt.Fprintln(c.verbose, quote(shown, c.opts.wide))

		return
	}

	line := *header
	line.Name = shown
	c.lines.print(&line)
}

// counted is the file's identity when it may come again under another
// name: a file with more names than one, and any file when more names than
// one were given, as two of them may be one. Never a directory.
func (c *creator) counted(info os.FileInfo, content *os.File) (fileID, bool) {
	if info.IsDir() {
		return fileID{}, false
	}

	file, several, ok := identity(info, content)

	return file, ok && (several || !c.alone)
}

// addChildren archives a directory's entries, in the directory's order or
// sorted by name under --sort=name.
func (c *creator) addChildren(fsPath, given string) error {
	dir, err := xos.Open(fsPath)
	if err != nil {
		c.reportf("%s: Cannot open: %v", given, errReason(err))

		return nil
	}

	entries, err := dir.ReadDir(-1)

	_ = dir.Close() // read-only: a close error carries nothing

	if err != nil {
		c.reportf("%s: Cannot read directory: %v", given, errReason(err))

		return nil
	}

	if c.opts.sortNames {
		slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	}

	for _, entry := range entries {
		childPath := under(fsPath, entry.Name())

		child := within(given, entry.Name())
		if excluded(c.opts.excludes, child) {
			continue
		}

		info, err := os.Lstat(childPath)
		if err != nil {
			c.reportf("%s: Cannot stat: %v", child, errReason(err))

			continue
		}

		if err := c.addPath(childPath, child, info); err != nil {
			return err
		}
	}

	c.checkUnchanged(fsPath, given, entries)

	return nil
}

// checkUnchanged reads the directory again once its entries are archived
// and reports it when the names are not the ones first read. The archive
// then holds the first reading, short of the tree or past it, and nothing
// else says so: no entry failed. The run goes on, and its status says a
// member changed.
// Excluded names are no part of the archive and are left out of both
// readings: what a caller excludes is often what moves.
func (c *creator) checkUnchanged(fsPath, given string, entries []os.DirEntry) {
	dir, err := xos.Open(fsPath)
	if err != nil {
		c.changedf("%s: file changed as we read it", given)

		return
	}

	again, err := dir.ReadDir(-1)

	_ = dir.Close() // read-only: a close error carries nothing

	if err != nil || !slices.Equal(c.archived(given, entries), c.archived(given, again)) {
		c.changedf("%s: file changed as we read it", given)
	}
}

// archived is the names of a directory's entries that are not excluded,
// sorted.
func (c *creator) archived(given string, entries []os.DirEntry) []string {
	names := make([]string, 0, len(entries))

	for _, entry := range entries {
		if !excluded(c.opts.excludes, within(given, entry.Name())) {
			names = append(names, entry.Name())
		}
	}

	slices.Sort(names)

	return names
}

// header builds the entry for one path: the file's own metadata, then the
// options' overrides. A socket has no entry and is nil, and so is the
// archive itself, met in the tree it is written in.
func (c *creator) header(fsPath, given string, info os.FileInfo) (*tar.Header, error) {
	if info.Mode()&os.ModeSocket != 0 {
		fmt.Fprintf(c.stderr, "tar: %s: socket ignored\n", given)

		return nil, nil //nolint:nilnil // no entry, and nothing wrong
	}

	// By identity, not by name: a hard link to the archive is the archive.
	if c.archive != nil && os.SameFile(c.archive, info) {
		fmt.Fprintf(c.stderr, "tar: %s: archive cannot contain itself; not dumped\n", given)

		return nil, nil //nolint:nilnil // no entry, and nothing wrong
	}

	link := ""

	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(fsPath)
		if err != nil {
			return nil, fmt.Errorf("Cannot readlink: %w", errReason(err))
		}

		link = target
	}

	header, err := tar.FileInfoHeader(info, link)
	if err != nil {
		return nil, err //nolint:wrapcheck // the message names the entry already
	}

	header.Name = c.memberName(given)
	if info.IsDir() {
		header.Name = slashed(header.Name)
	}

	// Access and change times are neither in ustar nor reproducible; a
	// directory's or file's mtime is what the archive carries.
	header.AccessTime, header.ChangeTime = time.Time{}, time.Time{}
	header.Format = c.opts.format

	c.opts.owner.force(&header.Uid, &header.Uname)
	c.opts.group.force(&header.Gid, &header.Gname)

	if c.opts.numericOwner {
		header.Uname, header.Gname = "", ""
	}

	if c.opts.mtime != nil {
		header.ModTime = *c.opts.mtime
	}

	// With no format chosen the writer rounds a time to the nearest second:
	// half the files would be dated one second after they were written.
	if header.Format == tar.FormatUnknown {
		header.ModTime = header.ModTime.Truncate(time.Second)
	}

	return header, nil
}

// copyContent writes exactly the size the header announced, whatever
// becomes of the file meanwhile, so the archive stays well-formed: one that
// grows is cut at that size, one that shrinks is filled with zeros to it.
// Either is said, as is a file whose size or time is no longer what the
// header was built from once it is read. A file that cannot be read to its
// end is the entry's own error, filled with zeros too, and the run goes on;
// the error returned is the archive's.
func (c *creator) copyContent(given string, f *os.File, header *tar.Header, info os.FileInfo) error {
	from := &source{file: f}

	copied, err := io.CopyN(c.writer, from, header.Size)
	if from.err != nil {
		c.reportf("%s: Read error at byte %d, while reading %s: %v",
			given, copied, plural(int64(from.asked), "byte"), errReason(from.err))

		return c.pad(header.Size - copied)
	}

	if err != nil && !isEOF(err) {
		return cannotWrite(c.opts, err)
	}

	if missing := header.Size - copied; missing > 0 {
		if err := c.pad(missing); err != nil {
			return err
		}

		c.changedf("%s: File shrank by %s; padding with zeros", given, plural(missing, "byte"))

		return nil
	}

	if now, err := f.Stat(); err != nil || now.Size() != info.Size() || !now.ModTime().Equal(info.ModTime()) {
		c.changedf("%s: file changed as we read it", given)
	}

	return nil
}

// source is the file an entry is read from, and the error its reading
// ended with: io.CopyN does not tell it from the archive's.
type source struct {
	file  io.Reader
	err   error
	asked int // the size of the read that failed
}

func (s *source) Read(p []byte) (int, error) {
	n, err := s.file.Read(p)
	if err != nil && !isEOF(err) {
		s.err, s.asked = err, len(p)
	}

	return n, err //nolint:wrapcheck // the file's own, told above
}

// plural is a count and what it counts, as GNU tar words it in English.
func plural(count int64, unit string) string {
	if count == 1 {
		return "1 " + unit
	}

	return strconv.FormatInt(count, 10) + " " + unit + "s"
}

// pad fills an entry with zeros to the size its header states.
func (c *creator) pad(missing int64) error {
	if _, err := io.CopyN(c.writer, zeros{}, missing); err != nil {
		return cannotWrite(c.opts, err)
	}

	return nil
}

// cannotWrite is the archive's own failure, which ends the run: it names
// the archive, as GNU tar does, and not the member being written.
func cannotWrite(opts *options, err error) error {
	return fmt.Errorf("%s: Cannot write: %w", archiveName(opts), errReason(err))
}

// zeros reads as zeros without end.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)

	return len(p), nil
}

// changedf reports a member that is not, in the archive, what it is in the
// tree any more: the status says so, and it is not a failure.
func (c *creator) changedf(format string, args ...any) {
	c.changed = true

	fmt.Fprintf(c.stderr, "tar: "+format+"\n", args...)
}

func (c *creator) reportf(format string, args ...any) {
	c.failed = true

	fmt.Fprintf(c.stderr, "tar: "+format+"\n", args...)
}

// errReason is the OS's reason alone: the path is already in the message.
func errReason(err error) error {
	if pathErr, ok := errors.AsType[*os.PathError](err); ok {
		return strerror.Of(pathErr.Err)
	}

	if linkErr, ok := errors.AsType[*os.LinkError](err); ok {
		return strerror.Of(linkErr.Err)
	}

	return err
}
