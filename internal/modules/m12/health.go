// Package m12 is M12: three-level probes.
// live: process only, anonymous. ready: dependency checkers, short timeout
// + brief cache. diag: authenticated, per-plugin + dependency status.
package m12

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"system-base/internal/authctx"
	"system-base/internal/kernel"
)

type Authenticator interface {
	Authenticate(token string) (authctx.Context, bool)
}

type Health struct {
	K       *kernel.Kernel
	Auth    Authenticator
	mu      sync.Mutex
	cached  map[string]any
	cacheAt time.Time
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Health) Live(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "UP"})
}

func (h *Health) runChecks() map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cached != nil && time.Since(h.cacheAt) < 2*time.Second {
		return h.cached
	}
	deps := map[string]string{}
	overall := "UP"
	for _, c := range h.K.Checkers() {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		err := c.Check(ctx)
		cancel()
		if err != nil {
			deps[c.Name()] = "DOWN: " + err.Error()
			overall = "DOWN"
		} else {
			deps[c.Name()] = "UP"
		}
	}
	if err := h.K.Pool.Ping(context.Background()); err != nil {
		deps["db"] = "DOWN"
		overall = "DOWN"
	} else {
		deps["db"] = "UP"
	}
	out := map[string]any{"status": overall, "dependencies": deps}
	h.cached, h.cacheAt = out, time.Now()
	return out
}

func (h *Health) Ready(w http.ResponseWriter, r *http.Request) {
	res := h.runChecks()
	status := http.StatusOK
	if res["status"] == "DOWN" {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, res)
}

func (h *Health) Diag(w http.ResponseWriter, r *http.Request) {
	tok := r.Header.Get("Authorization")
	if len(tok) > 7 && tok[:7] == "Bearer " {
		tok = tok[7:]
	}
	if h.Auth != nil {
		if _, ok := h.Auth.Authenticate(tok); !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"code": 1001, "data": nil, "reason": "unauthorized"})
			return
		}
	}
	plugins := map[string]string{}
	for _, it := range h.K.List() {
		st := "UP"
		if it.State != kernel.StateEnabled {
			st = "DEGRADED"
		}
		plugins[it.Manifest.ID] = st
	}
	res := h.runChecks()
	writeJSON(w, http.StatusOK, map[string]any{
		"status": res["status"], "dependencies": res["dependencies"], "plugins": plugins,
	})
}

func (h *Health) Routes() []kernel.Route { return nil }
