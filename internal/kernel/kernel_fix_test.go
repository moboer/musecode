package kernel_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"system-base/internal/demo"
	"system-base/internal/kernel"
)

// schemaPlugin declares a ConfigSchema so SetConfig validation engages.
type schemaPlugin struct{ *demo.Echo }

func (schemaPlugin) Manifest() kernel.Manifest {
	m := (&demo.Echo{}).Manifest()
	m.ID = "schema-demo"
	m.Menus = nil
	m.ConfigSchema = map[string]string{"mode": "string", "retries": "number", "debug": "bool"}
	return m
}

// Regression: ConfigSchema existed in the manifest but was never
// enforced — a config PUT could store wrong-typed values silently.
func TestKernel_ConfigSchemaValidation(t *testing.T) {
	k := kernel.New(kernel.MemoryPool{}, kernel.NewLogger(nil))
	ctx := context.Background()
	if err := k.Register(ctx, &schemaPlugin{Echo: &demo.Echo{}}); err != nil {
		t.Fatal(err)
	}
	if err := k.SetConfig("schema-demo", map[string]any{"mode": "fast", "retries": float64(3), "debug": true}); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if err := k.SetConfig("schema-demo", map[string]any{"retries": "three"}); err == nil {
		t.Fatal("wrong-typed value accepted")
	}
	if err := k.SetConfig("schema-demo", map[string]any{"undeclared": 1}); err == nil {
		t.Fatal("undeclared key accepted")
	}
}

// Race fodder + invariant check: while requests are being dispatched,
// a plugin is disabled/enabled in a loop. Under -race this hunts for
// data races in dispatch vs lifecycle; functionally, the upstream
// plugin (never touched) must keep answering 200 throughout, and the
// DAG invariant must hold at the end (demo-b may only be enabled while
// demo-echo is enabled — demo-echo is never disabled here).
func TestKernel_ConcurrentDispatchAndLifecycle(t *testing.T) {
	k := kernel.New(kernel.MemoryPool{}, kernel.NewLogger(nil))
	ctx := context.Background()
	if err := k.Register(ctx, &demo.Echo{}); err != nil {
		t.Fatal(err)
	}
	if err := k.Register(ctx, demo.NewB()); err != nil {
		t.Fatal(err)
	}
	if err := k.StartAll(ctx); err != nil {
		t.Fatal(err)
	}
	stop := time.Now().Add(300 * time.Millisecond)
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(stop) {
				rec := httptest.NewRecorder()
				k.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/demo/echo?q=x", nil))
				if rec.Code != http.StatusOK {
					t.Errorf("echo status = %d during lifecycle churn", rec.Code)
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for time.Now().Before(stop) {
			_ = k.Disable(ctx, "demo-b")
			_ = k.Enable(ctx, "demo-b")
		}
	}()
	wg.Wait()
	st, _ := k.State("demo-echo")
	if st != kernel.StateEnabled {
		t.Fatalf("demo-echo state = %s, want enabled", st)
	}
	// DAG: disabling the upstream while the dependent is enabled must
	// still be rejected atomically after the churn.
	_ = k.Enable(ctx, "demo-b")
	if err := k.Disable(ctx, "demo-echo"); err == nil {
		t.Fatal("disable of demo-echo with enabled demo-b was not rejected")
	}
}
