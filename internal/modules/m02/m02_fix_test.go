package m02_test

import (
	"errors"
	"sync"
	"testing"

	"system-base/internal/audit"
	"system-base/internal/authctx"
	"system-base/internal/modules/m02"
)

func fixSetup(t *testing.T) *m02.Service {
	t.Helper()
	s := m02.New(audit.NewMemoryStore())
	s.CreateTenant("t1", "Tenant One")
	s.CreateUser(m02.User{ID: "u-admin", TenantID: "t1", DeptID: "root", Username: "admin"}, "admin12345")
	return s
}

// Regression: lockout accounting must be keyed by the NORMALIZED
// username. Before the fix, "ADMIN" / " admin " had separate counters
// (and separate byName keys), so case/whitespace variants sidestepped
// the 5-failure lock.
func TestLogin_CaseVariantsShareLockout(t *testing.T) {
	s := fixSetup(t)
	for i := 0; i < 4; i++ {
		if _, err := s.Login("admin", "wrong"); !errors.Is(err, m02.ErrInvalidCredentials) {
			t.Fatalf("attempt %d err = %v", i, err)
		}
	}
	// 5th failure, disguised by case and spaces: must trip the lock.
	if _, err := s.Login(" ADMIN ", "wrong"); !errors.Is(err, m02.ErrInvalidCredentials) {
		t.Fatalf("5th attempt err = %v", err)
	}
	if _, err := s.Login("admin", "admin12345"); !errors.Is(err, m02.ErrLocked) {
		t.Fatalf("expected ErrLocked after variant attempts, got %v", err)
	}
}

func TestLogin_CaseInsensitiveSuccess(t *testing.T) {
	s := fixSetup(t)
	if _, err := s.Login(" Admin ", "admin12345"); err != nil {
		t.Fatalf("login with case/space variant should succeed: %v", err)
	}
}

// Regression: GetRecord must return a copy. Before the fix it returned
// the live *Record, letting callers mutate stored tenant data.
func TestGetRecord_ReturnsCopy(t *testing.T) {
	s := fixSetup(t)
	s.PutRecord(m02.Record{ID: "r1", TenantID: "t1", OwnerID: "u-admin", Value: "original"})
	ac := authctx.Context{UserID: "u-admin", TenantID: "t1", Scope: authctx.ScopeAll}
	rec, ok := s.GetRecord(ac, "r1")
	if !ok {
		t.Fatal("record not found")
	}
	rec.Value = "tampered"
	again, _ := s.GetRecord(ac, "r1")
	if again.Value != "original" {
		t.Fatalf("stored record mutated through returned pointer: %q", again.Value)
	}
}

// Race fodder for -race runs: concurrent logins (hashing now happens
// outside the service lock), session checks and authorizations.
func TestService_ConcurrentUse(t *testing.T) {
	s := fixSetup(t)
	s.RegisterAction("iam.user.read")
	s.Grant("u-admin", "iam.user.read")
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				tok, err := s.Login("admin", "admin12345")
				if err != nil {
					t.Error(err)
					return
				}
				ac, ok := s.Authenticate(tok)
				if !ok {
					t.Error("authenticate failed")
					return
				}
				if !s.Authorize(ac, "iam.user.read", "127.0.0.1") {
					t.Error("authorize failed")
					return
				}
			}
		}()
	}
	wg.Wait()
}
