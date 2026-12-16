package zipcmd

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/flate"

	"github.com/forkcloser/go-xos"

	"github.com/forkcloser/go-compress/internal/strerror"
	"github.com/forkcloser/go-compress/internal/ziptime"
)

const (
	// dosEpoch is the first year the DOS date field can hold.
	dosEpoch = 1980
	percent  = 100
	// newArchivePerm is a new archive's mode before the umask.
	newArchivePerm fs.FileMode = 0o666
	// tempAttempts bounds the retries on a name that is taken.
	tempAttempts = 10000
)

var (
	errRepeated  = errors.New("cannot repeat names in zip file")
	errStructure = errors.New("Zip file structure invalid")
)

// entry is one input to store: its path on disk and its name in the archive.
type entry struct {
	path string
	name string
	info fs.FileInfo
}

// creator builds or updates one archive.
type creator struct {
	opts   *options
	stdout io.Writer
	stderr io.Writer
	// lines is where the entry lines go: standard output, unless the
	// archive does.
	lines io.Writer

	// self is the archive as this run finds it, nil when there is none yet
	// or it is standard output.
	self fs.FileInfo
	// pending is the entry whose line waits for its sizes, which the writer
	// settles only when the next entry begins or the archive closes.
	pending *pendingEntry
	latest  time.Time
	status  int
}

type pendingEntry struct {
	verb   string
	header *zip.FileHeader
}

func (c *creator) warnf(format string, args ...any) {
	fmt.Fprintf(c.stderr, "\tzip warning: "+format+"\n", args...)
}

func (c *creator) errorf(status int, format string, args ...any) int {
	fmt.Fprintf(c.stderr, "\nzip error: "+format+"\n", args...)

	return status
}

// ioErrorf is errorf for what the system refused: its reason first, in its
// words, on the line Info-ZIP gives it, which the error's own line ends.
func (c *creator) ioErrorf(status int, cause error, format string, args ...any) int {
	if pathErr, ok := errors.AsType[*fs.PathError](cause); ok {
		cause = strerror.Of(pathErr.Err)
	}

	fmt.Fprintf(c.stderr, "zip I/O error: %v", cause)

	return c.errorf(status, format, args...)
}

func (c *creator) run() int {
	var target string

	if c.opts.archive == "-" {
		c.lines = c.stderr
	} else {
		c.lines = c.stdout
		target = archiveName(c.opts.archive)
		c.self, _ = xos.Stat(target)
	}

	entries, err := c.collect()
	if err != nil {
		return c.errorf(ExitUsage, "%v (%v)", errUsage, err)
	}

	if c.opts.archive == "-" {
		if len(entries) == 0 {
			return c.errorf(ExitNothing, "Nothing to do! (-)")
		}

		return c.write(c.stdout, nil, entries)
	}

	return c.toFile(target, entries)
}

// toFile is the run for an archive on disk, in Info-ZIP's order: the
// archive there is read, then what there is to do is found, and only then
// is the archive asked whether it may be written.
func (c *creator) toFile(target string, entries []entry) int {
	existing, err := openExisting(target)
	if errors.Is(err, errStructure) {
		return c.errorf(ExitStructure, "%v (%s)", errStructure, target)
	}

	if err != nil {
		return c.ioErrorf(ExitCreate, err, "Could not create output file (%s)", target)
	}

	if existing == nil {
		if len(entries) == 0 {
			return c.errorf(ExitNothing, "Nothing to do! (%s)", target)
		}

		return c.writeFile(target, nil, entries)
	}

	defer func() { _ = existing.Close() }()

	if len(entries) == 0 && !c.opts.latestTime {
		return c.errorf(ExitNothing, "Nothing to do! (%s)", target)
	}

	if err := writable(target); err != nil {
		return c.ioErrorf(ExitCreate, err, "Could not create output file (%s)", target)
	}

	if len(entries) == 0 {
		return c.touch(target, existing)
	}

	return c.writeFile(target, existing, entries)
}

