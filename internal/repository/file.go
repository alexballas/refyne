package repository

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	fyne "github.com/alexballas/refyne/v2"
	"github.com/alexballas/refyne/v2/storage"
	"github.com/alexballas/refyne/v2/storage/repository"
)

// declare conformance with repository types
var (
	_ repository.Repository             = (*FileRepository)(nil)
	_ repository.WritableRepository     = (*FileRepository)(nil)
	_ repository.DeleteAllRepository    = (*FileRepository)(nil)
	_ repository.AppendableRepository   = (*FileRepository)(nil)
	_ repository.HierarchicalRepository = (*FileRepository)(nil)
	_ repository.ListableRepository     = (*FileRepository)(nil)
	_ repository.MovableRepository      = (*FileRepository)(nil)
	_ repository.CopyableRepository     = (*FileRepository)(nil)
)

var (
	_ fyne.URIReadCloser     = (*file)(nil)
	_ fyne.URIReadSeekCloser = (*file)(nil)
	_ fyne.URIWriteCloser    = (*file)(nil)

	_ repository.SeekableReadableRepository = (*FileRepository)(nil)
)

type file struct {
	*os.File
	uri fyne.URI
}

func (f *file) URI() fyne.URI {
	return f.uri
}

// FileRepository implements a simple wrapper around Go's filesystem
// interface libraries. It should be registered by the driver on platforms
// where it is appropriate to do so.
//
// This repository is suitable to handle the file:// scheme.
//
// Since: 2.0
type FileRepository struct{}

// NewFileRepository creates a new FileRepository instance.
// The caller needs to call repository.Register() with the result of this function.
//
// Since: 2.0
func NewFileRepository() *FileRepository {
	return &FileRepository{}
}

// Exists checks if the given URI exists.
//
// Since: 2.0
func (r *FileRepository) Exists(u fyne.URI) (bool, error) {
	p := repository.LocalPath(u)
	_, err := os.Stat(p)
	if err == nil {
		return true, nil
	} else if os.IsNotExist(err) {
		return false, nil
	}

	return false, err
}

// Reader returns a reader for the given URI.
//
// Since: 2.0
func (r *FileRepository) Reader(u fyne.URI) (fyne.URIReadCloser, error) {
	return openFile(u, false, false)
}

// ReaderSeeker returns a seekable reader for the given URI.
//
// Since: 2.8
func (r *FileRepository) ReaderSeeker(u fyne.URI) (fyne.URIReadSeekCloser, error) {
	f, err := OpenSeekable(repository.LocalPath(u))
	if err != nil {
		return nil, err
	}

	return &file{File: f, uri: u}, nil
}

// CanRead checks if the given URI can be read.
//
// Since: 2.0
func (r *FileRepository) CanRead(u fyne.URI) (bool, error) {
	f, err := os.OpenFile(repository.LocalPath(u), os.O_RDONLY, 0o666)
	if err != nil {
		if os.IsPermission(err) || os.IsNotExist(err) {
			return false, nil
		}

		return false, err
	}

	return true, f.Close()
}

// Destroy tears down the repository for the specified scheme.
func (r *FileRepository) Destroy(scheme string) {
	// do nothing
}

// Writer returns a truncating writer for the given URI.
//
// Since: 2.0
func (r *FileRepository) Writer(u fyne.URI) (fyne.URIWriteCloser, error) {
	return openFile(u, true, true)
}

// Appender returns a writer that appends to the given URI.
//
// Since: 2.6
func (r *FileRepository) Appender(u fyne.URI) (fyne.URIWriteCloser, error) {
	return openFile(u, true, false)
}

// CanWrite checks if the given URI can be written.
//
// Since: 2.0
func (r *FileRepository) CanWrite(u fyne.URI) (bool, error) {
	f, err := os.OpenFile(repository.LocalPath(u), os.O_WRONLY, 0o666)
	if err != nil {
		if os.IsPermission(err) {
			return false, nil
		}

		if os.IsNotExist(err) {
			// We may need to do extra logic to check if the
			// directory is writable, but presumably the
			// IsPermission check covers this.
			return true, nil
		}

		return false, err
	}

	return true, f.Close()
}

