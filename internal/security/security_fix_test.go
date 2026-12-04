package security_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"system-base/internal/security"
)

// legacyHash is the pre-optimization implementation (heap slice per
// iteration). The optimized hashWithSalt must produce IDENTICAL digests:
// stored password hashes in PostgreSQL depend on it.
func legacyHash(password, salt string) string {
	h := []byte(salt + ":" + password)
	for i := 0; i < 10000; i++ {
		sum := sha256.Sum256(h)
		h = sum[:]
	}
	return hex.EncodeToString(h)
}

func TestHash_MatchesLegacyAlgorithm(t *testing.T) {
	for _, pw := range []string{"admin12345", "x", "a much longer password with spaces and ünicode"} {
		want := legacyHash(pw, "0123456789abcdef0123456789abcdef")
		if !security.VerifyPassword(pw, "0123456789abcdef0123456789abcdef", want) {
			t.Fatalf("optimized hash does not match legacy hash for %q", pw)
		}
		if security.VerifyPassword(pw+"wrong", "0123456789abcdef0123456789abcdef", want) {
			t.Fatalf("wrong password verified for %q", pw)
		}
	}
}

func TestVerify_BadSignatureDoesNotBurnNonce(t *testing.T) {
	store := security.NewNonceStore()
	now := time.Unix(1_700_000_000, 0)
	ts := now.Unix()
	body := []byte(`{"a":1}`)
	good := security.Sign("s3cr3t", ts, "n-1", body)
	if err := security.Verify(store, "s3cr3t", ts, "n-1", "deadbeef", body, now); !errors.Is(err, security.ErrBadSignature) {
		t.Fatalf("bad sig err = %v", err)
	}
	// Same nonce, now with the correct signature: must succeed (the
	// failed attempt must not have consumed the nonce).
	if err := security.Verify(store, "s3cr3t", ts, "n-1", good, body, now); err != nil {
		t.Fatalf("valid retry after bad sig: %v", err)
	}
	// And a true replay of the accepted request is still rejected.
	if err := security.Verify(store, "s3cr3t", ts, "n-1", good, body, now); !errors.Is(err, security.ErrNonceReplay) {
		t.Fatalf("replay err = %v", err)
	}
}

func TestVerify_NonceStorePrunesAfterWindow(t *testing.T) {
	store := security.NewNonceStore()
	t0 := time.Unix(1_700_000_000, 0)
	body := []byte("x")
	sig0 := security.Sign("k", t0.Unix(), "n-9", body)
	if err := security.Verify(store, "k", t0.Unix(), "n-9", sig0, body, t0); err != nil {
		t.Fatal(err)
	}
	// 301s later the same nonce arrives with a FRESH timestamp: the old
	// entry must have been pruned (a replay of the old request itself
	// would fail the timestamp window regardless), so this is accepted.
	// Before the fix the store never shrank and this was ErrNonceReplay
	// forever — an unbounded-growth bug.
	t1 := t0.Add(301 * time.Second)
	sig1 := security.Sign("k", t1.Unix(), "n-9", body)
	if err := security.Verify(store, "k", t1.Unix(), "n-9", sig1, body, t1); err != nil {
		t.Fatalf("nonce after window: %v", err)
	}
}
