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
	"strings"
	"sync"
	"time"
)

const KernelVersion = "1.0.0"

// CircuitBreakerThreshold is frozen: 5 consecutive panics -> auto Disable.
const CircuitBreakerThreshold = 5

// ShutdownGrace is frozen: 30s drain window.
const ShutdownGrace = 30 * time.Second

type entry struct {
	plugin   Plugin
	state    State
	cfg      map[string]any
	panics   int // consecutive panic count (circuit breaker)
	started  bool
	starting bool // Start() in flight (Enable re-entry guard)
	removing bool // Uninstall in flight (Enable rejected)
}

// PluginInfo is the read model for one registered plugin (List, M01, M09, M12).
type PluginInfo struct {
	Manifest Manifest
	State    State
	Panics   int
}

// ConfigStore is the durable home for per-plugin config (M01). It is
// optional: without one, config lives in memory only (phase-1 default).
type ConfigStore interface {
	LoadConfigs() (map[string]map[string]any, error)
	SaveConfig(id string, cfg map[string]any) error
}

type Kernel struct {
	mu        sync.RWMutex
	plugins   map[string]*entry
	order     []string // registration order
	routes    []routeEntry
	routeIdx  map[string][]routeEntry // "METHOD firstseg" -> candidates (hot path)
	routeFall []routeEntry            // patterns whose first segment is a {param}
	Bus       *EventBus
	DI        *Container
	Log       *Logger
	Pool      Pool
	checkers  []Checker
	server    *http.Server
	cfgStore  ConfigStore
	savedCfgs map[string]map[string]any // persisted configs, applied at Register
}

// indexRouteLocked files one route into the dispatch index. Caller holds mu.
func (k *Kernel) indexRouteLocked(re routeEntry) {
	if len(re.segs) > 0 && !strings.HasPrefix(re.segs[0], "{") {
		key := re.route.Method + " " + re.segs[0]
		k.routeIdx[key] = append(k.routeIdx[key], re)
		return
	}
	k.routeFall = append(k.routeFall, re)
}

func (k *Kernel) rebuildIndexLocked() {
	k.routeIdx = map[string][]routeEntry{}
	k.routeFall = nil
	for _, re := range k.routes {
		k.indexRouteLocked(re)
	}
}

func New(pool Pool, log *Logger) *Kernel {
	if pool == nil {
		pool = MemoryPool{}
	}
	if log == nil {
		log = NewLogger(nil)
	}
	return &Kernel{
		plugins:  map[string]*entry{},
		routeIdx: map[string][]routeEntry{},
		Bus:      NewEventBus(),
		DI:       NewContainer(),
		Log:      log,
		Pool:     pool,
	}
}

func (k *Kernel) AddChecker(c Checker) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.checkers = append(k.checkers, c)
}

func (k *Kernel) Checkers() []Checker {
	k.mu.RLock()
	defer k.mu.RUnlock()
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
	initialCfg := map[string]any{}
	if saved, ok := k.savedCfgs[m.ID]; ok {
		initialCfg = saved
	}
	k.plugins[m.ID] = &entry{plugin: p, state: StateInstalled, cfg: initialCfg}
	k.order = append(k.order, m.ID)
	for _, r := range p.Routes() {
		re := routeEntry{pluginID: m.ID, route: r, segs: split(r.Pattern)}
		k.routes = append(k.routes, re)
		k.indexRouteLocked(re)
	}
	k.mu.Unlock()
	if err := SafeCall(ctx, func(ctx context.Context) error { return p.Init(ctx) }); err != nil {
		return fmt.Errorf("plugin %s init: %w", m.ID, err)
	}
	return nil
}

func (k *Kernel) State(id string) (State, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	e, ok := k.plugins[id]
	if !ok {
		return "", false
	}
	return e.state, true
}

func (k *Kernel) Manifests() []Manifest {
	k.mu.RLock()
	defer k.mu.RUnlock()
	var out []Manifest
	for _, id := range k.order {
		if e, ok := k.plugins[id]; ok {
			out = append(out, e.plugin.Manifest())
		}
	}
	return out
}

