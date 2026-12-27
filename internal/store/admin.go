package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
)

// AdminSession is an owner browser session. The raw cookie value is not stored.
type AdminSession struct {
	ID        string
	CSRF      string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// CreateAdminSession stores a hashed session cookie and a CSRF token.
// The raw cookie value is returned once.
func (s *Store) CreateAdminSession(ttl time.Duration) (raw string, sess AdminSession, err error) {
	return createAdminSession(s.db, ttl)
}

type sessionWriter interface {
	Exec(string, ...any) (sql.Result, error)
}

func createAdminSession(db sessionWriter, ttl time.Duration) (raw string, sess AdminSession, err error) {
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	raw, sum, err := auth.NewSecret("adm_")
	if err != nil {
		return "", AdminSession{}, err
	}
	csrf, _, err := auth.NewSecret("csrf_")
	if err != nil {
		return "", AdminSession{}, err
	}
	sess = AdminSession{
		ID:        NewID("ads_"),
		CSRF:      csrf,
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(ttl),
	}
	_, err = db.Exec(
		`INSERT INTO admin_sessions (id, token_hash, csrf, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		sess.ID, sum, sess.CSRF, sess.CreatedAt.UnixMilli(), sess.ExpiresAt.UnixMilli(),
	)
	if err != nil {
		return "", AdminSession{}, err
	}
	return raw, sess, nil
}

// AdminSessionByToken loads a session that has not expired.
func (s *Store) AdminSessionByToken(raw string) (AdminSession, error) {
	if raw == "" {
		return AdminSession{}, ErrUnauthorized
	}
	sum := auth.HashSecret(raw)
	var sess AdminSession
	var hash []byte
	var created, expires int64
	err := s.db.QueryRow(
		`SELECT id, token_hash, csrf, created_at, expires_at FROM admin_sessions WHERE token_hash = ?`, sum,
	).Scan(&sess.ID, &hash, &sess.CSRF, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		auth.SecretEqual(sum, dummyHash)
		return AdminSession{}, ErrUnauthorized
	}
	if err != nil {
		return AdminSession{}, err
	}
	if !auth.SecretEqual(hash, sum) {
		return AdminSession{}, ErrUnauthorized
	}
	sess.CreatedAt = time.UnixMilli(created)
	sess.ExpiresAt = time.UnixMilli(expires)
	if time.Now().After(sess.ExpiresAt) {
		_, _ = s.db.Exec(`DELETE FROM admin_sessions WHERE id = ?`, sess.ID)
		return AdminSession{}, ErrUnauthorized
	}
	return sess, nil
}

// DeleteAdminSession removes one session.
func (s *Store) DeleteAdminSession(id string) error {
	_, err := s.db.Exec(`DELETE FROM admin_sessions WHERE id = ?`, id)
	return err
}

// SetMachinePaused pauses or resumes a machine that has not been revoked.
func (s *Store) SetMachinePaused(name string, paused bool) error {
	var pausedAt any
	if paused {
		pausedAt = nowMS()
	}
	res, err := s.db.Exec(
		`UPDATE machines SET paused_at = ? WHERE name = ? AND revoked_at IS NULL`,
		pausedAt, name,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RenameMachine changes a machine name and the rows that point at it.
func (s *Store) RenameMachine(oldName, newName string) error {
	if !ValidName(newName) {
		return ErrBadName
	}
	if oldName == newName {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM machines WHERE name = ?`, oldName).Scan(&found); err != nil {
		return err
	}
	if found == 0 {
		return ErrNotFound
	}
	var taken int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM machines WHERE name = ?`, newName).Scan(&taken); err != nil {
		return err
	}
	if taken > 0 {
		return ErrExists
	}
	if _, err := tx.Exec(`UPDATE machines SET name = ? WHERE name = ?`, newName, oldName); err != nil {
		return err
	}
	for _, stmt := range []string{
		`UPDATE jobs SET machine_name = ? WHERE machine_name = ?`,
		`UPDATE sessions SET machine_name = ? WHERE machine_name = ?`,
		`UPDATE audit_events SET machine = ? WHERE machine = ?`,
		`UPDATE pairing_codes SET machine_name = ? WHERE machine_name = ?`,
	} {
		if _, err := tx.Exec(stmt, newName, oldName); err != nil {
			return err
		}
	}
	if err := rewriteMachineRefs(tx, "tokens", oldName, newName); err != nil {
		return err
	}
	if err := rewriteMachineRefs(tx, "oauth_codes", oldName, newName); err != nil {
		return err
	}
	if err := rewriteMachineRefs(tx, "oauth_refresh", oldName, newName); err != nil {
		return err
	}
	return tx.Commit()
}

func rewriteMachineRefs(tx *sql.Tx, table, oldName, newName string) error {
	rows, err := tx.Query(`SELECT id, machines, capabilities FROM ` + table)
	if err != nil {
		return err
	}
	defer rows.Close()
	type change struct {
		id, machines, caps string
	}
	var changes []change
	for rows.Next() {
		var id, machines, caps string
		if err := rows.Scan(&id, &machines, &caps); err != nil {
			return err
		}
		nextMachines, machinesChanged, err := rewriteNameList(machines, oldName, newName)
		if err != nil {
			return err
		}
		nextCaps, capsChanged, err := rewriteCaps(caps, oldName, newName)
		if err != nil {
			return err
		}
		if machinesChanged || capsChanged {
			changes = append(changes, change{id: id, machines: nextMachines, caps: nextCaps})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, c := range changes {
		if _, err := tx.Exec(`UPDATE `+table+` SET machines = ?, capabilities = ? WHERE id = ?`, c.machines, c.caps, c.id); err != nil {
			return err
		}
	}
	return nil
}

func rewriteNameList(raw, oldName, newName string) (string, bool, error) {
	if raw == "" {
		return raw, false, nil
	}
	var names []string
	if err := json.Unmarshal([]byte(raw), &names); err != nil {
		return raw, false, err
	}
	changed := false
	for i, name := range names {
		if name == oldName {
			names[i] = newName
			changed = true
		}
	}
	if !changed {
		return raw, false, nil
	}
	body, err := json.Marshal(names)
	if err != nil {
		return raw, false, err
	}
	return string(body), true, nil
}

func rewriteCaps(raw, oldName, newName string) (string, bool, error) {
	if raw == "" {
		return raw, false, nil
	}
	var caps map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &caps); err != nil {
		return raw, false, err
	}
	value, ok := caps[oldName]
	if !ok {
		return raw, false, nil
	}
	caps[newName] = value
	delete(caps, oldName)
	body, err := json.Marshal(caps)
	if err != nil {
		return raw, false, err
	}
	return string(body), true, nil
}
