// Package kernel is the minimal, non-unloadable microkernel: lifecycle,
// plugin registry, DI, routing, event bus and failure protection.
// AD-01(a): plugins are in-process Go modules, never Go .so plugins.
package kernel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"
)

const KernelVersion = "1.0.0"

// CircuitBreakerThreshold is frozen: 5 consecutive panics -> auto Disable.
const CircuitBreakerThreshold = 5

// ShutdownGrace is frozen: 30s drain window.
const ShutdownGrace = 30 * time.Second

type entry struct {
	plugin  Plugin
	state   State
	cfg     map[string]any
	panics  int // consecutive panic count (circuit breaker)
	started bool
}

type Kernel struct {
	mu       sync.Mutex
	plugins  map[string]*entry
	order    []string // registration order
	routes   []routeEntry
	Bus      *EventBus
	DI       *Container
	Log      *Logger
	Pool     Pool
	checkers []Checker
	server   *http.Server
}

func New(pool Pool, log *Logger) *Kernel {
	if pool == nil {
		pool = MemoryPool{}
	}
	if log == nil {
		log = NewLogger(nil)
	}
	return &Kernel{
		plugins: map[string]*entry{},
		Bus:     NewEventBus(),
		DI:      NewContainer(),
		Log:     log,
		Pool:    pool,
	}
}

func (k *Kernel) AddChecker(c Checker) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.checkers = append(k.checkers, c)
}

func (k *Kernel) Checkers() []Checker {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]Checker(nil), k.checkers...)
}

// Register installs a plugin: Init is called, state becomes Installed.
func (k *Kernel) Register(ctx context.Context, p Plugin) error {
	m := p.Manifest()
	if m.ID == "" {
		return errors.New("plugin manifest: empty ID")
	}
	k.mu.Lock()
	if _, dup := k.plugins[m.ID]; dup {
		k.mu.Unlock()
		return fmt.Errorf("plugin %s already registered", m.ID)
	}
	k.plugins[m.ID] = &entry{plugin: p, state: StateInstalled, cfg: map[string]any{}}
	k.order = append(k.order, m.ID)
	for _, r := range p.Routes() {
		k.routes = append(k.routes, routeEntry{pluginID: m.ID, route: r, segs: split(r.Pattern)})
	}
	k.mu.Unlock()
	if err := SafeCall(ctx, func(ctx context.Context) error { return p.Init(ctx) }); err != nil {
		return fmt.Errorf("plugin %s init: %w", m.ID, err)
	}
	return nil
}

func (k *Kernel) State(id string) (State, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	e, ok := k.plugins[id]
	if !ok {
		return "", false
	}
	return e.state, true
}

func (k *Kernel) Manifests() []Manifest {
	k.mu.Lock()
	defer k.mu.Unlock()
	var out []Manifest
	for _, id := range k.order {
		if e, ok := k.plugins[id]; ok {
			out = append(out, e.plugin.Manifest())
		}
	}
	return out
}

func (k *Kernel) List() []struct {
	Manifest Manifest
	State    State
	Panics   int
} {
	k.mu.Lock()
	defer k.mu.Unlock()
	var out []struct {
		Manifest Manifest
		State    State
		Panics   int
	}
	for _, id := range k.order {
		if e, ok := k.plugins[id]; ok {
			out = append(out, struct {
				Manifest Manifest
				State    State
				Panics   int
			}{e.plugin.Manifest(), e.state, e.panics})
		}
	}
	return out
}

// EnabledDependents returns enabled plugins that (transitively) depend on id.
func (k *Kernel) EnabledDependents(id string) []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	var out []string
	for pid, e := range k.plugins {
		if pid == id || e.state != StateEnabled {
			continue
		}
		if k.dependsOnLocked(pid, id, map[string]bool{}) {
			out = append(out, pid)
		}
	}
	sort.Strings(out)
	return out
}

func (k *Kernel) dependsOnLocked(pid, target string, seen map[string]bool) bool {
	if seen[pid] {
		return false
	}
	seen[pid] = true
	e, ok := k.plugins[pid]
	if !ok {
		return false
	}
	for _, d := range e.plugin.Manifest().Dependencies {
		if d == target || k.dependsOnLocked(d, target, seen) {
			return true
		}
	}
	return false
}

var ErrHasDependents = errors.New("plugin has enabled dependents")

type DependentsError struct{ Affected []string }

func (e *DependentsError) Error() string {
	return fmt.Sprintf("%v: %v", ErrHasDependents, e.Affected)
}
func (e *DependentsError) Unwrap() error { return ErrHasDependents }

