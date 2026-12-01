package repository

import (
	"path/filepath"
	"runtime"
	"strings"

	fyne "github.com/alexballas/refyne/v2"
)

// LocalPath implements the back-end logic to storage.LocalPath, which you
// should use instead. It is here so the file repository can share it without
// a circular import.
//
// Since: 2.8
func LocalPath(u fyne.URI) string {
	if u == nil || u.Scheme() != "file" {
		return ""
	}
	p := u.Path()
	host := u.Authority()
	if host == "" {
		return p
	}
	local := strings.EqualFold(host, "localhost")
	if runtime.GOOS != "windows" {
		if local {
			return p // file://localhost/home/me is /home/me
		}
		return "//" + host + p
	}
	if local && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		return p[1:] // file://localhost/C:/Users is C:/Users
	}
	// \\server\share\dir; \\localhost\C$\dir is a share on this machine.
	return `\\` + host + filepath.FromSlash(p)
}
