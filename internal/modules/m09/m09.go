// Package m09 is M09: menu aggregation. GET /api/menus returns the menu
// entries of all ENABLED plugins, filtered by the caller's M02 permissions.
// A disabled plugin's menus disappear here automatically, so the frontend
// never has to judge plugin state itself. Permission filtering reuses
// M02 Authorize: an unregistered action is denied by default and the
// denial writes exactly 1 audit record.
package m09

import (
	"context"
	"net"
	"net/http"
	"sort"
	"strings"

	"system-base/internal/authctx"
	"system-base/internal/contract"
	"system-base/internal/kernel"
)

type Authorizer interface {
	Authenticate(token string) (authctx.Context, bool)
	Authorize(ac authctx.Context, action, ip string) bool
}

type Plugin struct {
	K    *kernel.Kernel
	Auth Authorizer
}

func (p *Plugin) Manifest() kernel.Manifest {
	return kernel.Manifest{ID: "m09-menus", Version: "1.0.0", KernelRange: ">=1.0.0"}
}

func (p *Plugin) Init(ctx context.Context) error      { return nil }
func (p *Plugin) Start(ctx context.Context) error     { return nil }
func (p *Plugin) Stop(ctx context.Context) error      { return nil }
func (p *Plugin) Uninstall(ctx context.Context) error { return nil }

func (p *Plugin) Routes() []kernel.Route {
	return []kernel.Route{
		{Method: "GET", Pattern: "/api/menus", Handler: p.menus},
	}
}

type menuOut struct {
	kernel.MenuItem
	PluginID string `json:"plugin_id"`
}

func (p *Plugin) menus(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	ac, ok := p.Auth.Authenticate(tok)
	if !ok {
		contract.WriteError(w, r, http.StatusUnauthorized, &contract.AppError{Code: 1001})
		return
	}
	out := []menuOut{}
	for _, it := range p.K.List() {
		if it.State != kernel.StateEnabled {
			continue
		}
		for _, m := range it.Manifest.Menus {
			if m.Permission != "" && !p.Auth.Authorize(ac, m.Permission, clientIP(r)) {
				continue
			}
			out = append(out, menuOut{MenuItem: m, PluginID: it.Manifest.ID})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].Title < out[j].Title
	})
	contract.WriteOK(w, out)
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}
