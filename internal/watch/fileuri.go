package watch

import (
	"net/url"
	"path/filepath"
)

// FileURIPath converts a file:// URI to a local path ("" for other schemes).
func FileURIPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	p := u.Path
	// file:///c:/Users/x -> c:/Users/x on Windows.
	if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}
