// Package audit is M06: append-only audit log. There is deliberately NO
// update or delete method on the Store interface, for any role.
package audit

import (
	"sync"
	"time"
)

type Record struct {
	ID        int64          `json:"id"`
	Actor     string         `json:"actor"`
	TenantID  string         `json:"tenant_id"`
	Action    string         `json:"action"`
	Target    string         `json:"target"`
	Before    map[string]any `json:"before,omitempty"`
	After     map[string]any `json:"after,omitempty"`
	IP        string         `json:"ip"`
	At        time.Time      `json:"at"`
	Retention string         `json:"-"`
}

// RetentionDays is frozen config: audit 1095d, runtime logs 30d.
const RetentionDays = 1095
const RuntimeLogRetentionDays = 30

type Store interface {
	Append(r Record) Record
	List() []Record
	Count(action string) int
}

type MemoryStore struct {
	mu      sync.Mutex
	records []Record
	nextID  int64
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{nextID: 1} }

func redact(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		lk := k
		// local secret check to avoid an import cycle with kernel
		secret := false
		for _, s := range []string{"password", "token", "secret"} {
			if containsFold(lk, s) {
				secret = true
			}
		}
		if secret {
			out[k] = "***"
		} else {
			out[k] = v
		}
	}
	return out
}

func containsFold(s, sub string) bool {
	ls, lsub := []rune(s), []rune(sub)
	_ = ls
	// simple case-insensitive contains
	toLower := func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 32
		}
		return r
	}
	runes := []rune(s)
	subr := []rune(sub)
	_ = lsub
	for i := 0; i+len(subr) <= len(runes); i++ {
		ok := true
		for j := range subr {
			if toLower(runes[i+j]) != toLower(subr[j]) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func (s *MemoryStore) Append(r Record) Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.ID = s.nextID
	s.nextID++
	if r.At.IsZero() {
		r.At = time.Now()
	}
	r.Before = redact(r.Before)
	r.After = redact(r.After)
	s.records = append(s.records, r)
	return r
}

func (s *MemoryStore) List() []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Record(nil), s.records...)
}

func (s *MemoryStore) Count(action string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.records {
		if r.Action == action {
			n++
		}
	}
	return n
}
