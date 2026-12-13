/*
   Copyright Mycophonic.
   Copyright Forkcloser.

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
*/

package compress

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"time"

	"github.com/forkcloser/go-compress/internal/codec"
	"github.com/forkcloser/go-compress/internal/constants"
	"github.com/forkcloser/go-compress/internal/sparse"
)

// Tar returns a reader that yields a tar archive of fsys, as archive/tar's
// Writer.AddFS writes the tree: every directory, regular file and symlink,
// in walk order, with names relative to the root of fsys. A symlink is
// read through fs.ReadLinkFS, which os.DirFS and an os.Root's FS are: in a
// tree that is not one, it fails the archive. So does a file of any other
// kind, as AddFS refuses it; a caller with such files in the tree passes a
// filtered fs.FS. A time is carried as the second it is in, where AddFS
// rounds it to the nearest one. A failure to read the tree is
// ErrSource; a Read after Close is ErrClosed. The caller must close the
// returned ReadCloser.
func Tar(fsys fs.FS) io.ReadCloser {
	pipeReader, pipeWriter := io.Pipe()

	go func() {
		_ = pipeWriter.CloseWithError(writeTar(pipeWriter, fsys))
	}()

	return &compressed{reader: pipeReader}
}

// writeTar archives fsys into w and names what ended it: the tree's failure
// to be read (ErrSource) or the consumer closing the pipe under the writer
// (ErrClosed); nil for a clean end.
func writeTar(w io.Writer, fsys fs.FS) error {
	destination := &trackedWriter{writer: w}
	tarWriter := tar.NewWriter(destination)

	err := fs.WalkDir(fsys, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}

		return addEntry(tarWriter, fsys, name, entry)
	})
	if err == nil {
		// The last entry's shortfall, a file shorter than its directory
		// entry announced, surfaces here: the tree's fault, as a read
		// failure is, unless the pipe itself failed.
		err = tarWriter.Close()
	}

	switch {
	case err == nil:
		return nil
	case destination.err != nil:
		return fmt.Errorf("%w: %w", ErrClosed, err)
	default:
		return fmt.Errorf("%w: %w", ErrSource, err)
	}
}

var errIrregular = errors.New("cannot add non-regular file")

// addEntry writes one entry of the tree as Writer.AddFS does, but for its
// time: the writer rounds one to the nearest second, which dates half the
// files after they were written.
//
//nolint:wrapcheck // writeTar names every failure
func addEntry(tarWriter *tar.Writer, fsys fs.FS, name string, entry fs.DirEntry) error {
	info, err := entry.Info()
	if err != nil {
		return err
	}

	target := ""

	switch kind := entry.Type(); {
	case kind == fs.ModeSymlink:
		if target, err = fs.ReadLink(fsys, name); err != nil {
			return err
		}
	case !kind.IsRegular() && kind != fs.ModeDir:
		return fmt.Errorf("%s: %w", name, errIrregular)
	}

	header, err := tar.FileInfoHeader(info, target)
	if err != nil {
		return err
	}

	header.Name = name
	if entry.IsDir() {
		header.Name += "/"
	}

	header.ModTime = header.ModTime.Truncate(time.Second)

	if err = tarWriter.WriteHeader(header); err != nil {
		return err
	}

	if !entry.Type().IsRegular() {
		return nil
	}

	file, err := fsys.Open(name)
	if err != nil {
		return err
	}

	defer func() { _ = file.Close() }()

	_, err = io.Copy(tarWriter, file)

	return err
}

// trackedWriter remembers whether the writer under the archive failed, so
// an error out of the walk can be told apart from the tree's.
type trackedWriter struct {
	writer io.Writer
	err    error
}

func (t *trackedWriter) Write(p []byte) (int, error) {
	n, err := t.writer.Write(p)
	if err != nil && t.err == nil {
		t.err = err
	}

	return n, err //nolint:wrapcheck // the pipe's own error, named by writeTar
}

