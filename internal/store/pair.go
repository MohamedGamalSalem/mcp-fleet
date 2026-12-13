package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
)

// PairingTTL is the lifetime of a device pairing code.
const PairingTTL = 10 * time.Minute

// Pairing is a pending or approved device enrollment. The device token is not stored.
type Pairing struct {
	ID         string
	Name       string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	ApprovedAt *time.Time
}

// CreatePairing stores a code hash and the device-token hash the agent already holds.
// An older unapproved code for the same name is replaced.
func (s *Store) CreatePairing(name, code, hostname, osName, arch string, credHash []byte, ttl time.Duration) error {
	if !ValidName(name) {
		return ErrBadName
	}
	if len(credHash) != 32 {
		return ErrBadName
	}
	if ttl == 0 {
		ttl = PairingTTL
	}
	sum := auth.HashSecret(auth.NormalizeCode(code))
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var revoked sql.NullInt64
	err = tx.QueryRow(`SELECT revoked_at FROM machines WHERE name = ?`, name).Scan(&revoked)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	default:
		if !revoked.Valid {
			return ErrExists
		}
	}
	if _, err := tx.Exec(`DELETE FROM pairing_codes WHERE machine_name = ? AND approved_at IS NULL`, name); err != nil {
		return err
	}
	now := time.Now()
	_, err = tx.Exec(
		`INSERT INTO pairing_codes (id, code_hash, machine_name, credential_hash, hostname, os, arch, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		NewID("pair_"), sum, name, credHash, hostname, osName, arch, now.UnixMilli(), now.Add(ttl).UnixMilli(),
	)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// PairingStatus reports pending, approved, or expired for a code the caller holds.
func (s *Store) PairingStatus(code string) (string, string, error) {
	p, _, err := s.pairing(code)
	if err != nil {
		return "", "", err
	}
	if p.ApprovedAt != nil {
		m, err := s.GetMachine(p.Name)
		if err != nil {
			return "", "", err
		}
		return "approved", m.ID, nil
	}
	if time.Now().After(p.ExpiresAt) {
		return "expired", "", nil
	}
	return "pending", "", nil
}

func (s *Store) pairing(code string) (Pairing, []byte, error) {
	sum := auth.HashSecret(auth.NormalizeCode(code))
	var p Pairing
	var hash []byte
	var cred []byte
	var created, expires int64
	var approved sql.NullInt64
	err := s.db.QueryRow(
		`SELECT id, code_hash, machine_name, credential_hash, created_at, expires_at, approved_at FROM pairing_codes WHERE code_hash = ?`,
		sum,
	).Scan(&p.ID, &hash, &p.Name, &cred, &created, &expires, &approved)
	if errors.Is(err, sql.ErrNoRows) {
		auth.SecretEqual(sum, dummyHash)
		return Pairing{}, nil, ErrUnauthorized
	}
	if err != nil {
		return Pairing{}, nil, err
	}
	if !auth.SecretEqual(hash, sum) {
		return Pairing{}, nil, ErrUnauthorized
	}
	p.CreatedAt = time.UnixMilli(created)
	p.ExpiresAt = time.UnixMilli(expires)
	p.ApprovedAt = timePtr(approved)
	return p, cred, nil
}

// ApprovePairing creates the machine from a pending code. The raw device token is not returned.
func (s *Store) ApprovePairing(code string) (string, error) {
	sum := auth.HashSecret(auth.NormalizeCode(code))
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var id, name, hostname, osName, arch string
	var codeHash, credHash []byte
	var expires int64
	var approved sql.NullInt64
	err = tx.QueryRow(
		`SELECT id, code_hash, machine_name, credential_hash, hostname, os, arch, expires_at, approved_at FROM pairing_codes WHERE code_hash = ?`,
		sum,
	).Scan(&id, &codeHash, &name, &credHash, &hostname, &osName, &arch, &expires, &approved)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrUnauthorized
	}
	if err != nil {
		return "", err
	}
	if !auth.SecretEqual(codeHash, sum) {
		return "", ErrUnauthorized
	}
	if approved.Valid {
		return "", ErrUsed
	}
	if time.Now().After(time.UnixMilli(expires)) {
		return "", ErrExpired
	}
	var machineID string
	var revoked sql.NullInt64
	err = tx.QueryRow(`SELECT id, revoked_at FROM machines WHERE name = ?`, name).Scan(&machineID, &revoked)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		machineID = NewID("mch_")
		_, err = tx.Exec(
			`INSERT INTO machines (id, name, hostname, os, arch, credential_hash, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			machineID, name, hostname, osName, arch, credHash, nowMS(),
		)
	case err != nil:
		return "", err
	default:
		if !revoked.Valid {
			return "", ErrExists
		}
		_, err = tx.Exec(
			`UPDATE machines SET credential_hash = ?, hostname = ?, os = ?, arch = ?, revoked_at = NULL, paused_at = NULL WHERE id = ?`,
			credHash, hostname, osName, arch, machineID,
		)
	}
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE pairing_codes SET approved_at = ? WHERE id = ?`, nowMS(), id); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return machineID, nil
}

// ListPendingPairings returns codes that are not approved and not expired.
// The code itself is not included.
func (s *Store) ListPendingPairings() ([]Pairing, error) {
	rows, err := s.db.Query(
		`SELECT id, machine_name, created_at, expires_at FROM pairing_codes
		 WHERE approved_at IS NULL AND expires_at > ? ORDER BY created_at`, nowMS(),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Pairing
	for rows.Next() {
		var p Pairing
		var created, expires int64
		if err := rows.Scan(&p.ID, &p.Name, &created, &expires); err != nil {
			return nil, err
		}
		p.CreatedAt = time.UnixMilli(created)
		p.ExpiresAt = time.UnixMilli(expires)
		out = append(out, p)
	}
	return out, rows.Err()
}
