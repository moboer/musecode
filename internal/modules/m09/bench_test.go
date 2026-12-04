package m09_test

import (
	"context"
	"net/http/httptest"
	"testing"

	"system-base/internal/audit"
	"system-base/internal/demo"
	"system-base/internal/kernel"
	"system-base/internal/modules/m02"
	"system-base/internal/modules/m09"
)

func setupBench(b *testing.B) (*m09.Plugin, *m02.Service) {
	b.Helper()
	iam := m02.New(audit.NewMemoryStore())
	iam.CreateTenant("t1", "Tenant One")
	iam.CreateUser(m02.User{ID: "u-admin", TenantID: "t1", DeptID: "root", Username: "admin"}, "admin12345")
	iam.RegisterAction("demo.echo.read")
	iam.Grant("u-admin", "demo.echo.read")
	k := kernel.New(kernel.MemoryPool{}, kernel.NewLogger(nil))
	ctx := context.Background()
	mp := &m09.Plugin{K: k, Auth: iam}
	for _, p := range []kernel.Plugin{&demo.Echo{}, demo.NewB(), mp} {
		if err := k.Register(ctx, p); err != nil {
			b.Fatal(err)
		}
	}
	if err := k.StartAll(ctx); err != nil {
		b.Fatal(err)
	}
	return mp, iam
}

// BenchmarkMenuAggregation measures GET /api/menus end to end at the
// handler level: kernel List snapshot + per-item Authorize + sort.
func BenchmarkMenuAggregation(b *testing.B) {
	mp, iam := setupBench(b)
	tok, err := iam.Login("admin", "admin12345")
	if err != nil {
		b.Fatal(err)
	}
	h := mp.Routes()[0].Handler
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest("GET", "/api/menus", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.RemoteAddr = "127.0.0.1:1234"
		rec := httptest.NewRecorder()
		h(rec, req)
		if rec.Code != 200 {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}

var _ = m09.Plugin{}
