// system-base phase-1 server: microkernel + M01 + M02 + M06 + M12 + M05
// contract skeleton + demo plugins. Frozen decisions: see docs/DECISIONS.md.
package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"system-base/internal/audit"
	"system-base/internal/demo"
	"system-base/internal/kernel"
	"system-base/internal/license"
	"system-base/internal/modules/m01"
	"system-base/internal/modules/m02"
	"system-base/internal/modules/m12"
	"system-base/internal/webui"
)

// tz is frozen to Asia/Shanghai.
var _ = time.FixedZone("Asia/Shanghai", 8*3600)

func main() {
	addr := os.Getenv("SYSTEM_BASE_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		time.Local = loc
	}

	log := kernel.NewLogger(os.Stdout)
	k := kernel.New(kernel.MemoryPool{}, log)

	// Fail-fast checkers: DB ping (pool, in Validate) + license.
	verifier := license.DevVerifier{} // dev only; plug Ed25519Verifier in prod
	k.AddChecker(kernel.CheckerFunc{N: "license", F: func(ctx context.Context) error { return verifier.Verify() }})
	k.AddChecker(kernel.CheckerFunc{N: "db", F: func(ctx context.Context) error { return k.Pool.Ping(ctx) }})

	auditStore := audit.NewMemoryStore()
	k.DI.Register("audit", auditStore)
	k.DI.Register("dialect", "postgres")

	iam := m02.New(auditStore)
	seed(iam)
	k.DI.Register("iam", iam)

	health := &m12.Health{K: k, Auth: iam}

	ctx := context.Background()
	plugins := []kernel.Plugin{
		&m01.Plugin{K: k},
		&m02.Plugin{Svc: iam},
		&m12.Plugin{H: health},
		&demo.Echo{},
		demo.NewB(),
	}
	for _, p := range plugins {
		if err := k.Register(ctx, p); err != nil {
			log.Error("register failed", map[string]any{"err": err.Error()})
			os.Exit(1)
		}
	}
	if err := k.StartAll(ctx); err != nil {
		log.Error("start failed", map[string]any{"err": err.Error()})
		os.Exit(1)
	}

	// Fail-fast: validate BEFORE listening; on failure exit without a port.
	if err := k.Validate(ctx); err != nil {
		log.Error("fail-fast: refusing to listen", map[string]any{"err": err.Error()})
		os.Exit(1)
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			webui.Handler(w, r)
			return
		}
		k.ServeHTTP(w, r)
	})
	srv := &http.Server{Addr: addr, Handler: handler}

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-sigCtx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), kernel.ShutdownGrace)
		defer cancel()
		_ = srv.Shutdown(shCtx)
		_ = k.Shutdown()
	}()

	log.Info("system-base listening", map[string]any{"addr": addr})
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, "server:", err)
		os.Exit(1)
	}
}

func seed(iam *m02.Service) {
	iam.CreateTenant("t1", "Tenant One")
	iam.CreateTenant("t2", "Tenant Two")
	iam.CreateOrg(m02.Org{ID: "root", TenantID: "t1", Name: "Root"})
	iam.CreateOrg(m02.Org{ID: "eng", TenantID: "t1", ParentID: "root", Name: "Engineering"})
	admin := iam.CreateUser(m02.User{ID: "u-admin", TenantID: "t1", DeptID: "root", Username: "admin"}, "admin12345")
	_ = admin
	iam.RegisterAction("iam.user.read")
	iam.Grant("u-admin", "iam.user.read")
	iam.PutRecord(m02.Record{ID: "rec-t1", TenantID: "t1", OwnerID: "u-admin", DeptID: "root", Value: "tenant-one-data"})
	iam.PutRecord(m02.Record{ID: "rec-t2", TenantID: "t2", OwnerID: "u-other", DeptID: "root", Value: "tenant-two-data"})
}
