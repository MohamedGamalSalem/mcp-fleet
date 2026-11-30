package store

import (
	"time"
)

// AuditEvent is one tool call. Args and Error are already redacted.
// The raw bearer token is not stored.
type AuditEvent struct {
	ID        int64
	CreatedAt time.Time
	TokenName string
	Machine   string
	Tool      string
	Args      string
	OK        bool
	Error     string
}

// AuditFilter selects audit rows. Empty Tool and Machine match every row.
// Limit defaults to 50 and is capped at 500.
type AuditFilter struct {
	Tool    string
	Machine string
	Limit   int
}

// AddAudit appends one tool-call record.
func (s *Store) AddAudit(ev AuditEvent) error {
	when := ev.CreatedAt
	if when.IsZero() {
		when = time.Now()
	}
	ok := 0
	if ev.OK {
		ok = 1
	}
	_, err := s.db.Exec(`
		INSERT INTO audit_events (created_at, token_name, machine, tool, args, ok, error)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		when.UnixMilli(), ev.TokenName, ev.Machine, ev.Tool, ev.Args, ok, ev.Error)
	return err
}

// ListAudit returns newest events first.
func (s *Store) ListAudit(f AuditFilter) ([]AuditEvent, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := s.db.Query(`
		SELECT id, created_at, token_name, machine, tool, args, ok, error
		FROM audit_events
		WHERE (? = '' OR tool = ?) AND (? = '' OR machine = ?)
		ORDER BY id DESC
		LIMIT ?`, f.Tool, f.Tool, f.Machine, f.Machine, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEvent
	for rows.Next() {
		var ev AuditEvent
		var ms int64
		var ok int
		if err := rows.Scan(&ev.ID, &ms, &ev.TokenName, &ev.Machine, &ev.Tool, &ev.Args, &ok, &ev.Error); err != nil {
			return nil, err
		}
		ev.CreatedAt = time.UnixMilli(ms)
		ev.OK = ok != 0
		out = append(out, ev)
	}
	return out, rows.Err()
}
