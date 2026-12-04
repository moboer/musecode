package kernel

import (
	"net/http"
	"strings"
)

type pathKey struct{}

// PathValue returns a {name} segment captured by the router.
func PathValue(r *http.Request, name string) string {
	if m, ok := r.Context().Value(pathKey{}).(map[string]string); ok {
		return m[name]
	}
	return ""
}

type routeEntry struct {
	pluginID string
	route    Route
	segs     []string
}

func split(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

func match(pattern, path []string) (map[string]string, bool) {
	if len(pattern) != len(path) {
		return nil, false
	}
	// Pass 1: literal check only — a mismatch must not allocate the
	// vars map (the dispatch loop calls match for every candidate).
	for i, s := range pattern {
		if isParam(s) {
			continue
		}
		if s != path[i] {
			return nil, false
		}
	}
	// Pass 2: capture params.
	vars := map[string]string{}
	for i, s := range pattern {
		if isParam(s) {
			vars[s[1:len(s)-1]] = path[i]
		}
	}
	return vars, true
}

func isParam(s string) bool {
	return strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}")
}