func (k *Kernel) List() []PluginInfo {
	k.mu.RLock()
	defer k.mu.RUnlock()
	var out []PluginInfo
	for _, id := range k.order {
		if e, ok := k.plugins[id]; ok {
			out = append(out, PluginInfo{e.plugin.Manifest(), e.state, e.panics})
		}
	}
	return out
}

// EnabledDependents returns enabled plugins that (transitively) depend on id.
func (k *Kernel) EnabledDependents(id string) []string {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.enabledDependentsLocked(id)
}

// enabledDependentsLocked is EnabledDependents for callers holding mu
// (read or write), so a dependents check and the state transition it
// guards can happen atomically (see disable).
func (k *Kernel) enabledDependentsLocked(id string) []string {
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
	if e.removing {
		k.mu.Unlock()
		return fmt.Errorf("plugin %s is being uninstalled", id)
	}
	if e.starting {
		k.mu.Unlock()
		return fmt.Errorf("plugin %s start already in progress", id)
	}
	for _, d := range e.plugin.Manifest().Dependencies {
		de, dok := k.plugins[d]
		if !dok || de.state != StateEnabled {
			k.mu.Unlock()
			return fmt.Errorf("plugin %s: dependency %s not enabled", id, d)
		}
	}
	// Mark in-flight under the lock: a concurrent Enable can no longer
	// pass the checks and double-Start the plugin (previously possible).
	e.starting = true
	k.mu.Unlock()
	err := SafeCall(ctx, func(ctx context.Context) error { return e.plugin.Start(ctx) })
	k.mu.Lock()
	e.starting = false
	if err == nil && !e.removing {
		e.state = StateEnabled
		e.started = true
		// A manual (re-)enable is a fresh start for the circuit
		// breaker: without this, a plugin re-enabled after a trip
		// kept its old panic count and re-tripped on the first
		// new panic instead of after 5 consecutive ones.
		e.panics = 0
	}
	k.mu.Unlock()
	if err != nil {
		k.recordPanic(id)
		return err
	}
	return nil
}

// Disable: hot-removes routes (they answer 503), stops background work and
// event subscriptions, PRESERVES all plugin data. Rejected when enabled
// downstream dependents exist; states then remain unchanged.
func (k *Kernel) Disable(ctx context.Context, id string) error {
	return k.disable(ctx, id, false)
}

// disable performs the dependents check (unless forced) and the state
// transition in ONE lock hold. Previously the check and the transition
// ran under separate lock acquisitions: a dependent could be Enabled in
// between, leaving an enabled plugin on top of a disabled dependency
// (DAG TOCTOU). The state flips BEFORE Stop runs, so new requests get
// 503 immediately instead of being served by a plugin that is stopping.
func (k *Kernel) disable(ctx context.Context, id string, force bool) error {
	k.mu.Lock()
	e, ok := k.plugins[id]
	if !ok {
		k.mu.Unlock()
		return fmt.Errorf("plugin %s not found", id)
	}
	if !force {
		if affected := k.enabledDependentsLocked(id); len(affected) > 0 {
			k.mu.Unlock()
			return &DependentsError{Affected: affected}
		}
	}
	wasStarted := e.started
	e.state = StateDisabled
	e.started = false
	p := e.plugin
	k.mu.Unlock()
	k.Bus.UnsubscribeAll(id)
	if wasStarted {
		_ = SafeCall(ctx, func(ctx context.Context) error { return p.Stop(ctx) })
	}
	return nil
}

// ForceDisable is used by the circuit breaker (protection, not admin action).
func (k *Kernel) forceDisable(id string) {
	_ = k.disable(context.Background(), id, true)
}

