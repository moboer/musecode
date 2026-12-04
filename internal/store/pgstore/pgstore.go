// Package pgstore holds the PostgreSQL implementations of the durable
// store interfaces: m02.Store (tenants/orgs/users/actions/records) and
// kernel.ConfigStore (per-plugin config). All SQL dialect specifics go
// through internal/dialect (AD-03a). Every tenant-scoped statement keys
// on tenant_id, which originates from the auth context only (AD-02a);
// the store never accepts a tenant from request parameters.
package pgstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"system-base/internal/authctx"
	"system-base/internal/dialect"
	"system-base/internal/modules/m02"
)

type Store struct {
	DB *sql.DB
	D  dialect.Postgres
}

func New(db *sql.DB) *Store { return &Store{DB: db} }

func ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

func (s *Store) exec(query string, args ...any) error {
	c, cancel := ctx()
	defer cancel()
	if _, err := s.DB.ExecContext(c, query, args...); err != nil {
		return fmt.Errorf("pgstore: %w", err)
	}
	return nil
}

// --- m02.Store ---

func (s *Store) SaveTenant(t m02.Tenant) error {
	q := s.D.Upsert("tenants", []string{"id", "name", "disabled"}, "id")
	return s.exec(q, t.ID, t.Name, t.Disabled)
}

func (s *Store) SaveOrg(o m02.Org) error {
	q := s.D.Upsert("orgs", []string{"id", "tenant_id", "parent_id", "name", "ancestors"}, "id")
	return s.exec(q, o.ID, o.TenantID, o.ParentID, o.Name, o.Ancestors)
}

func (s *Store) DeleteOrg(id string) error {
	return s.exec(`DELETE FROM orgs WHERE id = $1`, id)
}

func (s *Store) SaveUser(u m02.User) error {
	perms, err := json.Marshal(u.Permissions)
	if err != nil {
		return fmt.Errorf("pgstore: marshal permissions: %w", err)
	}
	if u.Scope == "" {
		u.Scope = authctx.ScopeSelf
	}
	q := s.D.Upsert("users", []string{"id", "tenant_id", "dept_id", "username", "password_hash", "salt", "disabled", "scope", "permissions"}, "id")
	return s.exec(q, u.ID, u.TenantID, u.DeptID, u.Username, u.PasswordHash, u.Salt, u.Disabled, string(u.Scope), perms)
}

func (s *Store) SaveAction(action string) error {
	return s.exec(`INSERT INTO registered_actions (action) VALUES ($1) ON CONFLICT (action) DO NOTHING`, action)
}

func (s *Store) SaveRecord(r m02.Record) error {
	q := s.D.Upsert("records", []string{"id", "tenant_id", "owner_id", "dept_id", "value"}, "id")
	return s.exec(q, r.ID, r.TenantID, r.OwnerID, r.DeptID, r.Value)
}

// queryAll runs one SELECT and folds every row through scan. It replaces
// five near-identical query/defer/scan/Err blocks in LoadAll.
func queryAll[T any](db *sql.DB, query string, scan func(*sql.Rows) (T, error)) ([]T, error) {
	c, cancel := ctx()
	defer cancel()
	rows, err := db.QueryContext(c, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) LoadAll() (tenants []m02.Tenant, orgs []m02.Org, users []m02.User, actions []string, records []m02.Record, err error) {
	fail := func(section string, err error) error {
		return fmt.Errorf("pgstore: load %s: %w", section, err)
	}
	if tenants, err = queryAll(s.DB, `SELECT id, name, disabled FROM tenants`, func(rows *sql.Rows) (m02.Tenant, error) {
		var t m02.Tenant
		err := rows.Scan(&t.ID, &t.Name, &t.Disabled)
		return t, err
	}); err != nil {
		return nil, nil, nil, nil, nil, fail("tenants", err)
	}
	if orgs, err = queryAll(s.DB, `SELECT id, tenant_id, parent_id, name, ancestors FROM orgs`, func(rows *sql.Rows) (m02.Org, error) {
		var o m02.Org
		err := rows.Scan(&o.ID, &o.TenantID, &o.ParentID, &o.Name, &o.Ancestors)
		return o, err
	}); err != nil {
		return nil, nil, nil, nil, nil, fail("orgs", err)
	}
	if users, err = queryAll(s.DB, `SELECT id, tenant_id, dept_id, username, password_hash, salt, disabled, scope, permissions FROM users`, func(rows *sql.Rows) (m02.User, error) {
		var u m02.User
		var scope string
		var perms []byte
		if err := rows.Scan(&u.ID, &u.TenantID, &u.DeptID, &u.Username, &u.PasswordHash, &u.Salt, &u.Disabled, &scope, &perms); err != nil {
			return u, err
		}
		u.Scope = authctx.Scope(scope)
		u.Permissions = map[string]bool{}
		if len(perms) > 0 {
			if err := json.Unmarshal(perms, &u.Permissions); err != nil {
				return u, fmt.Errorf("unmarshal permissions: %w", err)
			}
		}
		return u, nil
	}); err != nil {
		return nil, nil, nil, nil, nil, fail("users", err)
	}
	if actions, err = queryAll(s.DB, `SELECT action FROM registered_actions`, func(rows *sql.Rows) (string, error) {
		var a string
		err := rows.Scan(&a)
		return a, err
	}); err != nil {
		return nil, nil, nil, nil, nil, fail("actions", err)
	}
	if records, err = queryAll(s.DB, `SELECT id, tenant_id, owner_id, dept_id, value FROM records`, func(rows *sql.Rows) (m02.Record, error) {
		var r m02.Record
		err := rows.Scan(&r.ID, &r.TenantID, &r.OwnerID, &r.DeptID, &r.Value)
		return r, err
	}); err != nil {
		return nil, nil, nil, nil, nil, fail("records", err)
	}
	return tenants, orgs, users, actions, records, nil
}

// --- kernel.ConfigStore ---

func (s *Store) LoadConfigs() (map[string]map[string]any, error) {
	c, cancel := ctx()
	defer cancel()
	rows, err := s.DB.QueryContext(c, `SELECT plugin_id, config FROM plugin_configs`)
	if err != nil {
		return nil, fmt.Errorf("pgstore: load configs: %w", err)
	}
	defer rows.Close()
	out := map[string]map[string]any{}
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, fmt.Errorf("pgstore: scan config: %w", err)
		}
		cfg := map[string]any{}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &cfg); err != nil {
				return nil, fmt.Errorf("pgstore: unmarshal config %s: %w", id, err)
			}
		}
		out[id] = cfg
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pgstore: configs: %w", err)
	}
	return out, nil
}

func (s *Store) SaveConfig(id string, cfg map[string]any) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("pgstore: marshal config: %w", err)
	}
	c, cancel := ctx()
	defer cancel()
	_, err = s.DB.ExecContext(c,
		`INSERT INTO plugin_configs (plugin_id, config, updated_at) VALUES ($1, $2, now())
		 ON CONFLICT (plugin_id) DO UPDATE SET config = EXCLUDED.config, updated_at = now()`,
		id, raw)
	if err != nil {
		return fmt.Errorf("pgstore: save config: %w", err)
	}
	return nil
}

// Compile-time interface checks.
var _ m02.Store = (*Store)(nil)
