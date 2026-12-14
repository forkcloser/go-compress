package unzipcmd

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/forkcloser/go-compress/internal/constants"
	"github.com/forkcloser/go-compress/internal/strerror"
	"github.com/forkcloser/go-compress/internal/ziptime"
)

const (
	// linkTargetCap bounds what is kept of a symbolic link's target, which
	// no system takes that long.
	linkTargetCap = 64 * 1024

	// encryptedFlag is the general-purpose bit of an entry whose data is
	// encrypted.
	encryptedFlag = 0x1

	// The creators, in the high byte of an entry's creator version, whose
	// entries Info-ZIP takes a unix mode from; every other leaves DOS
	// attributes, of which the read-only bit is the one that maps to a mode.
	creatorFAT  = 0
	creatorUnix = 3
	dosReadOnly = 0x1

	// What an entry without a unix mode is created with, for the umask to
	// take from.
	anyFile      os.FileMode = 0o666
	anyDirectory os.FileMode = 0o777
	writeBits    os.FileMode = 0o222
	ownerBits    os.FileMode = 0o700

	// The bytes at and above a space that Info-ZIP leaves out of a name it
	// creates, where the path separator is the slash.
	deleteByte = 0x7f
	lastByte   = 0xff
)

// The entries Info-ZIP skips rather than fails: one whose password it
// cannot get, in its words, one it sets aside by its central header, which
// a versionError or a methodError words, and one it asks about before it
// writes it, in its question, which nothing answers here.
var (
	errPassword = errors.New("unable to get password")
	errAside    = errors.New("set aside")
	errQuestion = errors.New("stored in VMS format.  Extract anyway? (y/n)")
)

// The versions of the format Info-ZIP can extract, ten times each: 4.5,
// and 4.2 of a member that says it needs VMS to extract. The version a
// member needs is the first byte of two, and the system the second.
const (
	canDo       = 45
	canDoVMS    = 42
	vmsHost     = 2
	versionByte = 0xff
)

// versionError is the version of the format a member needs to extract,
// later than the one Info-ZIP can do, in Info-ZIP's words.
type versionError struct {
	needed, can uint16
	system      string
}

func (v versionError) Error() string {
	const tenth = 10

	return fmt.Sprintf("need %s compat. v%d.%d (can do v%d.%d)",
		v.system, v.needed/tenth, v.needed%tenth, v.can/tenth, v.can%tenth)
}

func (versionError) Is(target error) bool {
	return target == errAside
}

// methodError is a method there is no decompressor for, in Info-ZIP's
// words for one it has none for: by its name when it knows the method, by
// its number otherwise.
type methodError uint16

func (m methodError) Error() string {
	if name := methodName(uint16(m)); name != "" {
		return "`" + name + "' method not supported"
	}

	return fmt.Sprintf("unsupported compression method %d", uint16(m))
}

func (methodError) Is(target error) bool {
	return target == errAside
}

// methodName is what Info-ZIP calls a method it knows, and nothing for any
// other.
//
//nolint:mnd // the numbers are the methods' own, as a header gives them
func methodName(method uint16) string {
	switch method {
	case 2, 3, 4, 5:
		return "reduce"
	case 7:
		return "tokenize"
	case 10:
		return "DCL implode"
	case 12:
		return "bzip2"
	case 14:
		return "LZMA"
	case 18:
		return "IBM/Terse"
	case 19:
		return "IBM LZ77"
	case 97:
		return "WavPack"
	case 98:
		return "PPMd"
	default:
		return ""
	}
}

// extractor writes an archive's entries under one directory, through an
// os.Root so that no entry, however named, lands or links outside it.
type extractor struct {
	opts   *options
	found  *archive
	root   *os.Root
	stdout io.Writer
	stderr io.Writer
	status int

	// dirs are the directories an entry created, in order, for the modes
	// and times set once their content is in place.
	dirs []dirEntry

	// links are the symbolic links met, in order. Each is a file that holds
	// its target until every entry is in place, as Info-ZIP keeps it: no
	// entry is written through a link the archive brought.
	links []linkEntry
}