// Delete deletes the given URI.
//
// Since: 2.0
func (r *FileRepository) Delete(u fyne.URI) error {
	return os.Remove(repository.LocalPath(u))
}

// DeleteAll deletes the given URI and all its children.
//
// Since: 2.7
func (r *FileRepository) DeleteAll(u fyne.URI) error {
	return os.RemoveAll(repository.LocalPath(u))
}

// Parent returns the parent URI of the given URI.
//
// Since: 2.0
func (r *FileRepository) Parent(u fyne.URI) (fyne.URI, error) {
	if share, ok := networkPath(u); ok {
		// The share is the top of a network path: the server alone cannot
		// be listed.
		parts := strings.Split(strings.Trim(path.Clean(share), "/"), "/") // server, share, ...
		if len(parts) <= 2 {
			return nil, repository.ErrURIRoot
		}
		return storage.NewFileURI("//" + strings.Join(parts[:len(parts)-1], "/") + "/"), nil
	}

	child := path.Clean(u.Path())
	if child == "." || // Clean ending up empty returns ".".
		strings.HasSuffix(child, "/") || // Only root has trailing slash.
		runtime.GOOS == "windows" && len(child) == 2 && child[1] == ':' {
		return nil, repository.ErrURIRoot
	}

	parent := path.Dir(child)
	if parent == "/" {
		return storage.NewFileURI("/"), nil
	}

	return storage.NewFileURI(parent + "/"), nil
}

// Child creates a child URI from the given URI and component.
//
// Since: 2.0
func (r *FileRepository) Child(u fyne.URI, component string) (fyne.URI, error) {
	return storage.NewFileURI(joinPath(u, component)), nil
}

// List returns a list of all child URIs of the given URI.
//
// Since: 2.0
func (r *FileRepository) List(u fyne.URI) ([]fyne.URI, error) {
	files, err := os.ReadDir(repository.LocalPath(u))
	if err != nil {
		return nil, err
	}

	urilist := make([]fyne.URI, len(files))
	for i, f := range files {
		urilist[i] = storage.NewFileURI(joinPath(u, f.Name()))
	}

	return urilist, nil
}

// CreateListable creates a new directory at the given URI.
func (r *FileRepository) CreateListable(u fyne.URI) error {
	return os.Mkdir(repository.LocalPath(u), 0o755)
}

// CanList checks if the given URI can be listed.
//
// Since: 2.0
func (r *FileRepository) CanList(u fyne.URI) (bool, error) {
	p := repository.LocalPath(u)
	info, err := os.Stat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}

	if !info.IsDir() {
		return false, nil
	}

	if runtime.GOOS == "windows" && len(p) <= 3 {
		return true, nil // assume drives can be read, avoids hang if the drive is temporarily unresponsive
	}

	// We know it is a directory, but we don't know if we can read it, so
	// we'll just try to do so and see if we get a permission error.
	f, err := os.Open(p)
	if err == nil {
		_, err = f.Readdir(1)
		f.Close()
	}

	if err != nil && err != io.EOF {
		return false, err
	}

	if os.IsPermission(err) {
		return false, nil
	}

	// it is a directory, and checking the permissions did not error out
	return true, nil
}

// Copy copies the contents of the source URI to the destination URI.
//
// Since: 2.0
func (r *FileRepository) Copy(source, destination fyne.URI) error {
	err := fastCopy(repository.LocalPath(destination), repository.LocalPath(source))
	if err == nil {
		return nil
	}

	return repository.GenericCopy(source, destination)
}

