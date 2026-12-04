package kernel_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"system-base/internal/demo"
	"system-base/internal/kernel"
)

func benchKernel(b *testing.B) *kernel.Kernel {
	b.Helper()
	k := kernel.New(kernel.MemoryPool{}, kernel.NewLogger(nil))
	ctx := context.Background()
	for _, p := range []kernel.Plugin{&demo.Echo{}, demo.NewB(), demo.Panic{}} {
		if err := k.Register(ctx, p); err != nil {
			b.Fatal(err)
		}
	}
	if err := k.StartAll(ctx); err != nil {
		b.Fatal(err)
	}
	return k
}

// BenchmarkServeHTTPDemoEcho measures full kernel dispatch: split, route
// scan/match, state gate, handler invocation, panic-counter reset.
func BenchmarkServeHTTPDemoEcho(b *testing.B) {
	k := benchKernel(b)
	req := httptest.NewRequest(http.MethodGet, "/api/demo/echo?q=x", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		k.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}

// noopPlugin isolates pure kernel dispatch cost (no handler work, no
// JSON encoding) from BenchmarkServeHTTPDemoEcho's end-to-end number.
// NOTE: added after the routing-index optimization, so it has no
// pre-optimization baseline — it is reported as context only.
type noopPlugin struct{}

func (noopPlugin) Manifest() kernel.Manifest {
	return kernel.Manifest{ID: "noop", Version: "1.0.0", KernelRange: ">=1.0.0"}
}
func (noopPlugin) Init(ctx context.Context) error      { return nil }
func (noopPlugin) Start(ctx context.Context) error     { return nil }
func (noopPlugin) Stop(ctx context.Context) error      { return nil }
func (noopPlugin) Uninstall(ctx context.Context) error { return nil }
func (noopPlugin) Routes() []kernel.Route {
	return []kernel.Route{{Method: "GET", Pattern: "/api/noop/{id}", Handler: func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}}}
}

func BenchmarkServeHTTPNoopDispatch(b *testing.B) {
	k := kernel.New(kernel.MemoryPool{}, kernel.NewLogger(nil))
	ctx := context.Background()
	if err := k.Register(ctx, noopPlugin{}); err != nil {
		b.Fatal(err)
	}
	if err := k.Enable(ctx, "noop"); err != nil {
		b.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/noop/42", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		k.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}

func BenchmarkEventBusPublish(b *testing.B) {
	bus := kernel.NewEventBus()
	bus.Subscribe("p1", "topic", func(kernel.Event) {})
	bus.Subscribe("p2", "topic", func(kernel.Event) {})
	bus.Subscribe("p3", "topic", func(kernel.Event) {})
	data := map[string]any{"k": "v"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bus.Publish("topic", data)
	}
}

func BenchmarkEventBusPublishNoSubs(b *testing.B) {
	bus := kernel.NewEventBus()
	data := map[string]any{"k": "v"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bus.Publish("topic", data)
	}
}