// linkEntry is a link to make: its name, its target, and what the file
// that stands for it is to hold: that many bytes, which begin with the
// target, and with the NUL byte that ended it where one did.
type linkEntry struct {
	name   string
	target string
	begins string
	length uint64
}

// linkTo is the link of that name whose data begins with those bytes: its
// target ends at the first NUL byte, as a string does to Info-ZIP.
func linkTo(name string, data []byte, length uint64) linkEntry {
	link := linkEntry{name: name, target: string(data), begins: string(data), length: length}

	if end := strings.IndexByte(link.begins, 0); end >= 0 {
		link.target, link.begins = link.begins[:end], link.begins[:end+1]
	}

	return link
}

type dirEntry struct {
	name    string
	mode    os.FileMode
	modTime time.Time
}

// permissions is the mode an entry is created with, and whether it is one
// the archive stored, to be set exactly once the entry is written. An entry
// from a creator without unix modes has none: archive/zip makes up 0666 for
// it, which set exactly would go past the umask and leave a directory
// nobody can enter. Its mode is what the umask leaves at creation, less the
// write bits when the archive has it read-only.
func permissions(file *zip.File, mode, fallback, anything os.FileMode) (os.FileMode, bool) {
	if file.ExternalAttrs&dosReadOnly != 0 {
		anything &^= writeBits
	}

	switch file.CreatorVersion >> 8 {
	case creatorUnix:
		if perm := mode.Perm(); perm != 0 {
			return perm, true
		}

		return fallback, true
	case creatorFAT:
		// A unix tool that signs as FAT keeps its mode where unix does;
		// Info-ZIP takes it when the owner's bits agree with the DOS ones.
		if perm := os.FileMode(file.ExternalAttrs >> 16).Perm(); perm&ownerBits == anything&ownerBits {
			return perm, true
		}
	}

	return anything, false
}

func (e *extractor) warnf(format string, args ...any) {
	if e.status == ExitOK {
		e.status = ExitWarning
	}

	fmt.Fprintf(e.stderr, format+"\n", args...)
}

func (e *extractor) errorf(format string, args ...any) {
	e.status = worse(e.status, ExitError)

	fmt.Fprintf(e.stderr, format+"\n", args...)
}

// refused says in Info-ZIP's words what the system refused at an entry's
// own name, which is its status 50: verb is "create" or "delete old".
func (e *extractor) refused(verb, name string, err error) {
	e.status = worse(e.status, ExitDisk)

	fmt.Fprintf(e.stderr, "error:  cannot %s %s\n        %v\n", verb, e.display(name), reason(err))
}

// processed is the name Info-ZIP gives an entry it is unable to process:
// the one stored, less its leading slashes.
func processed(file *zip.File) string {
	return strings.TrimLeft(file.Name, "/")
}

// open is an entry's data, or nothing once the reason is reported. It comes
// before anything is done in the entry's place: what cannot be read
// replaces nothing.
func (e *extractor) open(name string, file *zip.File) (*stream, bool) {
	data, err := e.found.content(file)
	if err == nil {
		return data, true
	}

	if status := skipped(e.stderr, file.Name, err, e.opts.quiet); status != ExitOK {
		e.status = worse(e.status, status)
	} else {
		e.errorf("%s:  %v", e.display(name), err)
	}

	return nil, false
}

// entry extracts one entry: a directory, a symbolic link, or a file. One
// set aside is skipped whatever it is and whatever its name: Info-ZIP sets
// it aside by its header, and looks at nothing else of it.
func (e *extractor) entry(file *zip.File) {
	if e.found.aside(file) != nil {
		_, _ = e.open(file.Name, file)

		return
	}

	name, ok := e.memberName(file)
	if !ok {
		return
	}

	mode := file.Mode()

	switch {
	// By its name alone, as to Info-ZIP: a mode that says directory does not
	// make one of an entry that may carry data.
	case strings.HasSuffix(file.Name, "/"):
		if e.opts.junk {
			return // -j makes no directories
		}

		e.directory(name, file, mode)
	case mode&fs.ModeSymlink != 0:
		e.symlink(name, file, mode)
	default:
		e.file(name, file, mode)
	}
}

