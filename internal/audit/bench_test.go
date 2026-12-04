package audit_test

import (
	"testing"
	"time"

	"system-base/internal/audit"
)

func BenchmarkMemoryStoreAppend(b *testing.B) {
	s := audit.NewMemoryStore()
	r := audit.Record{
		Actor: "u-admin", TenantID: "t1", Action: "authz.denied",
		Target: "demo.echo.read", IP: "127.0.0.1", At: time.Now(),
		After: map[string]any{"registered": true},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Append(r)
	}
}
