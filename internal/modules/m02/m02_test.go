package m02_test

import (
	"errors"
	"testing"
	"time"

	"system-base/internal/audit"
	"system-base/internal/authctx"
	"system-base/internal/modules/m02"
)

func setup() (*m02.Service, *audit.MemoryStore) {
	a := audit.NewMemoryStore()
	s := m02.New(a)
	s.CreateTenant("t1", "One")
	s.CreateTenant("t2", "Two")
	s.CreateOrg(m02.Org{ID: "root", TenantID: "t1", Name: "Root"})
	s.CreateOrg(m02.Org{ID: "eng", TenantID: "t1", ParentID: "root", Name: "Eng"})
	s.CreateUser(m02.User{ID: "admin1", TenantID: "t1", DeptID: "root", Username: "admin", Scope: authctx.ScopeAll}, "adminpass1")
	s.CreateUser(m02.User{ID: "u1", TenantID: "t1", DeptID: "eng", Username: "alice"}, "alicepass1")
	return s, a
}

// AC-1: unregistered action denied for everyone incl. admin + exactly 1 audit record.
func TestM02_AC1_UnregisteredActionDeniedForAdminWithOneAudit(t *testing.T) {
	s, a := setup()
	ac := authctx.Context{UserID: "admin1", TenantID: "t1", DeptID: "root", Scope: authctx.ScopeAll}
	before := a.Count("authz.denied")
	if s.Authorize(ac, "totally.unregistered.action", "127.0.0.1") {
		t.Fatal("unregistered action must be denied even for admin")
	}
	if got := a.Count("authz.denied") - before; got != 1 {
		t.Fatalf("audit records written = %d, want exactly 1", got)
	}
	// Registered + granted works and writes no denial.
	s.RegisterAction("iam.user.read")
	s.Grant("admin1", "iam.user.read")
	if !s.Authorize(ac, "iam.user.read", "127.0.0.1") {
		t.Fatal("registered+granted action should be allowed")
	}
}

// AC-2: tenant A user passes tenant B data ID -> filtered by token tenant, not found, zero leak.
func TestM02_AC2_CrossTenantRecordNotFound(t *testing.T) {
	s, _ := setup()
	s.PutRecord(m02.Record{ID: "rec-b", TenantID: "t2", OwnerID: "someone", Value: "secret-of-t2"})
	tok, err := s.Login("alice", "alicepass1")
	if err != nil {
		t.Fatal(err)
	}
	ac, ok := s.Authenticate(tok)
	if !ok || ac.TenantID != "t1" {
		t.Fatalf("auth ctx = %+v ok=%v", ac, ok)
	}
	if rec, found := s.GetRecord(ac, "rec-b"); found || rec != nil {
		t.Fatalf("cross-tenant leak: %+v found=%v", rec, found)
	}
	for _, r := range s.ListRecords(ac) {
		if r.TenantID != "t1" {
			t.Fatalf("list leaked tenant %s record", r.TenantID)
		}
	}
}

func TestM02_LoginLockoutAfter5Failures(t *testing.T) {
	s, _ := setup()
	for i := 0; i < m02.MaxLoginFailures; i++ {
		_, err := s.Login("alice", "wrong")
		if !errors.Is(err, m02.ErrInvalidCredentials) {
			t.Fatalf("attempt %d err = %v", i, err)
		}
	}
	if _, err := s.Login("alice", "alicepass1"); !errors.Is(err, m02.ErrLocked) {
		t.Fatalf("after 5 failures even correct password must be locked, err = %v", err)
	}
	// After lock duration (simulated clock), login works again.
	base := time.Now()
	s.Now = func() time.Time { return base.Add(m02.LockDuration + time.Minute) }
	if _, err := s.Login("alice", "alicepass1"); err != nil {
		t.Fatalf("after lock expiry login should succeed: %v", err)
	}
}

func TestM02_LoginErrorIdenticalForUnknownUserAndWrongPassword(t *testing.T) {
	s, _ := setup()
	_, errUnknown := s.Login("no-such-user", "whatever")
	_, errWrong := s.Login("alice", "wrongpass")
	if errUnknown == nil || errWrong == nil {
		t.Fatal("both must fail")
	}
	if errUnknown.Error() != errWrong.Error() {
		t.Fatalf("messages differ: %q vs %q", errUnknown.Error(), errWrong.Error())
	}
}

func TestM02_PasswordChangeInvalidatesAllSessions(t *testing.T) {
	s, _ := setup()
	tok1, _ := s.Login("alice", "alicepass1")
	tok2, _ := s.Login("alice", "alicepass1")
	if err := s.ChangePassword("u1", "newpass123"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Authenticate(tok1); ok {
		t.Fatal("session 1 must be invalidated")
	}
	if _, ok := s.Authenticate(tok2); ok {
		t.Fatal("session 2 must be invalidated")
	}
	if _, err := s.Login("alice", "newpass123"); err != nil {
		t.Fatalf("login with new password: %v", err)
	}
}

func TestM02_TenantDisableInvalidatesAllItsSessions(t *testing.T) {
	s, _ := setup()
	tok, err := s.Login("alice", "alicepass1")
	if err != nil {
		t.Fatal(err)
	}
	s.DisableTenant("t1")
	if _, ok := s.Authenticate(tok); ok {
		t.Fatal("session must be invalidated when tenant disabled")
	}
	if _, err := s.Login("alice", "alicepass1"); err == nil {
		t.Fatal("login into disabled tenant must fail")
	}
}

func TestM02_OrgDeleteForbiddenWithMembers(t *testing.T) {
	s, _ := setup()
	if err := s.DeleteOrg("eng"); !errors.Is(err, m02.ErrOrgNotEmpty) {
		t.Fatalf("delete org with members: err = %v", err)
	}
	org, _ := s.Org("eng")
	if org.Ancestors != "/root/" {
		t.Fatalf("ancestors = %q, want /root/", org.Ancestors)
	}
}

func TestM02_DataScopeSelfFiltering(t *testing.T) {
	s, _ := setup()
	s.PutRecord(m02.Record{ID: "r1", TenantID: "t1", OwnerID: "u1", DeptID: "eng"})
	s.PutRecord(m02.Record{ID: "r2", TenantID: "t1", OwnerID: "admin1", DeptID: "root"})
	ac := authctx.Context{UserID: "u1", TenantID: "t1", DeptID: "eng", Scope: authctx.ScopeSelf}
	recs := s.ListRecords(ac)
	if len(recs) != 1 || recs[0].ID != "r1" {
		t.Fatalf("self scope records = %+v", recs)
	}
	ac.Scope = authctx.ScopeAll
	if len(s.ListRecords(ac)) != 2 {
		t.Fatal("all scope should see both tenant records")
	}
}
