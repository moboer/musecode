package kernel_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"system-base/internal/demo"
	"system-base/internal/kernel"
)

func TestKernel_CircuitBreakerAfter5Panics(t *testing.T) {
	k := kernel.New(kernel.MemoryPool{}, kernel.NewLogger(nil))
	ctx := context.Background()
	if err := k.Register(ctx, demo.Panic{}); err != nil {
		t.Fatal(err)
	}
	if err := k.Enable(ctx, "demo-panic"); err != nil {
		t.Fatal(err)
	}
	alarms := 0
	k.Bus.Subscribe("tester", "plugin.alarm", func(ev kernel.Event) { alarms++ })
	for i := 0; i < kernel.CircuitBreakerThreshold; i++ {
		rec := httptest.NewRecorder()
		k.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/demo/panic", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("panic call %d status = %d", i, rec.Code)
		}
	}
	st, _ := k.State("demo-panic")
	if st != kernel.StateDisabled {
		t.Fatalf("after 5 panics state = %s, want disabled", st)
	}
	if alarms != 1 {
		t.Fatalf("alarm events = %d, want 1", alarms)
	}
	// Now disabled: 503, handler not executed.
	rec := httptest.NewRecorder()
	k.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/demo/panic", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled status = %d, want 503", rec.Code)
	}
}

func TestKernel_FailFastValidate(t *testing.T) {
	k := kernel.New(kernel.MemoryPool{}, kernel.NewLogger(nil))
	k.AddChecker(kernel.CheckerFunc{N: "db", F: func(ctx context.Context) error { return errors.New("connection refused") }})
	err := k.Validate(context.Background())
	if err == nil || !strings.Contains(err.Error(), "fail-fast") {
		t.Fatalf("validate err = %v", err)
	}
}

func TestKernel_DIContainerAndSecretRedaction(t *testing.T) {
	c := kernel.NewContainer()
	c.Register("x", 42)
	if v, ok := c.Get("x"); !ok || v.(int) != 42 {
		t.Fatal("container get failed")
	}
	if got := kernel.RedactValue("api_token", "abc123"); got != "***" {
		t.Fatalf("token not redacted: %v", got)
	}
	if got := kernel.RedactValue("username", "alice"); got != "alice" {
		t.Fatalf("username wrongly redacted: %v", got)
	}
}

func TestKernel_SafeGoRecovers(t *testing.T) {
	done := make(chan bool, 1)
	kernel.SafeGo(kernel.NewLogger(nil), "w", func() { panic("x") })
	kernel.SafeGo(kernel.NewLogger(nil), "w2", func() { done <- true })
	if !<-done {
		t.Fatal("second worker did not run")
	}
}