// memberName is where an entry lands: leading slashes and, before a slash,
// ".." components dropped, each with Info-ZIP's warning, that of the second
// on standard output and not under -q, an empty or "." one before a slash
// with none, a last one that is "." or ".." as "_" or "__", the base name
// alone under -j, unless -^ without the bytes Info-ZIP leaves out of a name,
// and unless -V without the VMS version number at its end; an empty result
// is nothing to extract, and an error when the slashes were all of the name.
// A file's name that ends with nothing once those are out is Info-ZIP's
// error, after its directories are made.
func (e *extractor) memberName(file *zip.File) (string, bool) {
	raw := file.Name

	name, named := e.unrooted(raw)
	if !named {
		return "", false
	}

	// What follows the last slash, which for a directory is nothing.
	if e.opts.junk {
		name = name[strings.LastIndex(name, "/")+1:]
	}

	// Before a part is looked at: a ".." with such a byte in it is a "..".
	whole := name
	if !e.opts.control {
		name = printing(name)
	}

	parts := strings.Split(name, "/")
	last := len(parts) - 1

	if !e.opts.versions {
		parts[last] = unversioned(parts[last])
	}

	nameless := parts[last] == "" && !partless(whole)
	kept := parts[:0]
	skipped := false

	for index, part := range parts {
		switch {
		case index == last:
			kept = append(kept, reserved(part))
		case part == "..":
			skipped = true
		case part == "" || part == ".":
			// A directory that is none: not part of the name created.
		default:
			kept = append(kept, part)
		}
	}

	// Info-ZIP's, on standard output: neither said nor counted when quiet.
	if skipped && !e.opts.quiet {
		e.status = worse(e.status, ExitWarning)

		fmt.Fprintf(e.stdout, "warning:  skipped \"../\" path component(s) in %s\n", processed(file))
	}

	if nameless {
		if e.parents(strings.Join(kept, "/"), file) {
			e.errorf("mapname:  conversion of %s failed", processed(file))
		}

		return "", false
	}

	name = strings.Trim(strings.Join(kept, "/"), "/")
	if name == "" {
		return "", false
	}

	return name, true
}

// unrooted is a name without its leading slashes, with Info-ZIP's warning
// when it had some; nothing left of it is Info-ZIP's error.
func (e *extractor) unrooted(raw string) (string, bool) {
	name := strings.TrimLeft(raw, "/")
	if name != raw {
		e.warnf("warning:  stripped absolute path spec from %s", raw)
	}

	// Info-ZIP's words for a name it has nothing of to convert.
	if name == "" {
		e.errorf("mapname:  conversion of  failed")

		return "", false
	}

	return name, true
}

// unversioned is the last part of a name without the VMS version number at
// its end: a semicolon that digits alone follow, or nothing.
func unversioned(part string) string {
	semi := strings.LastIndexByte(part, ';')
	if semi < 0 || strings.Trim(part[semi+1:], "0123456789") != "" {
		return part
	}

	return part[:semi]
}

// reserved is the last part of a name as it is created: "." and "..", which
// name no file, are Info-ZIP's "_" and "__".
func reserved(part string) string {
	switch part {
	case ".":
		return "_"
	case "..":
		return "__"
	default:
		return part
	}
}

// partless reports whether a name ends with no part: a directory's, or no
// name at all.
func partless(name string) bool {
	return name == "" || strings.HasSuffix(name, "/")
}

// printing is a name without the bytes Info-ZIP leaves out of one it
// creates: those under a space and, where the path separator is the slash,
// 127 and 255. Its build for Windows keeps those two.
func printing(name string) string {
	kept := make([]byte, 0, len(name))

	for index := range len(name) {
		char := name[index]
		if char < ' ' || filepath.Separator == '/' && (char == deleteByte || char == lastByte) {
			continue
		}

		kept = append(kept, char)
	}

	return string(kept)
}