// Enable starts a plugin (dependencies must be enabled first).
func (k *Kernel) Enable(ctx context.Context, id string) error {
	k.mu.Lock()
	e, ok := k.plugins[id]
	if !ok {
		k.mu.Unlock()
		return fmt.Errorf("plugin %s not found", id)
	}
	if e.state == StateEnabled {
		k.mu.Unlock()
		return nil
	}
	for _, d := range e.plugin.Manifest().Dependencies {
		de, dok := k.plugins[d]
		if !dok || de.state != StateEnabled {
			k.mu.Unlock()
			return fmt.Errorf("plugin %s: dependency %s not enabled", id, d)
		}
	}
	k.mu.Unlock()
	if err := SafeCall(ctx, func(ctx context.Context) error { return e.plugin.Start(ctx) }); err != nil {
		k.recordPanic(id)
		return err
	}
	k.mu.Lock()
	e.state = StateEnabled
	e.started = true
	k.mu.Unlock()
	return nil
}

// Disable: hot-removes routes (they answer 503), stops background work and
// event subscriptions, PRESERVES all plugin data. Rejected when enabled
// downstream dependents exist; states then remain unchanged.
func (k *Kernel) Disable(ctx context.Context, id string) error {
	if affected := k.EnabledDependents(id); len(affected) > 0 {
		return &DependentsError{Affected: affected}
	}
	return k.disableLocked(ctx, id)
}

func (k *Kernel) disableLocked(ctx context.Context, id string) error {
	k.mu.Lock()
	e, ok := k.plugins[id]
	if !ok {
		k.mu.Unlock()
		return fmt.Errorf("plugin %s not found", id)
	}
	if e.state == StateDisabled || e.state == StateInstalled {
		e.state = StateDisabled
		k.mu.Unlock()
		k.Bus.UnsubscribeAll(id)
		return nil
	}
	k.mu.Unlock()
	_ = SafeCall(ctx, func(ctx context.Context) error { return e.plugin.Stop(ctx) })
	k.Bus.UnsubscribeAll(id)
	k.mu.Lock()
	e.state = StateDisabled
	e.started = false
	k.mu.Unlock()
	return nil
}

// ForceDisable is used by the circuit breaker (protection, not admin action).
func (k *Kernel) forceDisable(id string) {
	_ = k.disableLocked(context.Background(), id)
}

// Uninstall: disable first, then remove registry metadata. Data is only
// purged when purge=true is passed to the plugin's Uninstall.
func (k *Kernel) Uninstall(ctx context.Context, id string, purge bool) error {
	if affected := k.EnabledDependents(id); len(affected) > 0 {
		return &DependentsError{Affected: affected}
	}
	k.mu.Lock()
	e, ok := k.plugins[id]
	k.mu.Unlock()
	if !ok {
		return fmt.Errorf("plugin %s not found", id)
	}
	if err := k.disableLocked(ctx, id); err != nil {
		return err
	}
	if purge {
		_ = SafeCall(ctx, func(ctx context.Context) error { return e.plugin.Uninstall(ctx) })
	}
	k.mu.Lock()
	delete(k.plugins, id)
	var routes []routeEntry
	for _, r := range k.routes {
		if r.pluginID != id {
			routes = append(routes, r)
		}
	}
	k.routes = routes
	for i, oid := range k.order {
		if oid == id {
			k.order = append(k.order[:i], k.order[i+1:]...)
			break
		}
	}
	k.mu.Unlock()
	return nil
}

// Config storage (per-plugin) + OnConfigChange callback (M01).
func (k *Kernel) SetConfig(id string, cfg map[string]any) error {
	k.mu.Lock()
	e, ok := k.plugins[id]
	if !ok {
		k.mu.Unlock()
		return fmt.Errorf("plugin %s not found", id)
	}
	e.cfg = cfg
	p := e.plugin
	k.mu.Unlock()
	if cc, ok := p.(ConfigChanger); ok {
		return cc.OnConfigChange(cfg)
	}
	return nil
}

func (k *Kernel) GetConfig(id string) (map[string]any, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	e, ok := k.plugins[id]
	if !ok {
		return nil, false
	}
	return e.cfg, true
}

func (k *Kernel) CircuitStatus(id string) (panics int, disabled bool, ok bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	e, exists := k.plugins[id]
	if !exists {
		return 0, false, false
	}
	return e.panics, e.state == StateDisabled, true
}

