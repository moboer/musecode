// Package webui embeds the frontend placeholder. Replace dist/index.html
// with the real build output of web/ (npm run build, copy dist here or
// serve web/dist statically) — see README.
package webui

import (
	_ "embed"
	"net/http"
)

//go:embed dist/index.html
var IndexHTML []byte

func Handler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(IndexHTML)
}