// display is the name as Info-ZIP prints it: under the -d directory.
func (e *extractor) display(name string) string {
	if e.opts.exdir == "" {
		return name
	}

	return strings.TrimSuffix(e.opts.exdir, "/") + "/" + name
}

func (e *extractor) directory(name string, file *zip.File, mode os.FileMode) {
	if !e.parents(name, file) {
		return
	}

	perm, stored := permissions(file, mode, constants.DirPermissions, anyDirectory)

	// A directory that is already there is not this run's to give a mode or
	// a time to: the entry creates nothing, and nothing is said of it.
	if made, _ := e.mkdir(name, perm|constants.OwnerAccess, file); !made {
		return
	}

	if !stored {
		// A mode made up here takes nothing back from the umask the
		// directory was created through.
		info, err := e.root.Stat(name)
		if err != nil {
			e.warnf("%s:  cannot set mode: %v", e.display(name), reason(err))

			return
		}

		perm &= info.Mode().Perm()
	}

	e.dirs = append(e.dirs, dirEntry{name: name, mode: perm, modTime: modTime(file)})

	if !e.opts.quiet {
		// Named as Info-ZIP's source names it, each directory of the path
		// closed by its slash.
		fmt.Fprintf(e.stdout, "%11s: %s/\n", "creating", e.display(name))
	}
}

// parents creates an entry's parent directories, as Info-ZIP does for an
// archive without directory entries: one at a time, so that the one that
// cannot be had is the one named.
func (e *extractor) parents(name string, file *zip.File) bool {
	parent := path.Dir(name)
	if parent == "." {
		return true
	}

	built := ""

	for part := range strings.SplitSeq(parent, "/") {
		built = path.Join(built, part)

		if _, there := e.mkdir(built, anyDirectory, file); !there {
			return false
		}
	}

	return true
}

// mkdir makes one directory for an entry, and reports whether it made it
// and whether it is there: what is in its place and is no directory, and
// what the system refuses, are said in Info-ZIP's words.
func (e *extractor) mkdir(name string, perm os.FileMode, file *zip.File) (made, there bool) {
	err := e.root.Mkdir(name, perm)
	if err == nil {
		return true, true
	}

	const unable = "\n                 unable to process %s."

	switch info, statErr := e.root.Stat(name); {
	case statErr == nil && info.IsDir():
		return false, true
	case statErr == nil:
		e.errorf("checkdir error:  %s exists but is not directory"+unable, e.display(name), processed(file))
	default:
		e.errorf("checkdir error:  cannot create %s\n                 %v"+unable,
			e.display(name), reason(err), processed(file))
	}

	return false, false
}

// exists is whether an entry's place is taken and must stay so: under -n
// silently, otherwise with the warning that stands for Info-ZIP's prompt.
// Under -o the file or the link there is deleted first, and stays only
// when the system refuses that: a directory stays, as it does to unlink.
func (e *extractor) exists(name string) bool {
	if e.opts.overwrite {
		err := e.unlink(name)
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			return false
		}

		e.refused("delete old", name, err)

		return true
	}

	if _, err := e.root.Lstat(name); err != nil {
		return false
	}

	if !e.opts.never {
		e.warnf("replace %s? not replaced: use -o to overwrite or -n to keep", e.display(name))
	}

	return true
}

func (e *extractor) file(name string, file *zip.File, mode os.FileMode) {
	if data, ok := e.open(name, file); ok {
		e.write(name, file, mode, data)
	}
}

