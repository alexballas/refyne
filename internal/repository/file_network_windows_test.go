//go:build windows

package repository

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexballas/refyne/v2/storage"
)

// A folder reached over the network through this machine's administrative
// share (\\localhost\C$\...) lists, reads and walks up like a local one.
func TestFileRepositoryReadsANetworkShare(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	vol := filepath.VolumeName(dir)
	unc := `\\localhost\` + strings.TrimSuffix(vol, ":") + "$" + strings.TrimPrefix(dir, vol)
	if _, err := os.Stat(unc); err != nil {
		t.Skipf("no administrative share: %v", err)
	}

	r := NewFileRepository()
	u := storage.NewFileURI(unc)
	if ok, err := r.CanList(u); !ok || err != nil {
		t.Fatalf("CanList(%s) = %v, %v", u, ok, err)
	}
	kids, err := r.List(u)
	if err != nil || len(kids) != 1 || kids[0].Authority() != "localhost" {
		t.Fatalf("List(%s) = %v, %v", u, kids, err)
	}
	f, err := r.Reader(kids[0])
	if err != nil {
		t.Fatalf("Reader: %v", err)
	}
	b, _ := io.ReadAll(f)
	_ = f.Close()
	if string(b) != "hello" {
		t.Fatalf("read %q", b)
	}
	if storage.LocalPath(kids[0]) != filepath.Join(unc, "a.txt") {
		t.Fatalf("LocalPath = %q", storage.LocalPath(kids[0]))
	}
}