// writable asks the system whether the archive itself may be written. The
// update never asks it otherwise: it renames a new file over the archive,
// which is the directory's to allow, whatever the archive's mode says.
func writable(target string) error {
	file, err := xos.OpenFile(target, os.O_WRONLY, 0)
	if err != nil {
		return err //nolint:wrapcheck // a PathError, whose reason ioErrorf words
	}

	return file.Close() //nolint:wrapcheck // the file's own error, as above
}

// archiveName is Info-ZIP's: a name with no extension gets ".zip".
func archiveName(name string) string {
	if !strings.Contains(filepath.Base(name), ".") {
		return name + ".zip"
	}

	return name
}

// archive is the archive to update, open: its entries, and the file they
// are read from.
type archive struct {
	*zip.Reader

	file *os.File
}

func (a *archive) Close() error {
	return a.file.Close() //nolint:wrapcheck // the file's own error, which no caller words
}

// openExisting is the archive to update, nil when there is none yet. One
// the system does not open is the system's error; one it opens that is no
// zip file is errStructure.
func openExisting(target string) (*archive, error) {
	file, err := xos.Open(target)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // no archive is a state, not a failure
	}

	if err != nil {
		return nil, err //nolint:wrapcheck // a PathError, whose reason ioErrorf words
	}

	info, err := file.Stat()
	if err != nil {
		_ = file.Close()

		return nil, err //nolint:wrapcheck // a PathError, whose reason ioErrorf words
	}

	// A name archive/zip calls insecure, when the process is set to have
	// them reported, comes with the archive: its entries are kept as they
	// are.
	reader, err := zip.NewReader(file, info.Size())
	if err != nil && (reader == nil || !errors.Is(err, zip.ErrInsecurePath)) {
		_ = file.Close()

		return nil, fmt.Errorf("%w: %w", errStructure, err)
	}

	return &archive{Reader: reader, file: file}, nil
}

// collect resolves the inputs to entries: a missing input is a warning, a
// directory is its own entry and, with -r, everything under it. An input
// named again is stored once; two paths that map to one name are Info-ZIP's
// usage error.
func (c *creator) collect() ([]entry, error) {
	var entries []entry

	for _, input := range c.opts.inputs {
		info, err := xos.Stat(input)
		if err != nil {
			c.warnf("name not matched: %s", input)

			continue
		}

		if info.IsDir() {
			entries = c.directory(entries, input)

			continue
		}

		entries = c.add(entries, input, info)
	}

	seen := make(map[string]string, len(entries))
	kept := entries[:0]

	for _, item := range entries {
		first, dup := seen[item.name]
		if !dup {
			seen[item.name] = item.path
			kept = append(kept, item)

			continue
		}

		// The path as it was given, not the file it leads to: one file
		// spelled two ways is refused, as Info-ZIP refuses it.
		if spelling(first) != spelling(item.path) {
			c.warnf("first full name: %s\n\tzip warning: second full name: %s\n\t"+
				"zip warning: name in zip file repeated: %s", first, item.path, item.name)

			return nil, errRepeated
		}
	}

	return kept, nil
}

// spelling is a path as two inputs are told apart by: a directory is the
// same input with or without its trailing separator, and so is a path under
// either separator where the platform takes both.
func spelling(fsPath string) string {
	return strings.TrimRight(filepath.FromSlash(fsPath), string(filepath.Separator))
}

// directory adds a directory: its own entry unless -D or -j, and with -r
// its content, in name order. A symbolic link under it is stored as what
// it points to, as Info-ZIP does without -y: a file's content, and a
// directory with what is under it, unless the link leads back to a
// directory it is under.
func (c *creator) directory(entries []entry, dir string) []entry {
	if !c.opts.recurse {
		info, err := xos.Stat(dir)
		if err != nil {
			c.warnf("name not matched: %s", dir)

			return entries
		}

		return c.add(entries, dir, info)
	}

	walk(dir, nil, func(fsPath string, err error) {
		if errors.Is(err, errLeadsBack) {
			c.warnf("link back to a directory it is under, not followed: %s", fsPath)

			return
		}

		if err != nil {
			c.warnf("could not open for reading: %s", fsPath)
			c.status = ExitInput

			return
		}

		// Stat, not the entry's Lstat: a link is stored as its target, the
		// mode and content both.
		info, err := xos.Stat(fsPath)
		if err != nil {
			c.warnf("name not matched: %s", fsPath)

			return
		}

		entries = c.add(entries, fsPath, info)
	})

	return entries
}