// Uninstall: disable first, then remove registry metadata. Data is only
// purged when purge=true is passed to the plugin's Uninstall.
func (k *Kernel) Uninstall(ctx context.Context, id string, purge bool) error {
	// Mark removing under the same lock hold as the dependents check:
	// Enable refuses from here on, so the plugin cannot be restarted
	// while it is being torn down (previously it could, and was then
	// deleted from the registry while running).
	k.mu.Lock()
	e, ok := k.plugins[id]
	if !ok {
		k.mu.Unlock()
		return fmt.Errorf("plugin %s not found", id)
	}
	if affected := k.enabledDependentsLocked(id); len(affected) > 0 {
		k.mu.Unlock()
		return &DependentsError{Affected: affected}
	}
	e.removing = true
	k.mu.Unlock()
	if err := k.disable(ctx, id, true); err != nil {
		k.mu.Lock()
		e.removing = false
		k.mu.Unlock()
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
	k.rebuildIndexLocked()
	for i, oid := range k.order {
		if oid == id {
			k.order = append(k.order[:i], k.order[i+1:]...)
			break
		}
	}
	k.mu.Unlock()
	return nil
}

// SetConfigStore installs the durable config store and loads persisted
// configs; Register applies them to plugins registered afterwards.
func (k *Kernel) SetConfigStore(cs ConfigStore) error {
	if cs == nil {
		return nil
	}
	cfgs, err := cs.LoadConfigs()
	if err != nil {
		return fmt.Errorf("load plugin configs: %w", err)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.cfgStore = cs
	k.savedCfgs = cfgs
	return nil
}

// validateConfig checks cfg against the plugin's declared ConfigSchema
// (key -> JSON type name). Previously the schema was carried in the
// manifest but never enforced, so a config PUT could store values of
// entirely wrong types ("type pollution") and the plugin only found out
// at use time. Plugins without a schema accept any config, as before.
func validateConfig(schema map[string]string, cfg map[string]any) error {
	if len(schema) == 0 {
		return nil
	}
	for key, v := range cfg {
		want, declared := schema[key]
		if !declared {
			return fmt.Errorf("config key %q not declared in schema", key)
		}
		var ok bool
		switch want {
		case "string":
			_, ok = v.(string)
		case "bool":
			_, ok = v.(bool)
		case "number":
			_, ok = v.(float64)
		case "object":
			_, ok = v.(map[string]any)
		case "array":
			_, ok = v.([]any)
		default:
			ok = true // unknown schema type name: do not reject
		}
		if !ok {
			return fmt.Errorf("config key %q: want %s, got %T", key, want, v)
		}
	}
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
	if err := validateConfig(e.plugin.Manifest().ConfigSchema, cfg); err != nil {
		k.mu.Unlock()
		return err
	}
	e.cfg = cfg
	p := e.plugin
	cs := k.cfgStore
	k.mu.Unlock()
	if cs != nil {
		if err := cs.SaveConfig(id, cfg); err != nil {
			return fmt.Errorf("persist plugin config: %w", err)
		}
	}
	if cc, ok := p.(ConfigChanger); ok {
		return cc.OnConfigChange(cfg)
	}
	return nil
}

func (k *Kernel) GetConfig(id string) (map[string]any, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	e, ok := k.plugins[id]
	if !ok {
		return nil, false
	}
	return e.cfg, true
}

func (k *Kernel) CircuitStatus(id string) (panics int, disabled bool, ok bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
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
	// Hot path: one RLock, index lookup by (method, first segment) —
	// previously every request took the write lock, copied the whole
	// route slice, and linearly scanned it with an allocating match.
	k.mu.RLock()
	var cands []routeEntry
	if len(segs) > 0 {
		cands = k.routeIdx[r.Method+" "+segs[0]]
	}
	var matched *routeEntry
	var vars map[string]string
	var state State
	for i := range cands {
		if v, ok := match(cands[i].segs, segs); ok {
			matched, vars = &cands[i], v
			break
		}
	}
	if matched == nil {
		for i := range k.routeFall {
			if k.routeFall[i].route.Method != r.Method {
				continue
			}
			if v, ok := match(k.routeFall[i].segs, segs); ok {
				matched, vars = &k.routeFall[i], v
				break
			}
		}
	}
	exists := false
	if matched != nil {
		if e, ok := k.plugins[matched.pluginID]; ok {
			state, exists = e.state, true
		}
	}
	k.mu.RUnlock()
	if matched == nil || !exists {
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
	k.invoke(matched.pluginID, matched.route.Handler, w, rr)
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
		_ = k.disable(ctx, order[i], true)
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
