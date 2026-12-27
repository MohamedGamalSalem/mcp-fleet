// Package store is the relay's SQLite state: machines, enrollment codes,
// client tokens, job metadata, and a redacted audit log. It does not store
// file contents or command output.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
	_ "modernc.org/sqlite"
)

var (
	ErrUnauthorized = errors.New("unauthorized")
	ErrRevoked      = errors.New("revoked")
	ErrNotFound     = errors.New("not found")
	ErrExpired      = errors.New("enrollment code expired")
	ErrTokenExpired = errors.New("token expired")
	ErrUsed         = errors.New("enrollment code already used")
	ErrExists       = errors.New("already exists")
	ErrBadName      = errors.New("invalid name")
	ErrInvalidGrant = errors.New("invalid grant")
	ErrReused       = errors.New("refresh token reuse")
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ValidName reports whether name can be a machine or token name.
func ValidName(name string) bool {
	return nameRe.MatchString(name)
}

// Machine is a registered computer. The credential itself is not loaded.
type Machine struct {
	ID           string
	Name         string
	Hostname     string
	OS           string
	Arch         string
	AgentVersion string
	CreatedAt    time.Time
	LastSeen     *time.Time
	PausedAt     *time.Time
	RevokedAt    *time.Time
}

// Token is an AI-client credential record. The bearer token itself is not loaded.
// Resource is empty for a static token. An OAuth access token stores the MCP
// resource indicator it was issued for. ClientID is empty for a static token.
type Token struct {
	ID        string
	Name      string
	Machines  []string
	CreatedAt time.Time
	RevokedAt *time.Time
	LastUsed  *time.Time
	ExpiresAt *time.Time
	Resource  string
	ClientID  string
	// Capabilities is JSON object machine -> caps. Empty means every capability.
	Capabilities string
}

// Job is relay-side metadata for a command running on an agent.
type Job struct {
	ID         string
	Machine    string
	Command    string
	Status     string
	ExitCode   *int
	Error      string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	FinishedAt *time.Time
}

// Store is a process-local SQLite database.
type Store struct {
	db *sql.DB
}

// Open creates parent directories and the schema.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`PRAGMA journal_mode = WAL`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	// Additive and independent of the v6 tables so a v0.6.0 relay can
	// still reopen this database during a rollback.
	if _, err := db.Exec(passkeySchema); err != nil {
		db.Close()
		return nil, err
	}
	if err := restrictDBFiles(path); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// restrictDBFiles keeps the database, and the WAL sidecars once they exist,
// readable only by the owner. SQLite creates the main file with the process
// umask, which is often 0644.
func restrictDBFiles(path string) error {
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		err := os.Chmod(name, 0o600)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	switch v {
	case 0:
		if err := s.execTx(schemaV2+auditTables+sessionTables, `PRAGMA user_version = 4`); err != nil {
			return err
		}
		if err := s.migrateV4ToV5(); err != nil {
			return err
		}
		return s.migrateV5ToV6()
	case 1:
		if err := s.migrateV1ToV2(); err != nil {
			return err
		}
		if err := s.migrateV2ToV3(); err != nil {
			return err
		}
		if err := s.migrateV3ToV4(); err != nil {
			return err
		}
		if err := s.migrateV4ToV5(); err != nil {
			return err
		}
		return s.migrateV5ToV6()
	case 2:
		if err := s.migrateV2ToV3(); err != nil {
			return err
		}
		if err := s.migrateV3ToV4(); err != nil {
			return err
		}
		if err := s.migrateV4ToV5(); err != nil {
			return err
		}
		return s.migrateV5ToV6()
	case 3:
		if err := s.migrateV3ToV4(); err != nil {
			return err
		}
		if err := s.migrateV4ToV5(); err != nil {
			return err
		}
		return s.migrateV5ToV6()
	case 4:
		if err := s.migrateV4ToV5(); err != nil {
			return err
		}
		return s.migrateV5ToV6()
	case 5:
		return s.migrateV5ToV6()
	case 6:
		return nil
	default:
		return fmt.Errorf("unsupported database version %d", v)
	}
}

func (s *Store) execTx(stmts ...string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) migrateV1ToV2() error {
	return s.execTx(
		`ALTER TABLE tokens ADD COLUMN expires_at INTEGER`,
		`ALTER TABLE tokens ADD COLUMN resource TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tokens ADD COLUMN client_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tokens ADD COLUMN capabilities TEXT NOT NULL DEFAULT ''`,
		oauthTables,
		`PRAGMA user_version = 2`,
	)
}

func (s *Store) migrateV2ToV3() error {
	return s.execTx(auditTables, `PRAGMA user_version = 3`)
}

func (s *Store) migrateV3ToV4() error {
	return s.execTx(sessionTables, `PRAGMA user_version = 4`)
}

func (s *Store) migrateV4ToV5() error {
	return s.execTx(
		`ALTER TABLE machines ADD COLUMN agent_version TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE machines ADD COLUMN paused_at INTEGER`,
		`CREATE TABLE admin_sessions (
		  id TEXT PRIMARY KEY,
		  token_hash BLOB NOT NULL UNIQUE,
		  csrf TEXT NOT NULL,
		  created_at INTEGER NOT NULL,
		  expires_at INTEGER NOT NULL
		)`,
		`PRAGMA user_version = 5`,
	)
}

func (s *Store) migrateV5ToV6() error {
	return s.execTx(
		`CREATE TABLE pairing_codes (
		  id TEXT PRIMARY KEY,
		  code_hash BLOB NOT NULL UNIQUE,
		  machine_name TEXT NOT NULL,
		  credential_hash BLOB NOT NULL,
		  hostname TEXT NOT NULL DEFAULT '',
		  os TEXT NOT NULL DEFAULT '',
		  arch TEXT NOT NULL DEFAULT '',
		  created_at INTEGER NOT NULL,
		  expires_at INTEGER NOT NULL,
		  approved_at INTEGER
		)`,
		`PRAGMA user_version = 6`,
	)
}

func nowMS() int64 { return time.Now().UnixMilli() }

func timePtr(ms sql.NullInt64) *time.Time {
	if !ms.Valid {
		return nil
	}
	t := time.UnixMilli(ms.Int64)
	return &t
}

// CreateEnrollment issues a one-time code bound to machineName.
// ttl may be negative to create an already-expired code (tests).
func (s *Store) CreateEnrollment(machineName string, ttl time.Duration) (string, error) {
	if !ValidName(machineName) {
		return "", ErrBadName
	}
	if ttl == 0 {
		ttl = 15 * time.Minute
	}
	display, sum, err := auth.NewEnrollmentCode()
	if err != nil {
		return "", err
	}
	_, err = s.db.Exec(
		`INSERT INTO enrollment_codes (id, code_hash, machine_name, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		NewID("enr_"), sum, machineName, nowMS(), time.Now().Add(ttl).UnixMilli(),
	)
	if err != nil {
		return "", err
	}
	return display, nil
}

// Enroll consumes code and returns a new machine credential.
// name must match the name bound to the code. A revoked machine with the
// same name is reactivated with the new credential.
func (s *Store) Enroll(code, name, hostname, osName, arch string) (machineID, credential string, err error) {
	if !ValidName(name) {
		return "", "", ErrBadName
	}
	sum := auth.HashSecret(auth.NormalizeCode(code))
	tx, err := s.db.Begin()
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()

	var codeID, bound string
	var codeHash []byte
	var expires int64
	var used sql.NullInt64
	err = tx.QueryRow(
		`SELECT id, code_hash, machine_name, expires_at, used_at FROM enrollment_codes WHERE code_hash = ?`,
		sum,
	).Scan(&codeID, &codeHash, &bound, &expires, &used)
	if errors.Is(err, sql.ErrNoRows) {
		auth.SecretEqual(sum, sum)
		return "", "", ErrUnauthorized
	}
	if err != nil {
		return "", "", err
	}
	if !auth.SecretEqual(codeHash, sum) {
		return "", "", ErrUnauthorized
	}
	if used.Valid {
		return "", "", ErrUsed
	}
	if time.Now().After(time.UnixMilli(expires)) {
		return "", "", ErrExpired
	}
	if bound != name {
		return "", "", fmt.Errorf("%w: code is for %s", ErrBadName, bound)
	}

	raw, credHash, err := auth.NewSecret("fmc_")
	if err != nil {
		return "", "", err
	}

	var existingID string
	var revoked sql.NullInt64
	err = tx.QueryRow(`SELECT id, revoked_at FROM machines WHERE name = ?`, name).Scan(&existingID, &revoked)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		existingID = NewID("mch_")
		_, err = tx.Exec(
			`INSERT INTO machines (id, name, hostname, os, arch, credential_hash, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			existingID, name, hostname, osName, arch, credHash, nowMS(),
		)
	case err != nil:
		return "", "", err
	default:
		if !revoked.Valid {
			return "", "", ErrExists
		}
		_, err = tx.Exec(
			`UPDATE machines SET credential_hash = ?, hostname = ?, os = ?, arch = ?, revoked_at = NULL, paused_at = NULL WHERE id = ?`,
			credHash, hostname, osName, arch, existingID,
		)
	}
	if err != nil {
		return "", "", err
	}
	if _, err := tx.Exec(`UPDATE enrollment_codes SET used_at = ? WHERE id = ?`, nowMS(), codeID); err != nil {
		return "", "", err
	}
	if err := tx.Commit(); err != nil {
		return "", "", err
	}
	return existingID, raw, nil
}

// AuthenticateMachine checks a machine credential.
func (s *Store) AuthenticateMachine(raw string) (Machine, error) {
	if strings.TrimSpace(raw) == "" {
		return Machine{}, ErrUnauthorized
	}
	sum := auth.HashSecret(raw)
	var m Machine
	var hash []byte
	var created int64
	var seen, revoked sql.NullInt64
	err := s.db.QueryRow(
		`SELECT id, name, hostname, os, arch, credential_hash, created_at, last_seen_at, revoked_at FROM machines WHERE credential_hash = ?`,
		sum,
	).Scan(&m.ID, &m.Name, &m.Hostname, &m.OS, &m.Arch, &hash, &created, &seen, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		auth.SecretEqual(sum, dummyHash)
		return Machine{}, ErrUnauthorized
	}
	if err != nil {
		return Machine{}, err
	}
	if !auth.SecretEqual(hash, sum) {
		return Machine{}, ErrUnauthorized
	}
	m.CreatedAt = time.UnixMilli(created)
	m.LastSeen = timePtr(seen)
	m.RevokedAt = timePtr(revoked)
	if m.RevokedAt != nil {
		return Machine{}, ErrRevoked
	}
	return m, nil
}

// Touch records that a machine is connected.
func (s *Store) Touch(id string) error {
	_, err := s.db.Exec(`UPDATE machines SET last_seen_at = ? WHERE id = ? AND revoked_at IS NULL`, nowMS(), id)
	return err
}

// TouchByName records a heartbeat for name.
func (s *Store) TouchByName(name string) error {
	_, err := s.db.Exec(`UPDATE machines SET last_seen_at = ? WHERE name = ? AND revoked_at IS NULL`, nowMS(), name)
	return err
}

// UpdateMachineInfo stores the hello payload. It does not change the credential.
func (s *Store) UpdateMachineInfo(name, hostname, osName, arch, agentVersion string) error {
	_, err := s.db.Exec(
		`UPDATE machines SET hostname = ?, os = ?, arch = ?, agent_version = ?, last_seen_at = ? WHERE name = ? AND revoked_at IS NULL`,
		hostname, osName, arch, agentVersion, nowMS(), name,
	)
	return err
}

// UpdateMachineInfoByID stores the hello payload for id. It does not change the credential.
func (s *Store) UpdateMachineInfoByID(id, hostname, osName, arch, agentVersion string) error {
	_, err := s.db.Exec(
		`UPDATE machines SET hostname = ?, os = ?, arch = ?, agent_version = ?, last_seen_at = ? WHERE id = ? AND revoked_at IS NULL`,
		hostname, osName, arch, agentVersion, nowMS(), id,
	)
	return err
}

// MachineActiveWithCredential reports whether id exists, is not revoked, and still holds credHash.
func (s *Store) MachineActiveWithCredential(id string, credHash []byte) (bool, error) {
	var stored []byte
	var revoked sql.NullInt64
	err := s.db.QueryRow(`SELECT credential_hash, revoked_at FROM machines WHERE id = ?`, id).Scan(&stored, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !revoked.Valid && auth.SecretEqual(stored, credHash), nil
}

// GetMachine loads one machine by name.
func (s *Store) GetMachine(name string) (Machine, error) {
	row := s.db.QueryRow(
		`SELECT id, name, hostname, os, arch, agent_version, created_at, last_seen_at, paused_at, revoked_at FROM machines WHERE name = ?`,
		name,
	)
	m, err := scanMachine(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Machine{}, ErrNotFound
	}
	return m, err
}

// GetMachineByID loads one machine by its immutable id.
func (s *Store) GetMachineByID(id string) (Machine, error) {
	row := s.db.QueryRow(
		`SELECT id, name, hostname, os, arch, agent_version, created_at, last_seen_at, paused_at, revoked_at FROM machines WHERE id = ?`,
		id,
	)
	m, err := scanMachine(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Machine{}, ErrNotFound
	}
	return m, err
}

// ListMachines returns every machine, including revoked ones.
func (s *Store) ListMachines() ([]Machine, error) {
	rows, err := s.db.Query(
		`SELECT id, name, hostname, os, arch, agent_version, created_at, last_seen_at, paused_at, revoked_at FROM machines ORDER BY name`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Machine
	for rows.Next() {
		m, err := scanMachine(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func scanMachine(scan func(dest ...any) error) (Machine, error) {
	var m Machine
	var created int64
	var seen, paused, revoked sql.NullInt64
	err := scan(&m.ID, &m.Name, &m.Hostname, &m.OS, &m.Arch, &m.AgentVersion, &created, &seen, &paused, &revoked)
	if err != nil {
		return Machine{}, err
	}
	m.CreatedAt = time.UnixMilli(created)
	m.LastSeen = timePtr(seen)
	m.PausedAt = timePtr(paused)
	m.RevokedAt = timePtr(revoked)
	return m, nil
}

// RevokeMachine marks a machine revoked. The running relay drops the socket
// on the next heartbeat or tool call.
func (s *Store) RevokeMachine(name string) error {
	res, err := s.db.Exec(`UPDATE machines SET revoked_at = ? WHERE name = ? AND revoked_at IS NULL`, nowMS(), name)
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

// CreateToken issues a client bearer token scoped to machines.
// A machine entry of "*" allows every current and future machine.
// The raw token is returned once and is not stored. It does not expire.
func (s *Store) CreateToken(name string, machines []string) (string, Token, error) {
	return s.CreateTokenTTL(name, machines, 0)
}

// CreateTokenTTL is CreateToken with an optional lifetime.
// A non-positive ttl means the token does not expire.
// CreateTokenGrants is CreateTokenTTL plus a capability map.
// capsJSON empty grants every capability. Otherwise it is a JSON object of
// machine name to capability names (read, write, shell, git, transfer).
func (s *Store) CreateTokenGrants(name string, machines []string, ttl time.Duration, capsJSON string) (string, Token, error) {
	raw, tok, err := s.createToken(name, machines, ttl, capsJSON)
	return raw, tok, err
}

func (s *Store) CreateTokenTTL(name string, machines []string, ttl time.Duration) (string, Token, error) {
	return s.createToken(name, machines, ttl, "")
}

func (s *Store) createToken(name string, machines []string, ttl time.Duration, capsJSON string) (string, Token, error) {
	if !ValidName(name) {
		return "", Token{}, ErrBadName
	}
	if ttl < 0 {
		return "", Token{}, fmt.Errorf("%w: ttl must not be negative", ErrBadName)
	}
	clean, err := cleanMachines(machines)
	if err != nil {
		return "", Token{}, err
	}
	raw, sum, err := auth.NewSecret("flt_")
	if err != nil {
		return "", Token{}, err
	}
	body, err := json.Marshal(clean)
	if err != nil {
		return "", Token{}, err
	}
	tok := Token{
		ID:           NewID("tok_"),
		Name:         name,
		Machines:     clean,
		CreatedAt:    time.Now(),
		Capabilities: capsJSON,
	}
	var expires any
	if ttl > 0 {
		exp := time.Now().Add(ttl)
		tok.ExpiresAt = &exp
		expires = exp.UnixMilli()
	}
	_, err = s.db.Exec(
		`INSERT INTO tokens (id, name, token_hash, machines, created_at, expires_at, capabilities) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		tok.ID, tok.Name, sum, string(body), tok.CreatedAt.UnixMilli(), expires, tok.Capabilities,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return "", Token{}, ErrExists
		}
		return "", Token{}, err
	}
	return raw, tok, nil
}

func cleanMachines(machines []string) ([]string, error) {
	if len(machines) == 0 {
		return nil, fmt.Errorf("%w: at least one machine is required", ErrBadName)
	}
	clean := make([]string, 0, len(machines))
	for _, m := range machines {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if m != "*" && !ValidName(m) {
			return nil, fmt.Errorf("%w: %s", ErrBadName, m)
		}
		clean = append(clean, m)
	}
	if len(clean) == 0 {
		return nil, fmt.Errorf("%w: at least one machine is required", ErrBadName)
	}
	return clean, nil
}

// ListTokens returns token records. Hashes are not included.
func (s *Store) ListTokens() ([]Token, error) {
	rows, err := s.db.Query(`SELECT id, name, machines, created_at, revoked_at, last_used_at, expires_at, resource, client_id, capabilities FROM tokens ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		tok, err := scanToken(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, tok)
	}
	return out, rows.Err()
}

func scanToken(scan func(dest ...any) error) (Token, error) {
	var tok Token
	var machines string
	var created int64
	var revoked, used, expires sql.NullInt64
	if err := scan(&tok.ID, &tok.Name, &machines, &created, &revoked, &used, &expires, &tok.Resource, &tok.ClientID, &tok.Capabilities); err != nil {
		return Token{}, err
	}
	if err := json.Unmarshal([]byte(machines), &tok.Machines); err != nil {
		return Token{}, err
	}
	tok.CreatedAt = time.UnixMilli(created)
	tok.RevokedAt = timePtr(revoked)
	tok.LastUsed = timePtr(used)
	tok.ExpiresAt = timePtr(expires)
	return tok, nil
}

// RevokeToken revokes the active token named name.
func (s *Store) RevokeToken(name string) error {
	res, err := s.db.Exec(`UPDATE tokens SET revoked_at = ? WHERE name = ? AND revoked_at IS NULL`, nowMS(), name)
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

// RevokeStaticTokenByID revokes only the active static token shown in the admin form.
func (s *Store) RevokeStaticTokenByID(id string) error {
	now := nowMS()
	res, err := s.db.Exec(
		`UPDATE tokens SET revoked_at = ?
		 WHERE id = ? AND client_id = '' AND revoked_at IS NULL
		   AND (expires_at IS NULL OR expires_at > ?)`, now, id, now,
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

// AuthenticateToken checks a bearer token. Revoked tokens fail.
// A successful check updates last_used_at.
func (s *Store) AuthenticateToken(raw string) (Token, error) {
	if strings.TrimSpace(raw) == "" {
		return Token{}, ErrUnauthorized
	}
	sum := auth.HashSecret(raw)
	var id, name, machines, resource, clientID, capabilities string
	var hash []byte
	var created int64
	var revoked, used, expires sql.NullInt64
	err := s.db.QueryRow(
		`SELECT id, name, token_hash, machines, created_at, revoked_at, last_used_at, expires_at, resource, client_id, capabilities FROM tokens WHERE token_hash = ?`,
		sum,
	).Scan(&id, &name, &hash, &machines, &created, &revoked, &used, &expires, &resource, &clientID, &capabilities)
	if errors.Is(err, sql.ErrNoRows) {
		auth.SecretEqual(sum, dummyHash)
		return Token{}, ErrUnauthorized
	}
	if err != nil {
		return Token{}, err
	}
	if !auth.SecretEqual(hash, sum) {
		return Token{}, ErrUnauthorized
	}
	if revoked.Valid {
		return Token{}, ErrRevoked
	}
	if expires.Valid && time.Now().After(time.UnixMilli(expires.Int64)) {
		return Token{}, ErrTokenExpired
	}
	if _, err := s.db.Exec(`UPDATE tokens SET last_used_at = ? WHERE id = ?`, nowMS(), id); err != nil {
		return Token{}, err
	}
	var list []string
	if err := json.Unmarshal([]byte(machines), &list); err != nil {
		return Token{}, err
	}
	return Token{
		ID:           id,
		Name:         name,
		Machines:     list,
		CreatedAt:    time.UnixMilli(created),
		LastUsed:     timePtr(used),
		ExpiresAt:    timePtr(expires),
		Resource:     resource,
		ClientID:     clientID,
		Capabilities: capabilities,
	}, nil
}

// CreateJob records metadata for a job that is about to start on an agent.
func (s *Store) CreateJob(id, machine, command string) error {
	if len(command) > 1024 {
		command = command[:1024] + "…"
	}
	n := nowMS()
	_, err := s.db.Exec(
		`INSERT INTO jobs (id, machine_name, command, status, created_at, updated_at) VALUES (?, ?, ?, 'running', ?, ?)`,
		id, machine, command, n, n,
	)
	return err
}

// UpdateJob writes status metadata. Terminal statuses stamp finished_at.
func (s *Store) UpdateJob(id, status string, exitCode *int, errMsg string) error {
	var exit any
	if exitCode != nil {
		exit = *exitCode
	}
	n := nowMS()
	var finished any
	switch status {
	case "completed", "failed", "cancelled":
		finished = n
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var curStatus string
	var curFinished sql.NullInt64
	err = tx.QueryRow(`SELECT status, finished_at FROM jobs WHERE id = ?`, id).Scan(&curStatus, &curFinished)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if (curFinished.Valid && status == "running") || (curStatus == "cancelled" && status == "failed") {
		return nil
	}
	if _, err := tx.Exec(
		`UPDATE jobs SET status = ?, exit_code = ?, error = ?, updated_at = ?, finished_at = COALESCE(?, finished_at) WHERE id = ?`,
		status, exit, errMsg, n, finished, id,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// GetJob loads job metadata.
func (s *Store) GetJob(id string) (Job, error) {
	var j Job
	var created, updated int64
	var exit sql.NullInt64
	var finished sql.NullInt64
	err := s.db.QueryRow(
		`SELECT id, machine_name, command, status, exit_code, error, created_at, updated_at, finished_at FROM jobs WHERE id = ?`,
		id,
	).Scan(&j.ID, &j.Machine, &j.Command, &j.Status, &exit, &j.Error, &created, &updated, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	if exit.Valid {
		code := int(exit.Int64)
		j.ExitCode = &code
	}
	j.CreatedAt = time.UnixMilli(created)
	j.UpdatedAt = time.UnixMilli(updated)
	j.FinishedAt = timePtr(finished)
	return j, nil
}

var dummyHash = auth.HashSecret("mcp-fleet-dummy-secret")
