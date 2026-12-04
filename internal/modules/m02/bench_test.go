package m02_test

import (
	"testing"

	"system-base/internal/audit"
	"system-base/internal/authctx"
	"system-base/internal/modules/m02"
)

func benchService(b *testing.B) (*m02.Service, string) {
	b.Helper()
	s := m02.New(audit.NewMemoryStore())
	s.CreateTenant("t1", "Tenant One")
	s.CreateUser(m02.User{ID: "u-admin", TenantID: "t1", DeptID: "root", Username: "admin"}, "admin12345")
	s.RegisterAction("iam.user.read")
	s.Grant("u-admin", "iam.user.read")
	tok, err := s.Login("admin", "admin12345")
	if err != nil {
		b.Fatal(err)
	}
	return s, tok
}

func BenchmarkAuthorizeGranted(b *testing.B) {
	s, tok := benchService(b)
	ac, ok := s.Authenticate(tok)
	if !ok {
		b.Fatal("authenticate failed")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !s.Authorize(ac, "iam.user.read", "127.0.0.1") {
			b.Fatal("authorize denied")
		}
	}
}

func BenchmarkAuthenticate(b *testing.B) {
	s, tok := benchService(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := s.Authenticate(tok); !ok {
			b.Fatal("authenticate failed")
		}
	}
}

// BenchmarkLogin includes the full password-hash verification. The hash
// iteration count is a security parameter and must not be reduced.
func BenchmarkLogin(b *testing.B) {
	s, _ := benchService(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.Login("admin", "admin12345"); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkAuthenticateParallel shows how session validation scales when
// logins (which used to hold the service mutex across password hashing)
// run concurrently; run with -cpu to see contention.
func BenchmarkAuthenticateParallel(b *testing.B) {
	s, tok := benchService(b)
	ac := authctx.Context{UserID: "u-admin", TenantID: "t1"}
	_ = ac
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, ok := s.Authenticate(tok); !ok {
				b.Fatal("authenticate failed")
			}
		}
	})
}
