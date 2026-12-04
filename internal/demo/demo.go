// Package demo provides two demo plugins used to exercise M01 live:
// demo-echo (no dependencies) and demo-b (depends on demo-echo).
// DemoB keeps an in-memory "table" + write counter so AC-2 can prove that
// requests to a disabled plugin cause zero writes and preserve data.
package demo

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"

	"system-base/internal/kernel"
)

type Echo struct{ cfg map[string]any }

func (e *Echo) Manifest() kernel.Manifest {
	return kernel.Manifest{ID: "demo-echo", Version: "1.0.0", KernelRange: ">=1.0.0",
		Menus: []kernel.MenuItem{
			{Path: "/demo/echo", Title: "演示回显", Icon: "echo", Order: 10,
				Permission: "demo.echo.read", Component: "DemoEcho"},
		}}
}
func (e *Echo) Init(context.Context) error      { return nil }
func (e *Echo) Start(context.Context) error     { return nil }
func (e *Echo) Stop(context.Context) error      { return nil }
func (e *Echo) Uninstall(context.Context) error { return nil }
func (e *Echo) OnConfigChange(cfg map[string]any) error {
	e.cfg = cfg
	return nil
}
func (e *Echo) Routes() []kernel.Route {
	return []kernel.Route{{Method: "GET", Pattern: "/api/demo/echo", Handler: func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"echo": r.URL.Query().Get("q"), "plugin": "demo-echo"}})
	}}}
}

type B struct {
	mu     sync.Mutex
	Table  map[string]string
	Writes int
}

func NewB() *B { return &B{Table: map[string]string{"seed": "original"}} }

func (b *B) Manifest() kernel.Manifest {
	return kernel.Manifest{ID: "demo-b", Version: "1.0.0", KernelRange: ">=1.0.0", Dependencies: []string{"demo-echo"}}
}
func (b *B) Init(context.Context) error      { return nil }
func (b *B) Start(context.Context) error     { return nil }
func (b *B) Stop(context.Context) error      { return nil }
func (b *B) Uninstall(context.Context) error { return nil }
func (b *B) Routes() []kernel.Route {
	return []kernel.Route{{Method: "POST", Pattern: "/api/demo/b/write", Handler: func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.Writes++
		b.Table["last"] = "written"
		n := b.Writes
		b.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"writes": n}})
	}}}
}

func (b *B) Snapshot() (map[string]string, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cp := make(map[string]string, len(b.Table))
	for k, v := range b.Table {
		cp[k] = v
	}
	return cp, b.Writes
}

// Panic is a plugin whose handler always panics, for circuit-breaker tests.
type Panic struct{}

func (Panic) Manifest() kernel.Manifest {
	return kernel.Manifest{ID: "demo-panic", Version: "1.0.0", KernelRange: ">=1.0.0"}
}
func (Panic) Init(context.Context) error      { return nil }
func (Panic) Start(context.Context) error     { return nil }
func (Panic) Stop(context.Context) error      { return nil }
func (Panic) Uninstall(context.Context) error { return nil }
func (Panic) Routes() []kernel.Route {
	return []kernel.Route{{Method: "GET", Pattern: "/api/demo/panic", Handler: func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}}}
}
