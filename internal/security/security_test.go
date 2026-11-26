package security_test

import (
	"errors"
	"testing"
	"time"

	"system-base/internal/security"
)

func TestSecurity_HMACVerifyWindowNonceAndSignature(t *testing.T) {
	store := security.NewNonceStore()
	now := time.Unix(1700000000, 0)
	body := []byte(`{"a":1}`)
	sig := security.Sign("s3cr3t-key", now.Unix(), "n1", body)
	if err := security.Verify(store, "s3cr3t-key", now.Unix(), "n1", sig, body, now); err != nil {
		t.Fatal(err)
	}
	// Replay of same nonce.
	if err := security.Verify(store, "s3cr3t-key", now.Unix(), "n1", sig, body, now); !errors.Is(err, security.ErrNonceReplay) {
		t.Fatalf("replay err = %v", err)
	}
	// Outside ±5min window.
	sig2 := security.Sign("s3cr3t-key", now.Unix()-3600, "n2", body)
	if err := security.Verify(store, "s3cr3t-key", now.Unix()-3600, "n2", sig2, body, now); !errors.Is(err, security.ErrTimestampWindow) {
		t.Fatalf("window err = %v", err)
	}
	// Bad signature.
	if err := security.Verify(store, "s3cr3t-key", now.Unix(), "n3", "deadbeef", body, now); !errors.Is(err, security.ErrBadSignature) {
		t.Fatalf("sig err = %v", err)
	}
}

func TestSecurity_PasswordHashVerify(t *testing.T) {
	h, salt := security.HashPassword("correct horse")
	if !security.VerifyPassword("correct horse", salt, h) {
		t.Fatal("correct password rejected")
	}
	if security.VerifyPassword("wrong", salt, h) {
		t.Fatal("wrong password accepted")
	}
}
