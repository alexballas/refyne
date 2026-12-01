package repository

import (
	"runtime"
	"testing"

	"github.com/alexballas/refyne/v2/storage"
	"github.com/alexballas/refyne/v2/storage/repository"
)

func TestFileRepositoryNetworkPathKeepsTheServer(t *testing.T) {
	r := NewFileRepository()
	share := storage.NewFileURI("//server/media/films")
	if share.Authority() != "server" {
		t.Fatalf("expected the server as the authority, got %q", share.Authority())
	}

	child, err := r.Child(share, "a.mkv")
	if err != nil || child.Authority() != "server" || child.Path() != "/media/films/a.mkv" {
		t.Fatalf("Child must keep the server, got %v %v", child, err)
	}

	parent, err := r.Parent(share)
	if err != nil || parent.Authority() != "server" || parent.Path() != "/media/" {
		t.Fatalf("Parent must keep the server, got %v %v", parent, err)
	}
	if _, err := r.Parent(storage.NewFileURI("//server/media")); err != repository.ErrURIRoot {
		t.Fatalf("a share is the top of a network path, got %v", err)
	}

	want := "//server/media/films"
	if runtime.GOOS == "windows" {
		want = `\\server\media\films`
	}
	if got := storage.LocalPath(share); got != want {
		t.Fatalf("LocalPath(%s) = %q, want %q", share, got, want)
	}
}

func TestLocalPath(t *testing.T) {
	local := storage.NewFileURI("/tmp/a.txt")
	if runtime.GOOS == "windows" {
		local = storage.NewFileURI(`C:\Users\me\a.txt`)
	}
	if got := storage.LocalPath(local); got != local.Path() {
		t.Fatalf("a local file's path is unchanged, got %q want %q", got, local.Path())
	}
	if u, _ := storage.ParseURI("file://localhost/srv/a"); runtime.GOOS != "windows" && storage.LocalPath(u) != "/srv/a" {
		t.Fatalf("file://localhost is this machine, got %q", storage.LocalPath(u))
	}
	if u, _ := storage.ParseURI("https://example.com/a"); storage.LocalPath(u) != "" {
		t.Fatal("other schemes have no local path")
	}
}
