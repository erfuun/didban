package api

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const (
	indexFile      = "index.html"
	assetsDir      = "assets/"
	cacheRevalid   = "no-cache"
	cacheImmutable = "public, max-age=31536000, immutable"
)

// newStatic serves the built UI from ui. Regular files are served as
// themselves; any other path gets index.html so client-side routes load,
// except under assets/, where a missing file is a 404 rather than HTML that
// a browser would cache for a year. Directories are never listed. Paths are
// checked with fs.ValidPath, so ".." cannot escape ui.
func newStatic(ui fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name != "" && servable(name) && serveFile(w, r, ui, name) {
			return
		}
		if strings.HasPrefix(name, assetsDir) {
			w.Header().Set("Cache-Control", cacheRevalid)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if !serveFile(w, r, ui, indexFile) {
			w.Header().Set("Cache-Control", cacheRevalid)
			http.Error(w, "UI not built", http.StatusServiceUnavailable)
		}
	})
}

// servable rejects invalid paths and any dot-segment such as .gitkeep.
func servable(name string) bool {
	if !fs.ValidPath(name) {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if strings.HasPrefix(seg, ".") {
			return false
		}
	}
	return true
}

// serveFile writes name if it is a regular file and reports whether it did.
func serveFile(w http.ResponseWriter, r *http.Request, ui fs.FS, name string) bool {
	f, err := ui.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	content, ok := f.(io.ReadSeeker)
	if !ok {
		b, err := io.ReadAll(f)
		if err != nil {
			return false
		}
		content = bytes.NewReader(b)
	}
	// The cache policy follows the file actually served, not the request path.
	cache := cacheRevalid
	if strings.HasPrefix(name, assetsDir) {
		cache = cacheImmutable
	}
	w.Header().Set("Cache-Control", cache)
	http.ServeContent(w, r, path.Base(name), info.ModTime(), content)
	return true
}
