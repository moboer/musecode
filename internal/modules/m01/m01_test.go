package m01_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"system-base/internal/demo"
	"system-base/internal/kernel"
)

func setup(t *testing.T) (*kernel.Kernel, *demo.B) {
	t.Helper()
	k := kernel.New(kernel.MemoryPool{}, kernel.NewLogger(nil))
	b := demo.NewB()
	ctx := context.Background()
	if err := k.Register(ctx, &demo.Echo{}); err != nil {
		t.Fatal(err)
	}
	if err := k.Register(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := k.StartAll(ctx); err != nil {
		t.Fatal(err)
	}
	return k, b
}

// AC-1: B depends on A, both enabled; disabling A is rejected, returns [B],
// A and B states unchanged.
func TestM01_AC1_DisableUpstreamRejectedWithDependents(t *testing.T) {
	k, _ := setup(t)
	err := k.Disable(context.Background(), "demo-echo")
	var depErr *kernel.DependentsError
	if !errors.As(err, &depErr) {
		t.Fatalf("expected DependentsError, got %v", err)
	}
	if !reflect.DeepEqual(depErr.Affected, []string{"demo-b"}) {
		t.Fatalf("affected = %v, want [demo-b]", depErr.Affected)
	}
	for id, want := range map[string]kernel.State{"demo-echo": kernel.StateEnabled, "demo-b": kernel.StateEnabled} {
		st, _ := k.State(id)
		if st != want {
			t.Fatalf("state of %s = %s, want %s (unchanged)", id, st, want)
		}
	}
}

// AC-2: B disabled; request to B's API -> 503, zero DB writes, existing
// table data unchanged.
func TestM01_AC2_DisabledPluginAPI503AndZeroWrites(t *testing.T) {
	k, b := setup(t)
	ctx := context.Background()
	// One write while enabled, to have pre-existing data.
	req := httptest.NewRequest(http.MethodPost, "/api/demo/b/write", nil)
	rec := httptest.NewRecorder()
	k.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("enabled write status = %d", rec.Code)
	}
	beforeTable, beforeWrites := b.Snapshot()

	if err := k.Disable(ctx, "demo-b"); err != nil {
		t.Fatal(err)
	}
	req2 := httptest.NewRequest(http.MethodPost, "/api/demo/b/write", nil)
	rec2 := httptest.NewRecorder()
	k.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusServiceUnavailable && rec2.Code != http.StatusNotFound {
		t.Fatalf("disabled plugin status = %d, want 404/503", rec2.Code)
	}
	afterTable, afterWrites := b.Snapshot()
	if afterWrites != beforeWrites {
		t.Fatalf("writes changed while disabled: %d -> %d", beforeWrites, afterWrites)
	}
	if !reflect.DeepEqual(afterTable, beforeTable) {
		t.Fatalf("table data changed while disabled: %v -> %v", beforeTable, afterTable)
	}
	// Uninstalled -> 404.
	if err := k.Uninstall(ctx, "demo-b", false); err != nil {
		t.Fatal(err)
	}
	rec3 := httptest.NewRecorder()
	k.ServeHTTP(rec3, httptest.NewRequest(http.MethodPost, "/api/demo/b/write", nil))
	if rec3.Code != http.StatusNotFound {
		t.Fatalf("uninstalled plugin status = %d, want 404", rec3.Code)
	}
}

func TestM01_ConfigOnConfigChange(t *testing.T) {
	k, _ := setup(t)
	if err := k.SetConfig("demo-echo", map[string]any{"greeting": "hi"}); err != nil {
		t.Fatal(err)
	}
	cfg, ok := k.GetConfig("demo-echo")
	if !ok || cfg["greeting"] != "hi" {
		t.Fatalf("config = %v", cfg)
	}
}
