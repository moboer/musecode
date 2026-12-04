package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// PGStore is the PostgreSQL-backed audit Store (M06). It is append-only
// exactly like MemoryStore: this type deliberately has NO update or
// delete method, for any role. before/after payloads go through the same
// secret redaction as the memory store before they hit the database.
type PGStore struct {
	DB *sql.DB
}

func NewPGStore(db *sql.DB) *PGStore { return &PGStore{DB: db} }

func (s *PGStore) Append(r Record) Record {
	if r.At.IsZero() {
		r.At = time.Now()
	}
	r.Before = redact(r.Before)
	r.After = redact(r.After)
	before, _ := json.Marshal(r.Before)
	after, _ := json.Marshal(r.After)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := s.DB.QueryRowContext(ctx,
		`INSERT INTO audit_records (actor, tenant_id, action, target, before_data, after_data, ip, at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
		r.Actor, r.TenantID, r.Action, r.Target,
		jsonOrNil(before, r.Before), jsonOrNil(after, r.After), r.IP, r.At,
	).Scan(&r.ID)
	if err != nil {
		// The Store interface cannot return errors (same constraint as
		// MemoryStore); surface the failure as ID 0 and keep the record.
		r.ID = 0
	}
	return r
}

// jsonOrNil keeps SQL NULL for absent payloads instead of the bytes "null".
func jsonOrNil(b []byte, m map[string]any) any {
	if m == nil {
		return nil
	}
	return b
}

func (s *PGStore) List() []Record {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, actor, tenant_id, action, target, before_data, after_data, ip, at
		 FROM audit_records ORDER BY id`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Record
	for rows.Next() {
		var r Record
		var before, after []byte
		if err := rows.Scan(&r.ID, &r.Actor, &r.TenantID, &r.Action, &r.Target, &before, &after, &r.IP, &r.At); err != nil {
			continue
		}
		if before != nil {
			_ = json.Unmarshal(before, &r.Before)
		}
		if after != nil {
			_ = json.Unmarshal(after, &r.After)
		}
		out = append(out, r)
	}
	return out
}

func (s *PGStore) Count(action string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var n int
	if err := s.DB.QueryRowContext(ctx,
		`SELECT count(*) FROM audit_records WHERE action = $1`, action).Scan(&n); err != nil {
		return 0
	}
	return n
}
