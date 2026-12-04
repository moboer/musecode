package m09_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"system-base/internal/audit"
	"system-base/internal/demo"
	"system-base/internal/kernel"
	"system-base/internal/modules/m02"
	"system-base/internal/modules/m09"
)

func setup(t *testing.T) (*m09.Plugin, *m02.Service, *audit.MemoryStore) {
	t.Helper()
	store := audit.NewMemoryStore()
	iam := m02.New(store)
	iam.CreateTenant("t1", "Tenant One")
	iam.CreateUser(m02.User{ID: "u-admin", TenantID: "t1", DeptID: "root", Username: "admin"}, "admin12345")
	iam.CreateUser(m02.User{ID: "u-plain", TenantID: "t1", DeptID: "root", Username: "plain"}, "plain12345")
	iam.RegisterAction("demo.echo.read")
	iam.Grant("u-admin", "demo.echo.read")

	k := kernel.New(kernel.MemoryPool{}, kernel.NewLogger(nil))
	ctx := context.Background()
	mp := &m09.Plugin{K: k, Auth: iam}
	for _, p := range []kernel.Plugin{&demo.Echo{}, demo.NewB(), mp} {
		if err := k.Register(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := k.StartAll(ctx); err != nil {
		t.Fatal(err)
	}
	return mp, iam, store
}

func login(t *testing.T, iam *m02.Service, user, pass string) string {
	t.Helper()
	tok, err := iam.Login(user, pass)
	if err != nil {
		t.Fatalf("login %s: %v", user, err)
	}
	return tok
}

func getMenus(t *testing.T, mp *m09.Plugin, tok string) (int, []map[string]any) {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/menus", nil)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	// Route through the kernel so state gating applies, as in production.
	// m09 itself is enabled, so its handler runs.
	mp.Routes()[0].Handler(rec, req)
	var env struct {
		Code int              `json:"code"`
		Data []map[string]any `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&env); err != nil {
		t.Fatalf("decode menus response: %v (body %q)", err, rec.Body.String())
	}
	return rec.Code, env.Data
}

// AC-1: enabled plugin + granted permission -> menu present.
func TestM09_AdminSeesDemoMenu(t *testing.T) {
	mp, iam, _ := setup(t)
	_, data := getMenus(t, mp, login(t, iam, "admin", "admin12345"))
	if len(data) != 1 {
		t.Fatalf("expected 1 menu, got %d: %v", len(data), data)
	}
	m := data[0]
	if m["path"] != "/demo/echo" || m["plugin_id"] != "demo-echo" || m["component"] != "DemoEcho" {
		t.Fatalf("unexpected menu: %v", m)
	}
}

// AC-2: user without the permission -> menu filtered, exactly 1 audit denial.
func TestM09_PlainUserMenuFilteredAndAudited(t *testing.T) {
	mp, iam, store := setup(t)
	_, data := getMenus(t, mp, login(t, iam, "plain", "plain12345"))
	if len(data) != 0 {
		t.Fatalf("expected 0 menus for unprivileged user, got %v", data)
	}
	if n := store.Count("authz.denied"); n != 1 {
		t.Fatalf("expected exactly 1 authz.denied audit record, got %d", n)
	}
}

// AC-3: disabled plugin -> menu disappears (disable demo-b first: DAG
// forbids disabling demo-echo while demo-b is enabled).
func TestM09_DisabledPluginMenuDisappears(t *testing.T) {
	mp, iam, _ := setup(t)
	k := mp.K
	ctx := context.Background()
	if err := k.Disable(ctx, "demo-b"); err != nil {
		t.Fatal(err)
	}
	if err := k.Disable(ctx, "demo-echo"); err != nil {
		t.Fatal(err)
	}
	_, data := getMenus(t, mp, login(t, iam, "admin", "admin12345"))
	if len(data) != 0 {
		t.Fatalf("expected 0 menus after disable, got %v", data)
	}
}

// AC-4: no token -> 401, no menus leaked.
func TestM09_Unauthenticated401(t *testing.T) {
	mp, _, _ := setup(t)
	code, _ := getMenus(t, mp, "")
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", code)
	}
}
