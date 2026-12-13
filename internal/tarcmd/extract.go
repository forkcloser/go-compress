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
	errAboveRoot       = errors.New("Member name resolves above the file system root")
	errOtherVolume     = errors.New("Member name is on another volume")
)

// extractor writes an archive's entries under one directory, through an
// os.Root so that no entry, however named, lands or links outside it.
type extractor struct {
	opts    *options
	members *selection
	// root is -C's directory, or under -P the file system root of -C's
	// volume, with base -C's absolute path: -P names are where they say.
	root *os.Root
	base string
	// in is the directory the last -P name was in, as it was spelled, and
	// found the one the system finds for it: forgotten when a link is
	// made, which may be on that spelling's way.
	in, found string
	stdout    io.Writer
	stderr    io.Writer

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
}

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
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return archiveError(err)
		}

		e.entry(reader, header)
	}

	for _, name := range e.members.missing() {
		e.reportf("%s: Not found in archive", name)
	}

	e.finishDirs()

	return nil
}

// entry extracts one header's entry, whose content reader is positioned at.
func (e *extractor) entry(reader *tar.Reader, header *tar.Header) {
	if header.Typeflag == tar.TypeXGlobalHeader {
		return
	}

	if !e.members.take(header.Name) || excluded(e.opts.excludes, header.Name) {
		return
	}

	name, ok := e.memberName(header.Name, header.Typeflag == tar.TypeDir)
	if !ok {
		return
	}

	if e.opts.verbose {
		fmt.Fprintln(e.stdout, header.Name)
	}

	if name == "" {
		return // the archive's own root, destDir itself
	}

	var err error

	switch header.Typeflag {
	case tar.TypeDir:
		err = e.dir(name, header)
	case tar.TypeReg, tar.TypeGNUSparse:
		err = e.file(reader, name, header)
	case tar.TypeSymlink:
		err, e.in = e.symlink(name, header), ""
	case tar.TypeLink:
		// It may be one more name for a symbolic link.
		err, e.in = e.hardlink(name, header), ""
	default:
		err = fmt.Errorf("%w: %q", errUnsupportedType, header.Typeflag)
	}

	if err != nil {
		e.reportf("%s: %v", header.Name, err)
	}
}

