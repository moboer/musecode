package pgstore_test

// Integration tests against a real PostgreSQL. Gated on
// SYSTEM_BASE_TEST_DSN: skipped when unset, so the default suite stays
// hermetic. All rows use a unique per-run prefix and are cleaned up.

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"system-base/internal/audit"
	"system-base/internal/authctx"
	"system-base/internal/modules/m02"
	"system-base/internal/pgdb"
	"system-base/internal/store/pgstore"
)

var prefix = fmt.Sprintf("itest%d-", time.Now().UnixNano()%100000000)

func openStore(t *testing.T) (*pgstore.Store, *pgdb.Pool) {
	t.Helper()
	dsn := os.Getenv("SYSTEM_BASE_TEST_DSN")
	if dsn == "" {
		t.Skip("SYSTEM_BASE_TEST_DSN unset: skipping PostgreSQL integration test")
	}
	pool, err := pgdb.Open(context.Background(), dsn)
	if err != nil {
		t.Fatalf("open pg: %v", err)
	}
	if err := pgdb.Migrate(context.Background(), pool.DB); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		stmts := []string{
			`DELETE FROM records WHERE id LIKE $1`,
			`DELETE FROM users WHERE id LIKE $1`,
			`DELETE FROM orgs WHERE id LIKE $1`,
			`DELETE FROM tenants WHERE id LIKE $1`,
			`DELETE FROM plugin_configs WHERE plugin_id LIKE $1`,
			`DELETE FROM audit_records WHERE action LIKE $1`,
		}
		for _, q := range stmts {
			_, _ = pool.DB.ExecContext(context.Background(), q, prefix+"%")
		}
		_ = pool.Close()
	})
	return pgstore.New(pool.DB), pool
}

func TestPG_IAMWriteThroughAndReload(t *testing.T) {
	st, pool := openStore(t)
	a1 := audit.NewPGStore(pool.DB)
	svc1 := m02.NewWithStore(a1, st)
	svc1.CreateTenant(prefix+"ta", "Tenant A")
	svc1.CreateOrg(m02.Org{ID: prefix + "root", TenantID: prefix + "ta", Name: "Root"})
	svc1.CreateUser(m02.User{ID: prefix + "u1", TenantID: prefix + "ta", DeptID: prefix + "root", Username: prefix + "alice", Scope: authctx.ScopeAll}, "alicepass1")
	svc1.RegisterAction(prefix + "doc.read")
	svc1.Grant(prefix+"u1", prefix+"doc.read")
	svc1.PutRecord(m02.Record{ID: prefix + "r1", TenantID: prefix + "ta", OwnerID: prefix + "u1", DeptID: prefix + "root", Value: "hello"})
	if err := svc1.PersistErr(); err != nil {
		t.Fatalf("write-through failed: %v", err)
	}

	// Fresh service over the same DB = simulated process restart.
	svc2 := m02.NewWithStore(audit.NewPGStore(pool.DB), st)
	if err := svc2.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	if svc2.TenantCount() == 0 {
		t.Fatal("no tenants loaded after reload")
	}
	tok, err := svc2.Login(prefix+"alice", "alicepass1")
	if err != nil {
		t.Fatalf("login after reload: %v", err)
	}
	ac, ok := svc2.Authenticate(tok)
	if !ok || ac.TenantID != prefix+"ta" {
		t.Fatalf("auth ctx after reload = %+v ok=%v", ac, ok)
	}
	if !svc2.Authorize(ac, prefix+"doc.read", "127.0.0.1") {
		t.Fatal("granted action must survive reload")
	}
	rec, found := svc2.GetRecord(ac, prefix+"r1")
	if !found || rec.Value != "hello" {
		t.Fatalf("record after reload = %+v found=%v", rec, found)
	}
}

func TestPG_CrossTenantIsolation(t *testing.T) {
	st, pool := openStore(t)
	svc1 := m02.NewWithStore(audit.NewPGStore(pool.DB), st)
	svc1.CreateTenant(prefix+"ta", "A")
	svc1.CreateTenant(prefix+"tb", "B")
	svc1.CreateUser(m02.User{ID: prefix + "ua", TenantID: prefix + "ta", Username: prefix + "anna", Scope: authctx.ScopeAll}, "annapass1")
	svc1.PutRecord(m02.Record{ID: prefix + "rb", TenantID: prefix + "tb", OwnerID: "someone", Value: "tenant-b-secret"})
	if err := svc1.PersistErr(); err != nil {
		t.Fatalf("write-through failed: %v", err)
	}

	// The row itself must carry tenant B's id (AD-02 row-level tenant_id).
	var rowTenant string
	if err := pool.DB.QueryRowContext(context.Background(),
		`SELECT tenant_id FROM records WHERE id = $1`, prefix+"rb").Scan(&rowTenant); err != nil {
		t.Fatalf("read record row: %v", err)
	}
	if rowTenant != prefix+"tb" {
		t.Fatalf("records.tenant_id = %q, want %q", rowTenant, prefix+"tb")
	}

	svc2 := m02.NewWithStore(audit.NewPGStore(pool.DB), st)
	if err := svc2.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	tok, err := svc2.Login(prefix+"anna", "annapass1")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	ac, _ := svc2.Authenticate(tok)
	if rec, found := svc2.GetRecord(ac, prefix+"rb"); found || rec != nil {
		t.Fatalf("cross-tenant leak after reload: %+v found=%v", rec, found)
	}
	for _, r := range svc2.ListRecords(ac) {
		if r.TenantID != prefix+"ta" {
			t.Fatalf("list leaked tenant %s record", r.TenantID)
		}
	}
}

func TestPG_AuditAppendAndRead(t *testing.T) {
	_, pool := openStore(t)
	store := audit.NewPGStore(pool.DB)
	action := prefix + "thing.done"
	before := store.Count(action)
	out := store.Append(audit.Record{
		Actor: "tester", TenantID: prefix + "ta", Action: action, Target: "x",
		After: map[string]any{"password": "should-be-redacted", "note": "visible"},
		IP:    "127.0.0.1",
	})
	if out.ID == 0 {
		t.Fatal("append returned ID 0 (insert failed)")
	}
	if got := store.Count(action); got != before+1 {
		t.Fatalf("count = %d, want %d", got, before+1)
	}
	found := false
	for _, r := range store.List() {
		if r.ID == out.ID {
			found = true
			if r.After["password"] != "***" {
				t.Fatalf("audit payload not redacted: %v", r.After)
			}
			if r.After["note"] != "visible" {
				t.Fatalf("audit payload lost: %v", r.After)
			}
		}
	}
	if !found {
		t.Fatal("appended audit record not in List()")
	}
}

func TestPG_PluginConfigRoundTrip(t *testing.T) {
	st, _ := openStore(t)
	id := prefix + "plugin"
	if err := st.SaveConfig(id, map[string]any{"greeting": "hi", "level": float64(3)}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	cfgs, err := st.LoadConfigs()
	if err != nil {
		t.Fatalf("load configs: %v", err)
	}
	got, ok := cfgs[id]
	if !ok || got["greeting"] != "hi" || got["level"] != float64(3) {
		t.Fatalf("config round trip = %+v ok=%v", got, ok)
	}
	// Upsert overwrites.
	if err := st.SaveConfig(id, map[string]any{"greeting": "yo"}); err != nil {
		t.Fatalf("save config 2: %v", err)
	}
	cfgs, _ = st.LoadConfigs()
	if cfgs[id]["greeting"] != "yo" {
		t.Fatalf("config upsert = %+v", cfgs[id])
	}
}
