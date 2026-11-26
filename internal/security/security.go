// Package security holds password hashing (stdlib iterated SHA-256 with
// per-user salt — phase-1 choice, see README) and AD-05(a) AppKey +
// HMAC-SHA256 request signing with timestamp window + nonce replay guard.
package security

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

func HashPassword(password string) (hash, salt string) {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	salt = hex.EncodeToString(b)
	return hashWithSalt(password, salt), salt
}

func hashWithSalt(password, salt string) string {
	h := []byte(salt + ":" + password)
	for i := 0; i < 10000; i++ {
		sum := sha256.Sum256(h)
		h = sum[:]
	}
	return hex.EncodeToString(h)
}

func VerifyPassword(password, salt, want string) bool {
	got := hashWithSalt(password, salt)
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func NewToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// --- HMAC signing (AD-05a) ---

// Sign returns hex HMAC-SHA256 over "timestamp\nnonce\nbody".
func Sign(secret string, ts int64, nonce string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d\n%s\n%s", ts, nonce, string(body))
	return hex.EncodeToString(mac.Sum(nil))
}

// NonceStore remembers seen nonces inside the timestamp window.
type NonceStore struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

func NewNonceStore() *NonceStore { return &NonceStore{seen: map[string]time.Time{}} }

var (
	ErrTimestampWindow = errors.New("timestamp outside ±5min window")
	ErrNonceReplay     = errors.New("nonce replay")
	ErrBadSignature    = errors.New("bad signature")
)

// Verify checks window (±5min), nonce uniqueness and the signature.
func Verify(store *NonceStore, secret string, ts int64, nonce, sig string, body []byte, now time.Time) error {
	diff := now.Unix() - ts
	if diff < 0 {
		diff = -diff
	}
	if diff > 300 {
		return ErrTimestampWindow
	}
	store.mu.Lock()
	if _, dup := store.seen[nonce]; dup {
		store.mu.Unlock()
		return ErrNonceReplay
	}
	store.seen[nonce] = now
	store.mu.Unlock()
	want := Sign(secret, ts, nonce, body)
	if subtle.ConstantTimeCompare([]byte(want), []byte(sig)) != 1 {
		return ErrBadSignature
	}
	return nil
}
