package mobile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexballas/refyne/v2/storage"
)

func TestMobileFilter(t *testing.T) {
	f := mobileFilter(nil)
	assert.Equal(t, 0, len(f.Extensions))
	assert.Equal(t, 0, len(f.MimeTypes))

	f = mobileFilter(storage.NewExtensionFileFilter([]string{".png"}))
	assert.Equal(t, 1, len(f.Extensions))
	assert.Equal(t, 0, len(f.MimeTypes))

	f = mobileFilter(storage.NewMimeTypeFileFilter([]string{"text/plain"}))
	assert.Equal(t, 0, len(f.Extensions))
	assert.Equal(t, 1, len(f.MimeTypes))
}

func TestFileOpenSeeker_Close(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.txt")
	require.NoError(t, os.WriteFile(path, []byte("content"), 0o644))
	f, err := os.Open(path)
	require.NoError(t, err)

	calls := 0
	doneErr := errors.New("release failed")
	r := &fileOpenSeeker{File: f, uri: storage.NewFileURI(path), done: func() error {
		calls++
		// Read reports os.ErrClosed on every Go version; Stat does only since
		// Go 1.21, so the 1.19 and 1.20 CI jobs failed with it.
		_, err := f.Read(make([]byte, 1))
		assert.ErrorIs(t, err, os.ErrClosed, "file should be closed before done runs")
		return doneErr
	}}

	unwrapped := r.Unwrap()
	assert.Same(t, f, unwrapped.(*os.File))

	assert.ErrorIs(t, r.Close(), doneErr)
	assert.ErrorIs(t, r.Close(), doneErr)
	assert.Equal(t, 1, calls)
}

func TestFileOpenSeeker_CloseKeepsFirstError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.txt")
	require.NoError(t, os.WriteFile(path, []byte("content"), 0o644))
	f, err := os.Open(path)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	calls := 0
	r := &fileOpenSeeker{File: f, done: func() error {
		calls++
		return io.ErrUnexpectedEOF
	}}

	err = r.Close()
	assert.ErrorIs(t, err, os.ErrClosed)
	assert.NotErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, 1, calls, "done must run even if the file was already closed")
}