// write extracts a file's data, once it is open.
func (e *extractor) write(name string, file *zip.File, mode os.FileMode, data *stream) {
	if !e.parents(name, file) || e.exists(name) {
		return
	}

	perm, stored := permissions(file, mode, constants.FilePermissions, anyFile)

	// Info-ZIP makes a file with any file's mode and gives it the member's
	// once it is written: one whose method it does not know stays as made.
	if data.data == nil {
		perm = anyFile
	}

	out, err := e.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		e.refused("create", name, err)

		return
	}

	// An entry whose CRC is wrong has all its data, and one that stops
	// inflating the windows written of it: Info-ZIP leaves either, with its
	// mode and its time like any other, and says what is wrong.
	copied := e.found.copyData(out, data)

	// Info-ZIP has made the file before it looks at the method: it stays.
	if errors.Is(copied, errUnknown) {
		_ = out.Close()

		e.warnf("%s:  %v", e.display(name), copied)

		return
	}

	if copied != nil && !kept(copied) {
		_ = out.Close()
		_ = e.root.Remove(name)

		e.errorf("%s:  %v", e.display(name), copied)

		return
	}

	if err := out.Close(); err != nil {
		e.errorf("%s:  %v", e.display(name), reason(err))

		return
	}

	// The stored mode exactly, as Info-ZIP restores it: the create above went
	// through the umask, which is where a mode made up here has to stay.
	if stored {
		if err := e.root.Chmod(name, perm); err != nil {
			e.warnf("%s:  cannot set mode: %v", e.display(name), reason(err))
		}
	}

	// Info-ZIP restores the time it stored; a refusal is not worth the entry.
	_ = e.root.Chtimes(name, modTime(file), modTime(file))

	switch {
	case copied != nil:
		e.damaged(name, data.method, copied)
	case !e.opts.quiet:
		fmt.Fprintf(e.stdout, "%11s: %-22s  \n", verb(data.method), e.display(name))
	}
}

// verb is Info-ZIP's word for what it does to a member's data, by the
// method its local header names.
func verb(method uint16) string {
	switch method {
	case zip.Store:
		return "extracting"
	case shrunk:
		return "unshrinking"
	case imploded:
		return "exploding"
	}

	return "inflating"
}

// damaged says that an entry's data is not what its CRC says, does not
// inflate, or needed another number of bytes than it has, as Info-ZIP
// does: after the line that names the entry, which it leaves open on
// standard output, or with the entry's path when quiet.
func (e *extractor) damaged(name string, method uint16, mismatch error) {
	quiet := e.opts.quiet
	if !quiet {
		fmt.Fprintf(e.stdout, "%11s: %-22s  ", verb(method), e.display(name))
	}

	if _, mismatch = e.fitted(name, mismatch); mismatch == nil {
		return
	}

	e.status = worse(e.status, ExitError)

	inflating := errors.Is(mismatch, errInflate)

	switch {
	case quiet && inflating:
		fmt.Fprintf(e.stderr, uninflatedQuietly, mismatch, e.display(name))
	case quiet:
		fmt.Fprintf(e.stderr, damagedQuietly, e.display(name), mismatch)
	case inflating:
		fmt.Fprintf(e.stderr, uninflated, note(mismatch), mismatch)
	default:
		fmt.Fprintf(e.stderr, " %v\n", mismatch)
	}
}

// fitted says Info-ZIP's lines for data that needed another number of
// bytes than it has, and is what is left to say of the entry, which is
// what its CRC says when that is something, after whether the lines were
// said. Any other damage is left as it is.
func (e *extractor) fitted(name string, damage error) (said bool, rest error) {
	fit, ok := errors.AsType[*misfit](damage)
	if !ok {
		return false, damage
	}

	fmt.Fprint(e.stderr, fit.said(e.opts.quiet, e.display(name)))

	e.status = worse(e.status, fit.status())

	return true, fit.sum
}

// skipped writes Info-ZIP's line for an entry it skips, under the name the
// archive has for it, and is the status that leaves the run with: none for
// any other error. Quiet drops the line of an entry set aside, never the
// password's nor the question.
func skipped(out io.Writer, name string, err error, quiet bool) int {
	switch {
	case errors.Is(err, errPassword):
		fmt.Fprintf(out, "%11s: %-22s  %v\n", "skipping", name, err)

		return ExitPassword
	case errors.Is(err, errQuestion):
		fmt.Fprintf(out, "\n%s:  %v ", name, err)

		return ExitUnsupported
	case errors.Is(err, errAside):
		if !quiet {
			fmt.Fprintf(out, "%11s: %-22s  %v\n", "skipping", name, err)
		}

		return ExitUnsupported
	default:
		return ExitOK
	}
}

