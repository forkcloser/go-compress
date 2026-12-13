package tarcmd

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/forkcloser/go-compress/internal/constants"
	"github.com/forkcloser/go-compress/internal/sparse"
)

const (
	// specialBits are what -p restores beyond the permissions; os.Root
	// refuses them at creation, so they are applied afterwards.
	specialBits = fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky
)

var (
	errDotDot          = errors.New("Member name contains '..'")
	errIsDir           = errors.New("Is a directory")
	errUnsupportedType = errors.New("Cannot mknod: entry type is not supported")
	errLinkTarget      = errors.New("Cannot hard link: target not extracted")
	errOtherVolume     = errors.New("Member name is on another volume")
)

// extractor writes an archive's entries under one directory, through an
// os.Root so that no entry, however named, lands or links outside it.
type extractor struct {
	opts    *options
	members *selection
	// root is -C's directory, or under -P the file system root of -C's
	// volume, with base -C's absolute path: -P names are where they say.
	root   *os.Root
	base   string
	stdout io.Writer
	stderr io.Writer

	// dirs are the directories extracted, in order, for the modes and
	// times set once their content is in place.
	dirs []dirEntry

	warnedLeadingSlash bool
	failed             bool
}

type dirEntry struct {
	name    string
	mode    os.FileMode
	modTime time.Time
	// made is whether this run created the directory for this entry: its
	// mode is then the entry's with the owner's access added, less the
	// umask, and without -p the addition is what there is to take back.
	made bool
}

// anyDirectory is what a directory no entry describes is made with, for the
// umask to take from.
const anyDirectory os.FileMode = 0o777

// perm is the nine permission bits of a header's mode, what an entry is
// created with.
func perm(header *tar.Header) os.FileMode {
	return os.FileMode(header.Mode) & os.ModePerm // #nosec G115 -- masked to nine bits
}

// special is the mode -p restores: the permissions with the setuid, setgid
// and sticky bits.
func special(header *tar.Header) os.FileMode {
	return header.FileInfo().Mode() & (os.ModePerm | specialBits)
}

// extract reads every entry and extracts it; an entry's own failure is
// reported and the run goes on, a broken archive ends it.
func (e *extractor) extract(reader *tar.Reader) error {
	for first := true; ; first = false {
		header, err := reader.Next()
		if isEOF(err) {
			break
		}

		if err != nil {
			return archiveError(archiveName(e.opts), first, err)
		}

		if err := e.entry(reader, header); err != nil {
			return archiveError(archiveName(e.opts), false, err)
		}
	}

	for _, name := range e.members.missing() {
		e.reportf("%s: Not found in archive", name)
	}

	e.finishDirs()

	return nil
}

// entry extracts one header's entry, whose content reader is positioned at.
// Its own failure is reported; the error returned is the archive's, whose
// reader failed under the entry's content.
func (e *extractor) entry(reader *tar.Reader, header *tar.Header) error {
	if header.Typeflag == tar.TypeXGlobalHeader {
		return nil
	}

	if !e.members.take(header.Name) || excluded(e.opts.excludes, header.Name) {
		return nil
	}

	name, ok := e.memberName(header.Name)
	if !ok {
		return nil
	}

	if e.opts.verbose {
		fmt.Fprintln(e.stdout, header.Name)
	}

	if name == "" {
		return nil // the archive's own root, destDir itself
	}

	var err error

	switch header.Typeflag {
	case tar.TypeDir:
		err = e.dir(name, header)
	case tar.TypeReg, tar.TypeGNUSparse, tar.TypeCont:
		err = e.file(reader, name, header)
	case tar.TypeSymlink:
		err = e.symlink(name, header)
	case tar.TypeLink:
		err = e.hardlink(name, header)
	default:
		err = fmt.Errorf("%w: %q", errUnsupportedType, header.Typeflag)
	}

	if failure, ok := errors.AsType[*readError](err); ok {
		return failure.err
	}

	if err != nil {
		e.reportf("%s: %v", header.Name, err)
	}

	return nil
}

// readError is the archive's reader failing while an entry's content was
// read: no fault of the entry's, and the end of the run.
type readError struct{ err error }

func (r *readError) Error() string { return r.err.Error() }

// content is an entry's content, and the error reading it failed with: a
// copy returns its reader's error and its writer's alike.
type content struct {
	io.Reader

	err error
}

func (c *content) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	if err != nil && err != io.EOF {
		c.err = err
	}

	return n, err //nolint:wrapcheck // io.EOF must reach the copy unwrapped
}

