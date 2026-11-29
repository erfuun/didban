package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

var builtUI = fstest.MapFS{
	"index.html":            {Data: []byte("<!doctype html><title>didban</title>")},
	"favicon.svg":           {Data: []byte("<svg/>")},
	"assets/app-1a2b3c.js":  {Data: []byte("console.log(1)")},
	"assets/app-1a2b3c.css": {Data: []byte("body{}")},
	".gitkeep":              {Data: nil},
}

func serveStatic(t *testing.T, ui fstest.MapFS, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	newStatic(ui).ServeHTTP(w, httptest.NewRequest(method, target, nil))
	return w
}

func TestSPAFallbackServesIndex(t *testing.T) {
	e := newEnv(t)
	resp := e.do(http.MethodGet, "/logs?x=1", "")
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("status %d type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if !strings.Contains(string(body), "<title>didban</title>") {
		t.Errorf("body %q", body)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control %q", got)
	}
	if got := resp.Header.Get("Content-Security-Policy"); got == "" {
		t.Error("static responses must carry the security headers")
	}
}

func TestStaticServesFilesWithCacheHeaders(t *testing.T) {
	for _, c := range []struct {
		target, cache, typ, body string
	}{
		{"/", "no-cache", "text/html", "<title>didban</title>"},
		{"/index.html", "no-cache", "text/html", "<title>didban</title>"},
		{"/errors/12", "no-cache", "text/html", "<title>didban</title>"},
		// The JavaScript type comes from the OS table: text/ on Linux, application/ on Windows.
		{"/assets/app-1a2b3c.js", "public, max-age=31536000, immutable", "", "console.log(1)"},
		{"/assets/app-1a2b3c.css", "public, max-age=31536000, immutable", "text/css", "body{}"},
		{"/favicon.svg", "no-cache", "image/svg+xml", "<svg/>"},
		// A directory or a dotfile is never served as itself.
		{"/assets", "no-cache", "text/html", "<title>didban</title>"},
		{"/.gitkeep", "no-cache", "text/html", "<title>didban</title>"},
	} {
		w := serveStatic(t, builtUI, http.MethodGet, c.target)
		if w.Code != http.StatusOK {
			t.Errorf("%s: status %d", c.target, w.Code)
			continue
		}
		if got := w.Header().Get("Cache-Control"); got != c.cache {
			t.Errorf("%s: Cache-Control %q, want %q", c.target, got, c.cache)
		}
		if got := w.Header().Get("Content-Type"); got == "" || !strings.HasPrefix(got, c.typ) {
			t.Errorf("%s: Content-Type %q, want %s", c.target, got, c.typ)
		}
		if !strings.Contains(w.Body.String(), c.body) {
			t.Errorf("%s: body %q", c.target, w.Body)
		}
	}
}

func TestStaticMissingAssetIs404(t *testing.T) {
	for _, target := range []string{"/assets/gone-123.js", "/assets/", "/assets/../index.html"} {
		w := serveStatic(t, builtUI, http.MethodGet, target)
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "<title>") {
			t.Errorf("%s: status %d body %q, want 404 without the index", target, w.Code, w.Body)
		}
		if got := w.Header().Get("Cache-Control"); strings.Contains(got, "immutable") {
			t.Errorf("%s: a missing asset must not be cached as immutable: %q", target, got)
		}
	}
}

func TestStaticHeadHasNoBody(t *testing.T) {
	w := serveStatic(t, builtUI, http.MethodHead, "/logs")
	if w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Errorf("HEAD status %d body %d bytes", w.Code, w.Body.Len())
	}
}

func TestStaticWithoutIndexIs503(t *testing.T) {
	ui := fstest.MapFS{".gitkeep": {Data: nil}}
	for _, target := range []string{"/", "/logs", "/index.html"} {
		w := serveStatic(t, ui, http.MethodGet, target)
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "UI not built") {
			t.Errorf("%s: status %d body %q", target, w.Code, w.Body)
		}
		if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
			t.Errorf("%s: Content-Type %q", target, got)
		}
	}
}