// errCRC is Info-ZIP's words for data that is not what the entry's CRC says.
var errCRC = errors.New("bad CRC")

// damagedQuietly is Info-ZIP's line for such an entry where no line has
// named it: under -q, and under -p.
const damagedQuietly = "%-22s  %v\n"

// copyContent writes a member's data; its CRC is checked at its end, and
// the error for one that is wrong carries the two values.
func (a *archive) copyContent(out io.Writer, member *zip.File) error {
	data, err := a.content(member)
	if err != nil {
		return err
	}

	return a.copyData(out, data)
}

// copyData writes a member's data a window at a time, as Info-ZIP does: of
// data that stops inflating, the windows it filled are written and what it
// began of the next one is not.
func (a *archive) copyData(out io.Writer, data *stream) error {
	if a.window == nil {
		a.window = make([]byte, window)
	}

	for {
		held, err := io.ReadFull(data, a.window)
		if errors.Is(err, errInflate) {
			return err //nolint:wrapcheck // the member's own words
		}

		if _, failed := out.Write(a.window[:held]); failed != nil {
			return failed //nolint:wrapcheck // the system's words for what it did not write
		}

		switch {
		case err == nil:
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			return nil
		default:
			return err //nolint:wrapcheck // the member's own words
		}
	}
}

// symlink writes a link's data to the file that stands for it until the
// run's end, as Info-ZIP does, whatever that data is: the file is what is
// left of a link that is not made.
func (e *extractor) symlink(name string, file *zip.File, mode os.FileMode) {
	data, ok := e.open(name, file)
	if !ok {
		return
	}

	// A link with no target is none: Info-ZIP extracts the empty file, or
	// whatever data the member holds all the same.
	if data.plain == 0 {
		e.write(name, file, mode, data)

		return
	}

	if !e.parents(name, file) || e.exists(name) {
		return
	}

	holder, err := e.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, anyFile)
	if err != nil {
		e.refused("create", name, err)

		return
	}

	read := &beginning{length: min(data.plain, linkTargetCap)}
	damage := e.found.copyData(io.MultiWriter(holder, read), data)

	if err := holder.Close(); err != nil {
		e.errorf("%s:  %v", e.display(name), reason(err))

		return
	}

	switch {
	case damage == nil, kept(damage):
		e.target(name, data, read, damage)
	case errors.Is(damage, errUnknown):
		// Info-ZIP has made the file before it looks at the method: it stays.
		e.warnf("%s:  %v", e.display(name), damage)
	default:
		_ = e.root.Remove(name)

		e.errorf("%s:  %v", e.display(name), damage)
	}
}

// beginning keeps the first bytes written to it, as many as its length,
// and counts them all.
type beginning struct {
	kept    []byte
	length  uint64
	written uint64
}

func (b *beginning) Write(data []byte) (int, error) {
	room := b.length - uint64(len(b.kept))
	b.kept = append(b.kept, data[:min(uint64(len(data)), room)]...)
	b.written += uint64(len(data))

	return len(data), nil
}

