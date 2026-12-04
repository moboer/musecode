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

// hashIterations is a security parameter (work factor). It must not be
// reduced for performance; the loop below is allocation-free instead.
const hashIterations = 10000

func hashWithSalt(password, salt string) string {
	// Same algorithm as before (iterated SHA-256 over salt:password, then
	// over the previous digest), but ping-ponging between two stack arrays
	// via a reused hasher: the previous implementation allocated a fresh
	// heap slice on every one of the 10000 iterations (~320 KB per hash).
	h := sha256.New()
	h.Write([]byte(salt + ":" + password))
	var a, b [sha256.Size]byte
	h.Sum(a[:0])
	for i := 1; i < hashIterations; i++ {
		h.Reset()
		h.Write(a[:])
		h.Sum(b[:0])
		a, b = b, a
	}
	return hex.EncodeToString(a[:])
}

func VerifyPassword(password, salt, want string) bool {
	got := hashWithSalt(password, salt)
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// DummyVerify burns the same hashing work as VerifyPassword against a
// fixed dummy credential. Login paths for UNKNOWN users must call it so
// response timing does not reveal whether an account exists.
func DummyVerify(password string) {
	_ = hashWithSalt(password, "00000000000000000000000000000000")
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
// The signature is verified BEFORE the nonce is recorded: previously a
// request with a bad signature still burned the nonce, letting anyone
// DoS a legitimate client by pre-using its nonce. Entries older than
// the window are pruned on every call — a replay after that is rejected
// by the timestamp check anyway — so the store cannot grow without
// bound (previously it never shrank).
func Verify(store *NonceStore, secret string, ts int64, nonce, sig string, body []byte, now time.Time) error {
	diff := now.Unix() - ts
	if diff < 0 {
		diff = -diff
	}
	if diff > 300 {
		return ErrTimestampWindow
	}
	want := Sign(secret, ts, nonce, body)
	if subtle.ConstantTimeCompare([]byte(want), []byte(sig)) != 1 {
		return ErrBadSignature
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	for n, seenAt := range store.seen {
		if now.Sub(seenAt) > 300*time.Second {
			delete(store.seen, n)
		}
	}
	if _, dup := store.seen[nonce]; dup {
		return ErrNonceReplay
	}
	store.seen[nonce] = now
	return nil
}