// memberName turns an archive name into the path under the root: forward
// slashes, a leading slash dropped (with a warning, once), the first
// --strip-components elements dropped (an entry with no more is skipped),
// and no ".." element (such an entry is refused). The second result is
// false for an entry to skip.
func (e *extractor) memberName(archiveName string) (string, bool) {
	if e.opts.absoluteNames {
		return e.absoluteName(archiveName)
	}

	name := archiveName

	if strings.HasPrefix(name, "/") {
		if !e.warnedLeadingSlash {
			e.warnedLeadingSlash = true

			fmt.Fprintln(e.stderr, "tar: Removing leading `/' from member names")
		}

		name = strings.TrimLeft(name, "/")
	}

	var elements []string

	for element := range strings.SplitSeq(name, "/") {
		switch element {
		case "", ".":
			continue
		case "..":
			e.reportf("%s: %v", archiveName, errDotDot)

			return "", false
		}

		elements = append(elements, element)
	}

	if len(elements) < e.opts.stripComponents {
		return "", false
	}

	return path.Join(elements[e.opts.stripComponents:]...), true
}

// absoluteName is memberName under -P: GNU tar's --absolute-names, which
// keeps a leading slash and "..". An absolute name is that path; a relative
// one is under -C's directory, ".." resolved against it. The result is the
// path under the file system root e.root is opened at, which is one
// volume's: a name on another is refused. --strip-components drops leading
// elements first, ".." counting as one.
func (e *extractor) absoluteName(archiveName string) (string, bool) {
	native := filepath.FromSlash(archiveName)
	volume := filepath.VolumeName(native)

	var elements []string

	for element := range strings.SplitSeq(filepath.ToSlash(native[len(volume):]), "/") {
		if element != "" && element != "." {
			elements = append(elements, element)
		}
	}

	if len(elements) < e.opts.stripComponents {
		return "", false
	}

	root := filepath.VolumeName(e.base)

	if volume != "" && !sameVolume(volume, root) {
		e.reportf("%s: %v", archiveName, errOtherVolume)

		return "", false
	}

	under := ""
	if !filepath.IsAbs(native) && !strings.HasPrefix(archiveName, "/") {
		under = filepath.ToSlash(e.base[len(root):])
	}

	// Cleaned from a separator: ".." stops at the root, as the system has
	// it. From one alone: two would begin a UNC name.
	below := strings.TrimLeft(under+"/"+path.Join(elements[e.opts.stripComponents:]...), "/")

	return filepath.ToSlash(filepath.Clean("/" + below))[1:], true
}

// sameVolume is whether two volume names are one volume, by their spelling
// alone. Never by asking the file system: one of them is the archive's, and
// to ask about a share is to connect to its host.
func sameVolume(one, other string) bool {
	return strings.EqualFold(plainVolume(one), plainVolume(other))
}