// target says what Info-ZIP says of a link whose data is in the file that
// stands for it, sound or damaged, and keeps the link to make at the end.
// The target is as many of the first bytes written as the local header
// gives the data, read back from that file by Info-ZIP: where fewer were
// written no link is made, and the file is left as it is: a warning, after
// which the member's line is not ended. A target whose CRC is wrong is a
// target all the same, and what is said of the CRC, or of data that stops
// inflating, is what is said of a file's.
func (e *extractor) target(name string, data *stream, read *beginning, damage error) {
	quiet, inflating := e.opts.quiet, errors.Is(damage, errInflate)

	// A stored link is announced as one; any other by its method.
	announced := "linking"
	if data.method != zip.Store {
		announced = verb(data.method)
	}

	if !quiet {
		fmt.Fprintf(e.stdout, "%11s: %-22s  ", announced, e.display(name))
	}

	warned, damage := e.fitted(name, damage)
	if damage != nil {
		e.status = worse(e.status, ExitError)
	}

	switch {
	case inflating && quiet:
		fmt.Fprintf(e.stderr, uninflatedQuietly, damage, e.display(name))
	case inflating:
		fmt.Fprintf(e.stderr, uninflated, note(damage), damage)
	}

	failed := read.written < data.plain
	if failed {
		fmt.Fprintf(e.stderr, "warning:  symbolic link (%s) failed\n", e.display(name))

		e.status = worse(e.status, ExitWarning)
	} else {
		link := linkTo(name, read.kept, data.plain)
		e.links = append(e.links, link)

		if !quiet {
			fmt.Fprintf(e.stdout, "-> %s ", link.target)
		}
	}

	switch {
	case inflating:
	case damage != nil && quiet:
		fmt.Fprintf(e.stderr, damagedQuietly, e.display(name), damage)
	case damage != nil:
		fmt.Fprintf(e.stderr, " %v\n", damage)
	case !quiet && !failed && !warned:
		fmt.Fprint(e.stdout, "\n")
	}
}

// held is whether the file left for a link is still that file, and holds
// the target alone, read as Info-ZIP reads it: an entry of the same name
// extracted since, under -o, took its place, or the link's data is longer
// than its header said.
func (e *extractor) held(link linkEntry) bool {
	file, err := e.root.Open(link.name)
	if err != nil {
		return false
	}

	defer func() { _ = file.Close() }() // read-only: a close error carries nothing

	// A file of another length is another, or holds more than the target.
	info, err := file.Stat()
	if err != nil || info.Size() < 0 {
		return false
	}

	if uint64(info.Size()) != link.length { // #nosec G115 -- not negative, by the test above
		return false
	}

	data, err := io.ReadAll(io.LimitReader(file, int64(len(link.begins))))

	return err == nil && string(data) == link.begins
}

// finishLinks makes the links, every entry being in place, and lists them
// as Info-ZIP does.
func (e *extractor) finishLinks() {
	if len(e.links) > 0 && !e.opts.quiet {
		fmt.Fprint(e.stdout, "finishing deferred symbolic links:\n")
	}

	for _, link := range e.links {
		// Under -o a later entry of the name is the one kept, as it is of
		// any other name. Info-ZIP's source says so and ends with the status
		// it had; a link that was not made is an error, as it is to the
		// build macOS ships.
		if !e.held(link) {
			fmt.Fprintf(e.stderr, "warning:  deferred symlink (%s) failed:\n          invalid placeholder file\n",
				e.display(link.name))

			e.status = worse(e.status, ExitError)

			continue
		}

		if !e.opts.quiet {
			fmt.Fprintf(e.stdout, "  %-22s -> %s\n", e.display(link.name), link.target)
		}

		// A placeholder that stays is what the link then fails on.
		_ = e.root.Remove(link.name)

		if err := e.root.Symlink(link.target, link.name); err != nil {
			e.errorf("symlink error: %v", reason(err))
		}
	}
}

// finishDirs applies the directories' modes and times, deepest first, now
// that nothing more lands under them.
func (e *extractor) finishDirs() {
	for _, dir := range slices.Backward(e.dirs) {
		if err := e.root.Chmod(dir.name, dir.mode); err != nil {
			e.warnf("%s:  cannot set mode: %v", e.display(dir.name), reason(err))
		}

		_ = e.root.Chtimes(dir.name, dir.modTime, dir.modTime)
	}
}

// modTime is an entry's time as Info-ZIP restores it: the universal time
// its extra fields hold, otherwise the DOS wall clock read as local time.
func modTime(file *zip.File) time.Time {
	return ziptime.Of(&file.FileHeader)
}

// reason is the OS's reason alone: the path is already in the message.
func reason(err error) error {
	if pathErr, ok := errors.AsType[*os.PathError](err); ok {
		return strerror.Of(pathErr.Err)
	}

	if linkErr, ok := errors.AsType[*os.LinkError](err); ok {
		return strerror.Of(linkErr.Err)
	}

	return err
}
