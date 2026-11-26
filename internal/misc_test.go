package internal_test

import (
	"crypto/ed25519"
	"strings"
	"testing"

	"system-base/internal/audit"
	"system-base/internal/contract"
	"system-base/internal/dialect"
	"system-base/internal/license"
)

func TestContract_RenderLocales(t *testing.T) {
	if got := contract.Render(1001, "en-US", nil); got != "invalid username or password" {
		t.Fatalf("en render = %q", got)
	}
	if got := contract.Render(1001, "zh-CN", nil); !strings.Contains(got, "密码") {
		t.Fatalf("zh render = %q", got)
	}
	if got := contract.Render(1005, "en-US", map[string]any{"affected": "demo-b"}); !strings.Contains(got, "demo-b") {
		t.Fatalf("param render = %q", got)
	}
}

func TestDialect_Postgres(t *testing.T) {
	d := dialect.Postgres{}
	if got := d.Paginate(2, 20); got != "LIMIT 20 OFFSET 20" {
		t.Fatalf("paginate = %q", got)
	}
	up := d.Upsert("users", []string{"id", "name"}, "id")
	if !strings.Contains(up, "ON CONFLICT (id) DO UPDATE SET") {
		t.Fatalf("upsert = %q", up)
	}
}

func TestLicense_Ed25519(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	payload := []byte("license:tenant=t1;modules=m01,m02")
	sig := ed25519.Sign(priv, payload)
	if err := (license.Ed25519Verifier{PublicKey: pub, License: payload, Signature: sig}).Verify(); err != nil {
		t.Fatal(err)
	}
	if err := (license.Ed25519Verifier{PublicKey: pub, License: payload, Signature: sig[:32]}).Verify(); err == nil {
		t.Fatal("truncated signature must fail")
	}
}

func TestAudit_AppendOnlyAndRedaction(t *testing.T) {
	s := audit.NewMemoryStore()
	r := s.Append(audit.Record{Actor: "a", Action: "x", After: map[string]any{"password": "p@ss", "note": "ok"}})
	if r.After["password"] != "***" || r.After["note"] != "ok" {
		t.Fatalf("redaction = %v", r.After)
	}
	if s.Count("x") != 1 || len(s.List()) != 1 {
		t.Fatal("append/list broken")
	}
}
