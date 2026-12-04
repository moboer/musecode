// Package webui embeds the built Vue frontend (web/dist, copied into
// dist/ here) and serves it as an SPA: real files are served directly,
// unknown non-API paths fall back to index.html for history routing.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

var fileServer http.Handler

func init() {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err)
	}
	fileServer = http.FileServer(http.FS(sub))
}

// IndexHTML is the embedded SPA entry page.
var IndexHTML = func() []byte {
	b, err := fs.ReadFile(distFS, "dist/index.html")
	if err != nil {
		panic(err)
	}
	return b
}()

func Handler(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/health") {
		http.NotFound(w, r)
		return
	}
	// Serve the real file when it exists (e.g. /assets/index-*.js),
	// otherwise fall back to index.html for SPA history routes.
	if r.URL.Path != "/" {
		if f, err := distFS.Open("dist" + r.URL.Path); err == nil {
			_ = f.Close()
			fileServer.ServeHTTP(w, r)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(IndexHTML)
}
