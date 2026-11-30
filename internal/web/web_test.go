package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestHandler(t *testing.T) {
	h := handler(fstest.MapFS{
		"index.html":          {Data: []byte(`<div id="root"></div>`)},
		"favicon.svg":         {Data: []byte(`<svg/>`)},
		"assets/index-abc.js": {Data: []byte(`console.log(1)`)},
	})

	for _, path := range []string{"/", "/weekend-hackers", "/weekend-hackers/recipe-app/42"} {
		rec := get(h, path)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `id="root"`) || rec.Header().Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s: %d %q %q", path, rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
		}
		if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src 'self'") {
			t.Fatalf("%s: CSP = %q", path, rec.Header().Get("Content-Security-Policy"))
		}
	}
	if rec := get(h, "/assets/index-abc.js"); rec.Code != 200 || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if rec := get(h, "/favicon.svg"); rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("favicon: %d", rec.Code)
	}
	if rec := get(h, "/assets/missing.js"); rec.Code != 404 {
		t.Fatalf("missing asset: %d", rec.Code)
	}
	if rec := get(h, "/assets/"); rec.Code != 404 {
		t.Fatalf("assets dir: %d", rec.Code)
	}
}

func TestNotBuilt(t *testing.T) {
	rec := get(handler(fstest.MapFS{}), "/anything")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "make web") {
		t.Fatalf("not built: %d %q", rec.Code, rec.Body.String())
	}
}
