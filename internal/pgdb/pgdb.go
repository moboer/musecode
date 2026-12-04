// Package pgdb wires the real PostgreSQL connection pool behind the
// kernel.Pool interface (AD-03a: single PostgreSQL) and owns the schema
// migration. SQL dialect specifics stay in internal/dialect; this package
// only holds connection lifecycle and DDL.
package pgdb

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // database/sql driver "pgx"
)

// Pool is a kernel.Pool backed by a real database/sql connection pool.
type Pool struct{ DB *sql.DB }

func (p *Pool) Ping(ctx context.Context) error { return p.DB.PingContext(ctx) }
func (p *Pool) Close() error                   { return p.DB.Close() }

// Open connects and verifies reachability. Callers treat an error as
// fail-fast: the process must exit without listening.
func Open(ctx context.Context, dsn string) (*Pool, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("pgdb: open: %w", err)
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)
	p := &Pool{DB: db}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := p.Ping(pingCtx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("pgdb: ping: %w", err)
	}
	return p, nil
}

// schema is the phase-1 persistence layout. Every statement is idempotent;
// Migrate runs at startup when a DSN is configured (see README).
var schema = []string{
	`CREATE TABLE IF NOT EXISTS tenants (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		disabled BOOLEAN NOT NULL DEFAULT FALSE
	)`,
	`CREATE TABLE IF NOT EXISTS orgs (
		id TEXT PRIMARY KEY,
		tenant_id TEXT NOT NULL,
		parent_id TEXT NOT NULL DEFAULT '',
		name TEXT NOT NULL,
		ancestors TEXT NOT NULL DEFAULT '/'
	)`,
	`CREATE INDEX IF NOT EXISTS idx_orgs_tenant ON orgs (tenant_id)`,
	`CREATE TABLE IF NOT EXISTS users (
		id TEXT PRIMARY KEY,
		tenant_id TEXT NOT NULL,
		dept_id TEXT NOT NULL DEFAULT '',
		username TEXT NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		salt TEXT NOT NULL,
		disabled BOOLEAN NOT NULL DEFAULT FALSE,
		scope TEXT NOT NULL DEFAULT 'self',
		permissions JSONB NOT NULL DEFAULT '{}'::jsonb
	)`,
	`CREATE INDEX IF NOT EXISTS idx_users_tenant ON users (tenant_id)`,
	`CREATE TABLE IF NOT EXISTS registered_actions (
		action TEXT PRIMARY KEY
	)`,
	`CREATE TABLE IF NOT EXISTS records (
		id TEXT PRIMARY KEY,
		tenant_id TEXT NOT NULL,
		owner_id TEXT NOT NULL DEFAULT '',
		dept_id TEXT NOT NULL DEFAULT '',
		value TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_records_tenant ON records (tenant_id)`,
	`CREATE TABLE IF NOT EXISTS plugin_configs (
		plugin_id TEXT PRIMARY KEY,
		config JSONB NOT NULL DEFAULT '{}'::jsonb,
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
	)`,
	`CREATE TABLE IF NOT EXISTS audit_records (
		id BIGSERIAL PRIMARY KEY,
		actor TEXT NOT NULL DEFAULT '',
		tenant_id TEXT NOT NULL DEFAULT '',
		action TEXT NOT NULL,
		target TEXT NOT NULL DEFAULT '',
		before_data JSONB,
		after_data JSONB,
		ip TEXT NOT NULL DEFAULT '',
		at TIMESTAMPTZ NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_audit_action ON audit_records (action)`,
	`CREATE INDEX IF NOT EXISTS idx_audit_tenant ON audit_records (tenant_id)`,
}

// Migrate applies the idempotent DDL above. Safe to run on every boot.
func Migrate(ctx context.Context, db *sql.DB) error {
	for i, stmt := range schema {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("pgdb: migrate statement %d: %w", i, err)
		}
	}
	return nil
}