// Untar extracts a tar archive from reader into root: its directories, with
// the module's directory permissions, and its regular files, with the
// module's file permissions; the archive's own modes are not applied, and
// every other kind of entry, symlinks included, is skipped. A file the
// archive types as contiguous is a regular file. A sparse file
// is extracted with its holes left as holes: it takes on disk about what
// the archive carries of it, and the time to pass over the rest, which
// grows with the size it states. That size is the archive's to state,
// whatever its own length, and nothing stops Untar while it passes over a
// hole: an archive that is not trusted can keep it for as long a file as
// the filesystem allows. Every create
// goes through root, which confines it to the root's directory at the OS
// level: an entry named to land outside, by "..", an absolute name or a
// symlink in the tree, is refused by root, and that refusal, like any
// failure to create, is ErrDestination with root's error in the chain. An
// archive that does not parse is ErrCorrupt; a reader that fails is
// ErrSource.
//
// Untar reads reader to its end, not to the archive's: a compressed stream
// keeps its check after the archive's last block, and what Decompress
// returns has checked nothing until it is read whole. A failure there is
// Untar's error like any other, with the entries read before it already
// extracted. What follows the archive is read and discarded: nothing of
// reader is left for its caller, and a reader that does not end, a
// connection kept open after the archive say, keeps Untar until it does.
func Untar(reader io.Reader, root *os.Root) error {
	source := codec.Track(reader)
	tarReader := tar.NewReader(source)

	for {
		header, err := tarReader.Next()
		// The end is io.EOF itself: an error that wraps it is a failure.
		if err == io.EOF {
			return rest(source)
		}

		// A name archive/tar calls insecure, when the process is set to
		// have them reported, comes with its header: where a name may
		// land is root's to settle.
		if err != nil && (header == nil || !errors.Is(err, tar.ErrInsecurePath)) {
			return source.Classify(err)
		}

		if err := untarEntry(tarReader, source, header, root); err != nil {
			return err
		}
	}
}

// rest reads what follows the archive, to the end of its reader. The
// archive's end is not the reader's: a decoder that was not asked for the
// end of its stream has not checked it.
func rest(source *codec.Source) error {
	if _, err := io.Copy(io.Discard, source); err != nil {
		return source.Classify(err)
	}

	return nil
}

// untarEntry extracts the entry header describes, whose content tarReader is
// positioned at. Names are slash-separated and may start with "./" or be
// "./" itself, the root entry most archives open with.
func untarEntry(tarReader *tar.Reader, source *codec.Source, header *tar.Header, root *os.Root) error {
	name := path.Clean(header.Name)

	switch header.Typeflag {
	case tar.TypeDir:
		if err := root.MkdirAll(name, constants.DirPermissions); err != nil {
			return fmt.Errorf("%w: mkdir %s: %w", ErrDestination, header.Name, err)
		}
	case tar.TypeReg, tar.TypeGNUSparse, tar.TypeCont:
		if dir := path.Dir(name); dir != "." {
			if err := root.MkdirAll(dir, constants.DirPermissions); err != nil {
				return fmt.Errorf("%w: mkdir %s: %w", ErrDestination, dir, err)
			}
		}

		if err := extractFile(root, name, tarReader, source, header); err != nil {
			return fmt.Errorf("write %s: %w", header.Name, err)
		}
	default:
		// Symlinks, devices, pipes: skipped.
	}

	return nil
}

// extractFile writes the entry's content to name under root, a sparse
// entry's with its holes left out. A file whose
// content could not be written whole is removed, so a failed extraction
// leaves no partial file that a later run would take for the entry.
func extractFile(
	root *os.Root, name string, content io.Reader, source *codec.Source, header *tar.Header,
) error {
	out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, constants.FilePermissions)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDestination, err)
	}

	file := &trackedWriter{writer: out}

	if sparse.Member(header) {
		holes, err := sparse.NewWriter(out, header.Size)
		if err != nil {
			_ = out.Close()
			_ = root.Remove(name)

			return fmt.Errorf("%w: %w", ErrDestination, err)
		}

		file.writer = holes
	}

	if _, err := io.Copy(file, content); err != nil {
		_ = out.Close()
		_ = root.Remove(name)

		// io.Copy's error is the file's when it recorded one; otherwise the
		// content's: the source failed, or the archive ends inside the
		// entry, which the source tracker names ErrSource or ErrCorrupt.
		if file.err != nil {
			return fmt.Errorf("%w: %w", ErrDestination, err)
		}

		return source.Classify(err)
	}

	if err := out.Close(); err != nil {
		_ = root.Remove(name)

		return fmt.Errorf("%w: %w", ErrDestination, err)
	}

	return nil
}