// errLeadsBack is what walk visits a link with when it leads to a directory
// the walk is already under.
var errLeadsBack = errors.New("link back to a directory it is under")

// walk visits dir and everything under it in lexical order, a directory
// before its entries, as filepath.WalkDir does; a directory that cannot be
// read is visited again with the error and not descended. Not WalkDir: its
// directory handles lack the share mode that lets another process rename or
// remove what is being archived on Windows, and it does not enter a link to
// a directory, which Info-ZIP enters.
//
// above is the directories the walk is under. A link that leads to one of
// them is visited as an entry, then again with errLeadsBack, and not
// entered: Info-ZIP enters it for as deep as the system resolves the path,
// which with two such links in a directory does not end.
func walk(dir string, above []fs.FileInfo, visit func(fsPath string, err error)) {
	visit(dir, nil)

	entries, err := xos.ReadDir(dir)
	if err != nil {
		visit(dir, err)

		return
	}

	if self, statErr := xos.Stat(dir); statErr == nil {
		above = append(slices.Clip(above), self)
	}

	for _, entry := range entries {
		fsPath := below(dir, entry.Name())

		switch target := linkedDirectory(entry, fsPath); {
		case entry.IsDir():
			walk(fsPath, above, visit)
		case target == nil:
			visit(fsPath, nil)
		case slices.ContainsFunc(above, func(held fs.FileInfo) bool { return os.SameFile(held, target) }):
			visit(fsPath, nil)
			visit(fsPath, errLeadsBack)
		default:
			walk(fsPath, above, visit)
		}
	}
}

// below is name in dir, as the system finds it from there. Not
// filepath.Join: it shortens "link/.." away, and the parent of a link's
// target is not the directory the link is in.
func below(dir, name string) string {
	// "." alone is no part of a name, in a message as in the archive.
	if dir == "." {
		return name
	}

	if dir == "" || os.IsPathSeparator(dir[len(dir)-1]) {
		return dir + name
	}

	// A drive alone names its current directory: "C:name", not "C:\name".
	if strings.HasSuffix(dir, ":") && filepath.VolumeName(dir) == dir {
		return dir + name
	}

	return dir + string(filepath.Separator) + name
}

// linkedDirectory is the directory that entry, a symbolic link at fsPath,
// leads to, or nil when entry is no such link.
func linkedDirectory(entry fs.DirEntry, fsPath string) fs.FileInfo {
	if entry.Type()&fs.ModeSymlink == 0 {
		return nil
	}

	info, err := xos.Stat(fsPath)
	if err != nil || !info.IsDir() {
		return nil
	}

	return info
}

// add appends one input under its archive name, or skips it: the archive
// itself, what is neither a directory nor a regular file, a directory
// under -D or -j, a path that leaves no name.
func (c *creator) add(entries []entry, fsPath string, info fs.FileInfo) []entry {
	// By identity, not by name: -r over the directory the archive is in
	// meets it under another spelling, and would nest it once more each run.
	if os.SameFile(c.self, info) {
		return entries
	}

	// Never opened: a FIFO blocks the open until something writes to it,
	// and a device may have no end to read to.
	switch mode := info.Mode(); {
	case mode&fs.ModeNamedPipe != 0:
		c.warnf("ignoring FIFO (Named Pipe): %s", fsPath)

		return entries
	case !mode.IsDir() && !mode.IsRegular():
		c.warnf("ignoring special file: %s", fsPath)

		return entries
	}

	if info.IsDir() && (c.opts.noDirEntries || c.opts.junkPaths) {
		return entries
	}

	name, ok := c.storedName(fsPath, info.IsDir())
	if !ok {
		return entries
	}

	return append(entries, entry{path: fsPath, name: name, info: info})
}

