// Package web serves jove's browser UI. The React app in /web builds into
// dist/app, which is embedded in the binary.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var dist embed.FS

// Handler serves the embedded UI.
func Handler() http.Handler {
	app, err := fs.Sub(dist, "dist/app")
	if err != nil {
		panic(err)
	}
	return handler(app)
}

const notBuilt = `<!doctype html><meta charset="utf-8"><title>jove</title>
<body style="font:15px system-ui;max-width:36rem;margin:4rem auto;padding:0 1rem">
<h1>The web UI isn't built</h1>
<p>This jove binary was compiled without its web UI. Run <code>make web</code>
(or <code>make build</code>) and rebuild. The API works regardless.</p>`

// handler serves files that exist in app, and the app's index.html for every
// other path, so deep links like /weekend-hackers/recipe-app/42 load.
func handler(app fs.FS) http.Handler {
	index, indexErr := fs.ReadFile(app, "index.html")
	files := http.FileServer(http.FS(app))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		// Scripts only from jove itself. Inline styles are allowed because the
		// UI's component library positions popovers with them. Forms may post
		// to GitHub: setup creates the GitHub App that way.
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
			"img-src 'self' data: https://avatars.githubusercontent.com; frame-ancestors 'none'; base-uri 'none'; form-action 'self' https://github.com")

		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name != "" && name != "index.html" {
			if info, err := fs.Stat(app, name); err == nil && !info.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					h.Set("Cache-Control", "public, max-age=31536000, immutable") // names carry a content hash
				} else {
					h.Set("Cache-Control", "no-cache")
				}
				files.ServeHTTP(w, r)
				return
			}
			if name == "assets" || strings.HasPrefix(name, "assets/") {
				http.NotFound(w, r) // a missing asset is a 404, not the app
				return
			}
		}
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Type", "text/html; charset=utf-8")
		if indexErr != nil {
			w.Write([]byte(notBuilt))
			return
		}
		w.Write(index)
	})
}