// Move moves the contents of the source URI to the destination URI.
//
// Since: 2.0
func (r *FileRepository) Move(source, destination fyne.URI) error {
	err := os.Rename(repository.LocalPath(source), repository.LocalPath(destination))
	if err == nil {
		return nil
	}

	return repository.GenericMove(source, destination)
}

func copyFile(dst, src string) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	dstFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer dstFile.Close()

	_, err = io.Copy(dstFile, srcFile)
	return err
}

func fastCopy(dst, src string) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}

	if !srcInfo.IsDir() {
		return copyFile(dst, src)
	}

	err = os.MkdirAll(dst, srcInfo.Mode())
	if err != nil {
		return err
	}

	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}

		dstPath := filepath.Join(dst, rel)
		if d.IsDir() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			return os.MkdirAll(dstPath, info.Mode())
		}

		return copyFile(dstPath, path)
	})
}

// OpenSeekable opens the file at name for reading, if it is a file that
// supports seeking (see CheckSeekable). Named pipes, sockets and devices
// return repository.ErrOperationNotSupported without being opened, as opening
// a named pipe blocks until it has a writer.
func OpenSeekable(name string) (*os.File, error) {
	info, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if err = checkFileType(name, info); err != nil {
		return nil, err
	}

	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	if err = CheckSeekable(f); err != nil {
		_ = f.Close()
		return nil, err
	}

	return f, nil
}

// CheckSeekable checks that f is a file that can seek to its end and back to
// the start, as needed by APIs such as http.ServeContent, leaving it
// positioned at the start. It returns repository.ErrOperationNotSupported if
// f is a stream, such as a pipe or socket, or a device.
func CheckSeekable(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if err = checkFileType(f.Name(), info); err != nil {
		return err
	}

	if _, err = f.Seek(0, io.SeekEnd); err != nil {
		return seekError(err)
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return seekError(err)
	}

	return nil
}

// checkFileType rejects directories, and pipes, sockets and devices, which
// stream their data. Other files that are not regular are allowed, such as
// Windows cloud files (for example OneDrive files on demand), which Go reports
// as fs.ModeIrregular but which seek like any other file.
func checkFileType(name string, info fs.FileInfo) error {
	if info.IsDir() {
		return &fs.PathError{Op: "read", Path: name, Err: syscall.EISDIR}
	}
	if info.Mode()&(fs.ModeNamedPipe|fs.ModeSocket|fs.ModeDevice|fs.ModeCharDevice) != 0 {
		return repository.ErrOperationNotSupported
	}

	return nil
}

// seekError returns repository.ErrOperationNotSupported for errors that mean
// the file cannot seek, and any other error, such as a failed network
// filesystem access, unchanged.
func seekError(err error) error {
	if errors.Is(err, syscall.ESPIPE) || errors.Is(err, syscall.EINVAL) {
		return repository.ErrOperationNotSupported
	}

	return err
}

func openFile(uri fyne.URI, write bool, truncate bool) (*file, error) {
	path := repository.LocalPath(uri)
	var f *os.File
	var err error
	if write {
		if truncate {
			f, err = os.Create(path) // If it exists this will truncate which is what we wanted
		} else {
			f, err = os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
		}
	} else {
		f, err = os.Open(path)
	}
	return &file{File: f, uri: uri}, err
}

// networkPath returns a network location's path in slash form with its
// server, "//server/share/dir", and whether u is one. Windows network paths
// (\\server\share\dir) become file URIs with the server as the authority,
// or, for server names that are not host names, a path that starts "//".
func networkPath(u fyne.URI) (string, bool) {
	p := filepath.ToSlash(repository.LocalPath(u))
	return p, strings.HasPrefix(p, "//")
}

// joinPath is u's path joined with name, keeping a network server: path.Join
// would collapse the leading "//" of "//server/share".
func joinPath(u fyne.URI, name string) string {
	if share, ok := networkPath(u); ok {
		return "/" + path.Join(share, name)
	}
	return path.Join(u.Path(), name)
}