// storedName is the archive name for a path: its elements under forward
// slashes, without those the system reads past, the empty one and ".", so
// with no leading "/" or "./"; a trailing "/" on a directory; the last
// element alone under -j. A ".." stays where it is given, as Info-ZIP
// keeps it: what it leads to is the system's to say, and "link/.." is not
// the directory the link is in. A path that leaves no element is not
// stored.
func (c *creator) storedName(fsPath string, isDir bool) (string, bool) {
	var elements []string

	for element := range strings.SplitSeq(filepath.ToSlash(fsPath), "/") {
		if element != "" && element != "." {
			elements = append(elements, element)
		}
	}

	if len(elements) == 0 {
		return "", false
	}

	if c.opts.junkPaths {
		elements = elements[len(elements)-1:]
	}

	name := strings.Join(elements, "/")

	if isDir {
		name += "/"
	}

	return name, true
}

// createBeside creates the file an archive is written to before it takes
// target's name: beside it, so that the move is a rename, under a name of
// its own, with perm through the umask. The name is the one it tried last,
// whether or not it could create it.
func createBeside(target string, perm fs.FileMode) (*os.File, string, error) {
	prefix := filepath.Join(filepath.Dir(target), "zi")

	for range tempAttempts {
		// #nosec G404 -- O_EXCL makes the name this file's own, not its secrecy
		name := prefix + strconv.FormatUint(uint64(rand.Uint32()), 10)

		file, err := xos.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
		if !errors.Is(err, fs.ErrExist) {
			return file, name, err //nolint:wrapcheck // a PathError names the operation and the file already
		}
	}

	return nil, prefix + "*", &fs.PathError{Op: "open", Path: prefix + "*", Err: fs.ErrExist}
}

// writeFile writes the archive beside its final name and moves it into
// place, so a failure leaves whatever was there. A new archive is created
// through the umask, as any file is; an update's has the mode of the
// archive it replaces, and is never more open than that while it is written.
func (c *creator) writeFile(target string, existing *archive, entries []entry) int {
	perm := newArchivePerm
	if c.self != nil {
		perm = c.self.Mode().Perm()
	}

	tmp, name, err := createBeside(target, perm)
	if err != nil && existing != nil {
		return c.ioErrorf(ExitTemp, err, "Temporary file failure (%s)", name)
	}

	if err != nil {
		return c.ioErrorf(ExitCreate, err, "Could not create output file (%s)", target)
	}

	defer func() { _ = os.Remove(tmp.Name()) }()

	if status := c.write(tmp, existing, entries); status != ExitOK && status != ExitInput {
		_ = tmp.Close()

		return status
	}

	if err := tmp.Close(); err != nil {
		return c.errorf(ExitCreate, "Output file write failure (%v)", err)
	}

	if c.self != nil {
		// Past the umask: the mode is the replaced archive's, not a new file's.
		if err := os.Chmod(tmp.Name(), perm); err != nil {
			return c.errorf(ExitCreate, "Could not create output file (%v)", err)
		}
	}

	if existing != nil {
		// The update replaces the archive being read: release it first, for
		// the platforms that refuse to replace an open file.
		_ = existing.Close()
	}

	if err := xos.Rename(tmp.Name(), target); err != nil {
		return c.errorf(ExitCreate, "Could not create output file (%v)", err)
	}

	if c.opts.latestTime && !c.latest.IsZero() {
		_ = os.Chtimes(target, c.latest, c.latest)
	}

	return c.status
}

// write writes the archive: an existing archive's entries in their order,
// each replaced by the input of its name, then the inputs left.
func (c *creator) write(out io.Writer, existing *archive, entries []entry) int {
	writer := zip.NewWriter(out)
	writer.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(w, c.opts.level)
	})

	replacing := make(map[string]int, len(entries))
	for i, e := range entries {
		replacing[e.name] = i
	}

	done := make([]bool, len(entries))

	var kept []*zip.File
	if existing != nil {
		kept = existing.File
	}

	for _, file := range kept {
		if i, ok := replacing[file.Name]; ok {
			done[i] = true

			if c.store(writer, entries[i], "updating") {
				continue
			}

			// The entry is all the archive has of that input: it stays.
			c.warnf("will just copy entry over: %s", file.Name)
		}

		c.noteTime(ziptime.Of(&file.FileHeader))

		if err := writer.Copy(file); err != nil {
			return c.errorf(ExitCreate, "Output file write failure (%v)", err)
		}
	}

	for i, e := range entries {
		if !done[i] {
			c.store(writer, e, "adding")
		}
	}

	if err := writer.Close(); err != nil {
		return c.errorf(ExitCreate, "Output file write failure (%v)", err)
	}

	c.flush()

	return c.status
}