// plainVolume is a volume name without the device prefix Windows lets it
// carry: \\?\C: is C:, and \\?\UNC\host\share is \\host\share.
func plainVolume(volume string) string {
	const share = `UNC\`

	for _, device := range []string{`\\?\`, `\\.\`, `\??\`} {
		rest, ok := strings.CutPrefix(volume, device)
		if !ok {
			continue
		}

		if len(rest) >= len(share) && strings.EqualFold(rest[:len(share)], share) {
			return `\\` + rest[len(share):]
		}

		return rest
	}

	return volume
}

func (e *extractor) dir(name string, header *tar.Header) error {
	// Its parents first: MkdirAll alone would make them with its mode.
	if err := e.parents(name); err != nil {
		return err
	}

	_, err := e.root.Lstat(name)
	made := errors.Is(err, fs.ErrNotExist)

	if err := e.root.MkdirAll(name, perm(header)|constants.OwnerAccess); err != nil {
		return fmt.Errorf("Cannot mkdir: %w", errReason(err))
	}

	e.dirs = append(e.dirs, dirEntry{name: name, mode: special(header), modTime: header.ModTime, made: made})

	return nil
}

func (e *extractor) file(reader io.Reader, name string, header *tar.Header) error {
	if err := e.prepare(name); err != nil {
		return err
	}

	// O_EXCL: prepare removed what was there, so a name that now exists is
	// one that appeared since, not one to follow.
	f, err := e.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm(header))
	if err != nil {
		return fmt.Errorf("Cannot open: %w", errReason(err))
	}

	from := &content{Reader: reader}

	if err := writeContent(f, from, header); err != nil {
		_ = f.Close()

		if from.err != nil {
			return &readError{err: from.err}
		}

		return fmt.Errorf("Cannot write: %w", errReason(err))
	}

	if err := f.Close(); err != nil {
		return fmt.Errorf("Cannot close: %w", errReason(err))
	}

	if e.opts.samePermissions {
		if err := e.root.Chmod(name, special(header)); err != nil {
			return fmt.Errorf("Cannot change mode: %w", errReason(err))
		}
	}

	if !e.opts.touch {
		if err := e.root.Chtimes(name, header.ModTime, header.ModTime); err != nil {
			return fmt.Errorf("Cannot utime: %w", errReason(err))
		}
	}

	return nil
}

// writeContent writes a member's content to its file. A sparse member reads
// as its whole size, the holes as zeros: they are left as holes, as GNU tar
// leaves them.
func writeContent(file *os.File, reader io.Reader, header *tar.Header) error {
	if !sparse.Member(header) {
		_, err := io.Copy(file, reader)

		return err //nolint:wrapcheck // worded by the caller
	}

	holes, err := sparse.NewWriter(file, header.Size)
	if err != nil {
		return err
	}

	if _, err := io.Copy(holes, reader); err != nil {
		// The file got its size first: what is left is as long as what
		// was written of it, as any file that failed is.
		if written, seekErr := file.Seek(0, io.SeekCurrent); seekErr == nil {
			_ = file.Truncate(written)
		}

		return err //nolint:wrapcheck // worded by the caller
	}

	return nil
}

func (e *extractor) symlink(name string, header *tar.Header) error {
	if err := e.prepare(name); err != nil {
		return err
	}

	if err := e.root.Symlink(header.Linkname, name); err != nil {
		return fmt.Errorf("Cannot create symlink to %q: %w", header.Linkname, errReason(err))
	}

	return nil
}

// hardlink links name to an entry extracted earlier; the link's target is an
// archive name too, subject to the same stripping.
func (e *extractor) hardlink(name string, header *tar.Header) error {
	target, ok := e.memberName(header.Linkname)
	if !ok || target == "" {
		return fmt.Errorf("%w: %q", errLinkTarget, header.Linkname)
	}

	if err := e.prepare(name); err != nil {
		return err
	}

	if err := e.root.Link(target, name); err != nil {
		return fmt.Errorf("Cannot hard link to %q: %w", header.Linkname, errReason(err))
	}

	return nil
}

// parents makes the directories an entry lies under that are not there, as
// any directory is made: the archive says nothing of them, so the umask
// alone decides what they are.
func (e *extractor) parents(name string) error {
	if parent := path.Dir(name); parent != "." {
		if err := e.root.MkdirAll(parent, anyDirectory); err != nil {
			return fmt.Errorf("Cannot mkdir: %w", errReason(err))
		}
	}

	return nil
}

// prepare makes room for a non-directory entry: its parent exists and
// nothing but a directory stays at its name (a directory there is an
// error, as it is for tar).
func (e *extractor) prepare(name string) error {
	if err := e.parents(name); err != nil {
		return err
	}

	info, err := e.root.Lstat(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		return fmt.Errorf("Cannot stat: %w", errReason(err))
	}

	if info.IsDir() {
		return fmt.Errorf("Cannot open: %w", errIsDir)
	}

	if err := e.root.Remove(name); err != nil {
		return fmt.Errorf("Cannot unlink: %w", errReason(err))
	}

	return nil
}

// finishDirs applies the directories' modes and times (unless -m), deepest
// first, so a parent's time is not moved by its children. The mode is the
// entry's under -p; without it, a directory made for its entry loses the
// owner's access it was lent to be filled and is left at the entry's mode
// less the umask, as a file is.
func (e *extractor) finishDirs() {
	for _, dir := range slices.Backward(e.dirs) {
		switch {
		case e.opts.samePermissions:
			if err := e.root.Chmod(dir.name, dir.mode); err != nil {
				e.reportf("%s: Cannot change mode: %v", dir.name, errReason(err))
			}
		case dir.made:
			e.takeBack(dir)
		}

		if !e.opts.touch {
			if err := e.root.Chtimes(dir.name, dir.modTime, dir.modTime); err != nil {
				e.reportf("%s: Cannot utime: %v", dir.name, errReason(err))
			}
		}
	}
}

// takeBack removes from a directory this run made the owner's bits its
// entry does not have. What the umask left of the others, and a setgid bit
// the parent handed down, stay. Windows gives a directory no mode, so
// nothing was lent there, and a Chmod would only mark it read-only.
func (e *extractor) takeBack(dir dirEntry) {
	lent := constants.OwnerAccess &^ dir.mode
	if lent == 0 || runtime.GOOS == "windows" {
		return
	}

	info, err := e.root.Lstat(dir.name)
	if err != nil {
		e.reportf("%s: Cannot stat: %v", dir.name, errReason(err))

		return
	}

	if err := e.root.Chmod(dir.name, info.Mode()&(os.ModePerm|specialBits)&^lent); err != nil {
		e.reportf("%s: Cannot change mode: %v", dir.name, errReason(err))
	}
}

func (e *extractor) reportf(format string, args ...any) {
	e.failed = true

	fmt.Fprintf(e.stderr, "tar: "+format+"\n", args...)
}
