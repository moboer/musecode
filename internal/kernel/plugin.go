package kernel

import (
	"context"
	"net/http"
)

type State string

const (
	StateInstalled   State = "installed"
	StateEnabled     State = "enabled"
	StateDisabled    State = "disabled"
	StateUninstalled State = "uninstalled"
)

type Manifest struct {
	ID           string            `json:"id"`
	Version      string            `json:"version"`
	KernelRange  string            `json:"kernel_range"`
	Dependencies []string          `json:"dependencies"`
	Permissions  []string          `json:"permissions"`
	ConfigSchema map[string]string `json:"config_schema,omitempty"`
	Menus        []MenuItem        `json:"menus,omitempty"`
}

// MenuItem is one menu entry a plugin declares (M09). Path is the frontend
// route, Component is the frontend page-registry key, Permission is an M02
// action (empty = visible to any authenticated user). Parent groups items
// under a parent menu path; Order sorts siblings ascending.
type MenuItem struct {
	Path       string `json:"path"`
	Title      string `json:"title"`
	Icon       string `json:"icon,omitempty"`
	Order      int    `json:"order"`
	Parent     string `json:"parent,omitempty"`
	Permission string `json:"permission,omitempty"`
	Component  string `json:"component,omitempty"`
}

// Route is one HTTP route owned by a plugin. Pattern segments may contain
// {name} placeholders, extracted via PathValue(r, name).
type Route struct {
	Method  string
	Pattern string
	Handler http.HandlerFunc
}

type Plugin interface {
	Manifest() Manifest
	Init(ctx context.Context) error
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Uninstall(ctx context.Context) error
	Routes() []Route
}

// ConfigChanger is optionally implemented by plugins wanting config callbacks.
type ConfigChanger interface {
	OnConfigChange(cfg map[string]any) error
}

// Checker is a fail-fast / readiness dependency check (DB ping, license...).
type Checker interface {
	Name() string
	Check(ctx context.Context) error
}

type CheckerFunc struct {
	N string
	F func(ctx context.Context) error
}

func (c CheckerFunc) Name() string                    { return c.N }
func (c CheckerFunc) Check(ctx context.Context) error { return c.F(ctx) }

// Pool is the DB pool abstraction. Phase 1 ships an in-memory marker impl;
// the PostgreSQL pool plugs in behind this interface in deployment.
type Pool interface {
	Ping(ctx context.Context) error
	Close() error
}

type MemoryPool struct{}

func (MemoryPool) Ping(ctx context.Context) error { return nil }
func (MemoryPool) Close() error                   { return nil }