// store writes one entry, opening a file before its header so that an input
// that cannot be read leaves no trace in the archive, and reports false for
// such an input: nothing was written under its name.
func (c *creator) store(writer *zip.Writer, item entry, verb string) bool {
	var source *os.File

	if !item.info.IsDir() {
		var err error

		source, err = xos.Open(item.path)
		if err != nil {
			c.warnf("could not open for reading: %s", item.path)
			c.status = ExitInput

			return false
		}

		defer func() { _ = source.Close() }() // read-only: a close error carries nothing
	}

	header := c.header(item)

	content, err := writer.CreateHeader(header)
	if err != nil {
		c.warnf("could not write %s: %v", item.name, err)
		c.status = ExitCreate

		return true
	}

	c.flush()
	c.pending = &pendingEntry{verb: verb, header: header}

	if source == nil {
		return true
	}

	if _, err := io.Copy(content, source); err != nil {
		c.warnf("could not read %s: %v", item.path, err)
		c.status = ExitInput
	}

	return true
}

// header is an entry's: Info-ZIP's unix attributes, stored for a directory
// or under -0, deflated otherwise; the time as the extended timestamp, or
// as the DOS fields alone under -X, both in the local wall clock.
func (c *creator) header(item entry) *zip.FileHeader {
	header := &zip.FileHeader{Name: item.name, Method: zip.Deflate}
	header.SetMode(item.info.Mode())

	if item.info.IsDir() || c.opts.level == 0 {
		header.Method = zip.Store
	}

	modTime := item.info.ModTime()
	c.noteTime(modTime)

	if c.opts.stripExtra {
		// The DOS fields alone: Modified would add the extended-timestamp
		// extra field that -X is there to leave out.
		header.ModifiedDate, header.ModifiedTime = dosTime(modTime) //nolint:staticcheck // SA1019: deliberate
	} else {
		header.Modified = modTime
	}

	return header
}

// dosTime is a time as the DOS date and time fields hold it: the local wall
// clock, to two seconds, no earlier than 1980.
func dosTime(when time.Time) (date, clock uint16) {
	if when.Year() < dosEpoch {
		when = time.Date(dosEpoch, time.January, 1, 0, 0, 0, 0, when.Location())
	}

	date = uint16(when.Day() | int(when.Month())<<5 | (when.Year()-dosEpoch)<<9) // #nosec G115 -- 5, 4 and 7 bits
	clock = uint16(when.Second()/2 | when.Minute()<<5 | when.Hour()<<11)         // #nosec G115 -- 5, 6 and 5 bits

	return date, clock
}

func (c *creator) noteTime(t time.Time) {
	if t.After(c.latest) {
		c.latest = t
	}
}

// flush prints the pending entry's line, now that its sizes are known.
func (c *creator) flush() {
	if c.pending == nil {
		return
	}

	header := c.pending.header

	if !c.opts.quiet {
		method, saved := "stored", uint64(0)
		if header.Method == zip.Deflate && header.UncompressedSize64 > 0 {
			method = "deflated"
			// Info-ZIP's rounding, through the whole uncompressed size.
			saved = (percent*(header.UncompressedSize64-min(header.CompressedSize64, header.UncompressedSize64)) +
				header.UncompressedSize64/2) / header.UncompressedSize64
		}

		fmt.Fprintf(c.lines, "%8s: %s (%s %d%%)\n", c.pending.verb, header.Name, method, saved)
	}

	c.pending = nil
}

// touch is -o with nothing to add: the archive takes its latest entry's time.
func (c *creator) touch(target string, existing *archive) int {
	for _, file := range existing.File {
		c.noteTime(ziptime.Of(&file.FileHeader))
	}

	if c.latest.IsZero() {
		return ExitOK
	}

	if err := os.Chtimes(target, c.latest, c.latest); err != nil {
		return c.errorf(ExitCreate, "Could not set time of %s (%v)", target, err)
	}

	return ExitOK
}