func (k *Kernel) recordPanic(id string) {
	k.mu.Lock()
	e, ok := k.plugins[id]
	if !ok {
		k.mu.Unlock()
		return
	}
	e.panics++
	n := e.panics
	k.mu.Unlock()
	if n >= CircuitBreakerThreshold {
		k.Log.Error("circuit breaker tripped", map[string]any{"plugin": id, "panics": n})
		k.forceDisable(id)
		k.Bus.Publish("plugin.alarm", map[string]any{"plugin": id, "reason": "circuit_breaker", "panics": n})
	}
}

func (k *Kernel) resetPanics(id string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if e, ok := k.plugins[id]; ok {
		e.panics = 0
	}
}

// topoOrder returns plugin IDs with dependencies first.
func (k *Kernel) topoOrder() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	var out []string
	seen := map[string]bool{}
	var visit func(id string)
	visit = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		if e, ok := k.plugins[id]; ok {
			for _, d := range e.plugin.Manifest().Dependencies {
				visit(d)
			}
		}
		out = append(out, id)
	}
	for _, id := range k.order {
		visit(id)
	}
	return out
}

// StartAll enables plugins in dependency order.
func (k *Kernel) StartAll(ctx context.Context) error {
	for _, id := range k.topoOrder() {
		if err := k.Enable(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// Validate runs fail-fast checks. On failure the caller must NOT listen.
func (k *Kernel) Validate(ctx context.Context) error {
	for _, c := range k.Checkers() {
		if err := c.Check(ctx); err != nil {
			return fmt.Errorf("fail-fast check %s: %w", c.Name(), err)
		}
	}
	if err := k.Pool.Ping(ctx); err != nil {
		return fmt.Errorf("fail-fast check db: %w", err)
	}
	return nil
}

// ServeHTTP routes to plugin handlers with state gating + panic recovery.
// Disabled plugin -> 503 (data preserved, zero handler execution).
// Uninstalled / unknown -> 404.
func (k *Kernel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	segs := split(r.URL.Path)
	k.mu.Lock()
	entries := append([]routeEntry(nil), k.routes...)
	k.mu.Unlock()
	for _, re := range entries {
		if re.route.Method != r.Method {
			continue
		}
		vars, ok := match(re.segs, segs)
		if !ok {
			continue
		}
		state, exists := k.State(re.pluginID)
		if !exists {
			http.NotFound(w, r)
			return
		}
		if state != StateEnabled {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":503,"data":null,"reason":"plugin disabled"}`))
			return
		}
		rr := r.WithContext(context.WithValue(r.Context(), pathKey{}, vars))
		k.invoke(re.pluginID, re.route.Handler, w, rr)
		return
	}
	http.NotFound(w, r)
}

func (k *Kernel) invoke(pluginID string, h http.HandlerFunc, w http.ResponseWriter, r *http.Request) {
	defer func() {
		if rec := recover(); rec != nil {
			k.Log.Error("handler panic recovered", map[string]any{"plugin": pluginID, "panic": fmt.Sprint(rec)})
			k.recordPanic(pluginID)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"code":500,"data":null,"reason":"internal error"}`))
		}
	}()
	h(w, r)
	k.resetPanics(pluginID)
}

// Listen validates (fail-fast) and only then starts listening.
func (k *Kernel) Listen(ctx context.Context, addr string) error {
	if err := k.Validate(ctx); err != nil {
		return err // do NOT listen
	}
	k.server = &http.Server{Addr: addr, Handler: k}
	errCh := make(chan error, 1)
	go func() { errCh <- k.server.ListenAndServe() }()
	k.Log.Info("listening", map[string]any{"addr": addr})
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		return k.Shutdown()
	}
}

// Shutdown drains within the frozen 30s grace and stops plugins in REVERSE
// dependency order.
func (k *Kernel) Shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), ShutdownGrace)
	defer cancel()
	if k.server != nil {
		_ = k.server.Shutdown(ctx)
	}
	order := k.topoOrder()
	for i := len(order) - 1; i >= 0; i-- {
		_ = k.disableLocked(ctx, order[i])
	}
	return k.Pool.Close()
}

// SafeCall runs a plugin call with panic recovery.
func SafeCall(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("panic recovered: %v", rec)
		}
	}()
	return fn(ctx)
}

// SafeGo runs a background worker with panic recovery (never crashes process).
func SafeGo(log *Logger, name string, fn func()) {
	go func() {
		defer func() {
			if rec := recover(); rec != nil && log != nil {
				log.Error("worker panic recovered", map[string]any{"worker": name, "panic": fmt.Sprint(rec)})
			}
		}()
		fn()
	}()
}
