package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const passkeySchema = `CREATE TABLE IF NOT EXISTS admin_passkeys (
 id TEXT PRIMARY KEY,
 origin TEXT NOT NULL,
 name TEXT NOT NULL,
 handle BLOB NOT NULL,
 credential_id BLOB NOT NULL,
 credential BLOB NOT NULL,
 created_at INTEGER NOT NULL,
 last_used_at INTEGER,
 UNIQUE(origin, credential_id)
);
CREATE TABLE IF NOT EXISTS admin_passkey_sessions (
 session_id TEXT PRIMARY KEY REFERENCES admin_sessions(id) ON DELETE CASCADE,
 key_id TEXT NOT NULL REFERENCES admin_passkeys(id) ON DELETE CASCADE
)`

const (
	MaxPasskeys = 12
	freshWindow = 10 * time.Minute
)

// Passkey contains a public WebAuthn credential record. Its signing key never
// leaves the authenticator. ID is a separate identifier for the management UI.
type Passkey struct {
	ID, Name                   string
	Handle, CredentialID, Data []byte
	CreatedAt, LastUsed        time.Time
}

func (sess AdminSession) Fresh() bool {
	return sess.CreatedAt.After(time.Now().Add(-freshWindow)) && time.Now().Before(sess.ExpiresAt)
}

func ValidPasskeyName(name string) bool {
	return strings.TrimSpace(name) != "" && utf8.ValidString(name) && utf8.RuneCountInString(name) <= 48 &&
		strings.IndexFunc(name, unicode.IsControl) == -1
}

// Check again inside the mutation transaction. A browser prompt can outlive
// an owner session or another browser may have just signed out every session.
func freshOwner(tx *sql.Tx, id string) error {
	var ok int
	err := tx.QueryRow(`SELECT 1 FROM admin_sessions WHERE id=? AND created_at>? AND expires_at>?`,
		id, time.Now().Add(-freshWindow).UnixMilli(), nowMS()).Scan(&ok)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUnauthorized
	}
	return err
}

func (s *Store) Passkeys(origin string) ([]Passkey, error) {
	rows, err := s.db.Query(`SELECT id,name,handle,credential_id,credential,created_at,COALESCE(last_used_at,0)
 FROM admin_passkeys WHERE origin=? ORDER BY created_at,id`, origin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []Passkey
	for rows.Next() {
		var k Passkey
		var created, used int64
		if err = rows.Scan(&k.ID, &k.Name, &k.Handle, &k.CredentialID, &k.Data, &created, &used); err != nil {
			return nil, err
		}
		k.CreatedAt = time.UnixMilli(created)
		if used != 0 {
			k.LastUsed = time.UnixMilli(used)
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func (s *Store) HasPasskey(origin string) (bool, error) {
	var ok bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM admin_passkeys WHERE origin=?)", origin).Scan(&ok)
	return ok, err
}

func (s *Store) AddPasskey(origin, sessionID string, k Passkey) error {
	if !ValidPasskeyName(k.Name) {
		return ErrBadName
	}
	if origin == "" || len(k.Handle) == 0 || len(k.CredentialID) == 0 || len(k.Data) == 0 {
		return ErrUnauthorized
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = freshOwner(tx, sessionID); err != nil {
		return err
	}
	res, err := tx.Exec(`INSERT INTO admin_passkeys(id,origin,name,handle,credential_id,credential,created_at)
 SELECT ?,?,?,?,?,?,? WHERE (SELECT COUNT(*) FROM admin_passkeys WHERE origin=?) < ?
 ON CONFLICT(origin,credential_id) DO NOTHING`,
		NewID("key_"), origin, strings.TrimSpace(k.Name), k.Handle, k.CredentialID, k.Data, nowMS(), origin, MaxPasskeys)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrExists
	}
	return tx.Commit()
}

// PasskeySession issues the normal 12-hour owner session only if the exact
// record we verified is still active. Never resurrect a key removed in flight.
func (s *Store) PasskeySession(origin string, k Passkey, updated []byte) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if err = updatePasskey(tx, origin, k, updated); err != nil {
		return "", err
	}
	raw, session, err := createAdminSession(tx, 12*time.Hour)
	if err == nil {
		_, err = tx.Exec("INSERT INTO admin_passkey_sessions (session_id,key_id) VALUES (?,?)", session.ID, k.ID)
	}
	if err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return raw, nil
}

func updatePasskey(tx *sql.Tx, origin string, k Passkey, updated []byte) error {
	res, err := tx.Exec(`UPDATE admin_passkeys SET credential=?,last_used_at=?
 WHERE id=? AND origin=? AND credential=?`, updated, nowMS(), k.ID, origin, k.Data)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrUnauthorized
	}
	return nil
}

const passkeyOwnerQuery = `SELECT EXISTS(SELECT 1 FROM admin_passkey_sessions p
 JOIN admin_sessions s ON s.id=p.session_id
 JOIN admin_passkeys k ON k.id=p.key_id
 WHERE s.id=? AND k.origin=? AND s.expires_at>?)`

// PasskeyOwner excludes code logins and sessions created by older relays.
func (s *Store) PasskeyOwner(origin, sessionID string) bool {
	var ok bool
	return s.db.QueryRow(passkeyOwnerQuery, sessionID, origin, nowMS()).Scan(&ok) == nil && ok
}

// StepUpPasskey consumes the verified assertion without issuing or extending a
// sign-in cookie. Recheck login and key together after the browser prompt.
func (s *Store) StepUpPasskey(origin, sessionID string, k Passkey, updated []byte) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var ok bool
	if err = tx.QueryRow(passkeyOwnerQuery, sessionID, origin, nowMS()).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrUnauthorized
	}
	if err = updatePasskey(tx, origin, k, updated); err != nil {
		return err
	}
	return tx.Commit()
}

// Removing a lost passkey also signs out all owner browsers. Machine
// enrollment, token grants and OAuth clients are independent of this table.
func (s *Store) RemovePasskey(origin, sessionID, id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = freshOwner(tx, sessionID); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM admin_passkeys WHERE id=? AND origin=?`, id, origin)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrNotFound
	}
	if _, err = tx.Exec("DELETE FROM admin_sessions"); err != nil {
		return err
	}
	return tx.Commit()
}