// memberName turns an archive name into the path under the root: forward
// slashes, a leading slash dropped (with a warning, once), the first
// --strip-components elements dropped (an entry with no more is skipped),
// and no ".." element (such an entry is refused). The second result is
// false for an entry to skip.
func (e *extractor) memberName(archiveName string, isDir bool) (string, bool) {
	if e.opts.absoluteNames {
		return e.absoluteName(archiveName, isDir)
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
// keeps a leading slash and "..". It is the path the system finds for the
// name's elements from where it starts: see find. A directory's own name is
// followed too, where it is a link to one. The result is the path under
// the file system root e.root is opened at.
func (e *extractor) absoluteName(archiveName string, isDir bool) (string, bool) {
	full, elements, ok := e.origin(archiveName)
	if !ok {
		return "", false
	}

	if last := len(elements) - 1; last >= 0 {
		// An archive's entries come directory by directory.
		if in := full + "\x00" + strings.Join(elements[:last], "/"); in != e.in {
			e.in, e.found = in, find(full, elements[:last])
		}

		// The entry's own name is not followed: it is replaced, but for a
		// directory, which is the one a link there leads to.
		full = filepath.Join(e.found, elements[last])
		if isDir {
			full = find(e.found, elements[last:])
		}
	}

	name, err := filepath.Rel(filepath.VolumeName(full)+string(filepath.Separator), full)
	if err != nil || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
		e.reportf("%s: %v", archiveName, errAboveRoot)

		return "", false
	}

	if name == "." {
		return "", true
	}

	return filepath.ToSlash(name), true
}

// origin is where a -P name starts, the root for an absolute one and -C's
// directory for any other, and its elements from there: the first
// --strip-components are dropped, ".." counting as one, and the last
// result is false for a name that has no more.
func (e *extractor) origin(archiveName string) (start string, elements []string, ok bool) {
	native := filepath.FromSlash(archiveName)
	volume := filepath.VolumeName(native)

	elements = elementsOf(native[len(volume):])
	if len(elements) < e.opts.stripComponents {
		return "", nil, false
	}

	root := filepath.VolumeName(e.base)

	// Before anything is looked for under the name.
	if volume != "" && !sameVolume(volume, root) {
		e.reportf("%s: %v", archiveName, errOtherVolume)

		return "", nil, false
	}

	start = e.base

	if filepath.IsAbs(native) || strings.HasPrefix(archiveName, "/") {
		start = root + string(filepath.Separator)
	}

	return start, elements[e.opts.stripComponents:], true
}

// elementsOf is a path's elements, the empty ones and "." left out.
func elementsOf(name string) []string {
	var elements []string

	for element := range strings.SplitSeq(filepath.ToSlash(name), "/") {
		if element != "" && element != "." {
			elements = append(elements, element)
		}
	}

	return elements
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

// find is the path the system finds for elements from start, a directory
// with no symbolic link in its own name: a link is followed, and a ".." is
// then the parent of where it led, not of the link. os.Root would follow
// neither a link that names its target from the root, nor one out of a
// root: under -P a path from the file system root meets the first wherever
// the system has one. From the first element that cannot be followed, the
// rest is taken by its spelling: there is nothing there to follow.
func find(start string, elements []string) string {
	links := 0
	here, taken := walk(start, elements, &links)

	return filepath.Join(here, filepath.Join(elements[taken:]...))
}

// maxLinks is how many symbolic links one name may go through, the
// system's own bound on a loop of them.
const maxLinks = 255

// walk goes from here, a directory with no symbolic link in its name,
// through elements as the system would, and stops before the first one it
// cannot follow: its results are where it got to and how many it took.
func walk(here string, elements []string, links *int) (string, int) {
	for taken, element := range elements {
		if element == ".." {
			here = filepath.Dir(here)

			continue
		}

		next := filepath.Join(here, element)

		info, err := os.Lstat(next)
		if err != nil {
			return here, taken
		}

		if info.Mode()&fs.ModeSymlink != 0 {
			led, ok := follow(here, next, links)
			if !ok {
				return here, taken
			}

			next = led
		}

		here = next
	}

	return here, len(elements)
}

// follow is where the symbolic link, one in the directory dir, leads, when
// all of its target is there. Not filepath.EvalSymlinks: a target on
// another volume is not followed, and nothing is asked of that volume,
// which may be a share on a host the archive chose when it made the link.
func follow(dir, link string, links *int) (string, bool) {
	*links++

	target, err := os.Readlink(link)
	if err != nil || *links > maxLinks {
		return "", false
	}

	volume := filepath.VolumeName(target)
	root := filepath.VolumeName(dir)
	below := target[len(volume):]
	rooted := below != "" && os.IsPathSeparator(below[0])

	// A drive without a separator is that drive's own current directory.
	if target == "" || volume != "" && (!rooted || !sameVolume(volume, root)) {
		return "", false
	}

	start := dir
	if rooted {
		start = root + string(filepath.Separator)
	}

	elements := elementsOf(below)
	led, taken := walk(start, elements, links)

	return led, taken == len(elements)
}

func (e *extractor) dir(name string, header *tar.Header) error {
	if err := e.root.MkdirAll(name, perm(header)|constants.OwnerAccess); err != nil {
		return fmt.Errorf("Cannot mkdir: %w", errReason(err))
	}

	e.dirs = append(e.dirs, dirEntry{name: name, mode: special(header), modTime: header.ModTime})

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

	if err := writeContent(f, reader, header); err != nil {
		_ = f.Close()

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
	target, ok := e.memberName(header.Linkname, false)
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

// prepare makes room for a non-directory entry: its parent exists and
// nothing but a directory stays at its name (a directory there is an
// error, as it is for tar).
func (e *extractor) prepare(name string) error {
	if parent := path.Dir(name); parent != "." {
		if err := e.root.MkdirAll(parent, constants.DirPermissions); err != nil {
			return fmt.Errorf("Cannot mkdir: %w", errReason(err))
		}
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

// finishDirs applies the directories' modes (under -p) and times (unless
// -m), deepest first, so a parent's time is not moved by its children.
func (e *extractor) finishDirs() {
	for _, dir := range slices.Backward(e.dirs) {
		if e.opts.samePermissions {
			if err := e.root.Chmod(dir.name, dir.mode); err != nil {
				e.reportf("%s: Cannot change mode: %v", dir.name, errReason(err))
			}
		}

		if !e.opts.touch {
			if err := e.root.Chtimes(dir.name, dir.modTime, dir.modTime); err != nil {
				e.reportf("%s: Cannot utime: %v", dir.name, errReason(err))
			}
		}
	}
}

func (e *extractor) reportf(format string, args ...any) {
	e.failed = true

	fmt.Fprintf(e.stderr, "tar: "+format+"\n", args...)
}
