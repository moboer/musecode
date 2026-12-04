// system-base phase-1 server: microkernel + M01 + M02 + M06 + M12 + M05
// contract skeleton + demo plugins. Frozen decisions: see docs/DECISIONS.md.
package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"system-base/internal/audit"
	"system-base/internal/demo"
	"system-base/internal/kernel"
	"system-base/internal/license"
	"system-base/internal/modules/m01"
	"system-base/internal/modules/m02"
	"system-base/internal/modules/m09"
	"system-base/internal/modules/m12"
	"system-base/internal/pgdb"
	"system-base/internal/store/pgstore"
	"system-base/internal/webui"
)

func main() {
	addr := os.Getenv("SYSTEM_BASE_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		time.Local = loc
	}

	log := kernel.NewLogger(os.Stdout)
	ctx := context.Background()

	// Persistence (AD-03a): SYSTEM_BASE_DB_DSN set -> PostgreSQL is the
	// durable store; unset -> phase-1 in-memory stores. A configured but
	// unreachable DB is fail-fast: exit before listening.
	var pool kernel.Pool = kernel.MemoryPool{}
	var auditStore audit.Store = audit.NewMemoryStore()
	var iamStore m02.Store
	var cfgStore kernel.ConfigStore
	if dsn := os.Getenv("SYSTEM_BASE_DB_DSN"); dsn != "" {
		pgPool, err := pgdb.Open(ctx, dsn)
		if err != nil {
			log.Error("fail-fast: PostgreSQL unreachable, refusing to listen", map[string]any{"err": err.Error()})
			os.Exit(1)
		}
		if err := pgdb.Migrate(ctx, pgPool.DB); err != nil {
			log.Error("fail-fast: PostgreSQL migration failed, refusing to listen", map[string]any{"err": err.Error()})
			os.Exit(1)
		}
		pool = pgPool
		auditStore = audit.NewPGStore(pgPool.DB)
		pgStores := pgstore.New(pgPool.DB)
		iamStore = pgStores
		cfgStore = pgStores
		log.Info("persistence: PostgreSQL", map[string]any{"dsn_configured": true})
	} else {
		log.Info("persistence: in-memory (SYSTEM_BASE_DB_DSN unset)", nil)
	}

	k := kernel.New(pool, log)

	// Fail-fast checkers: DB ping (pool, in Validate) + license.
	verifier := license.DevVerifier{} // dev only; plug Ed25519Verifier in prod
	k.AddChecker(kernel.CheckerFunc{N: "license", F: func(ctx context.Context) error { return verifier.Verify() }})
	k.AddChecker(kernel.CheckerFunc{N: "db", F: func(ctx context.Context) error { return k.Pool.Ping(ctx) }})

	k.DI.Register("audit", auditStore)
	k.DI.Register("dialect", "postgres")
	if err := k.SetConfigStore(cfgStore); err != nil {
		log.Error("fail-fast: load plugin configs failed", map[string]any{"err": err.Error()})
		os.Exit(1)
	}

	iam := m02.NewWithStore(auditStore, iamStore)
	if iamStore != nil {
		if err := iam.Load(); err != nil {
			log.Error("fail-fast: load IAM state from PostgreSQL failed", map[string]any{"err": err.Error()})
			os.Exit(1)
		}
	}
	if iam.TenantCount() == 0 {
		seed(iam) // first boot on an empty store; writes through to PG
		if err := iam.PersistErr(); err != nil {
			log.Error("seed persistence failed", map[string]any{"err": err.Error()})
		}
	}
	k.DI.Register("iam", iam)

	health := &m12.Health{K: k, Auth: iam}

	plugins := []kernel.Plugin{
		&m01.Plugin{K: k},
		&m02.Plugin{Svc: iam},
		&m12.Plugin{H: health},
		&m09.Plugin{K: k, Auth: iam},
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
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/health") {
			k.ServeHTTP(w, r)
			return
		}
		webui.Handler(w, r)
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
	iam.RegisterAction("demo.echo.read")
	iam.Grant("u-admin", "demo.echo.read")
	iam.PutRecord(m02.Record{ID: "rec-t1", TenantID: "t1", OwnerID: "u-admin", DeptID: "root", Value: "tenant-one-data"})
	iam.PutRecord(m02.Record{ID: "rec-t2", TenantID: "t2", OwnerID: "u-other", DeptID: "root", Value: "tenant-two-data"})
}
