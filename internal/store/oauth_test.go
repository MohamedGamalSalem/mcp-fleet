package store

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestTokenTTL(t *testing.T) {
	s := openTest(t)
	raw, _, err := s.CreateTokenTTL("short", []string{"laptop"}, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateToken(raw); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * time.Second)
	if _, err := s.AuthenticateToken(raw); !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("expired token: %v", err)
	}
	if _, _, err := s.CreateToken("short", []string{"laptop"}); !errors.Is(err, ErrExists) {
		t.Fatalf("expired token still holds its name until revoke: %v", err)
	}
	if err := s.RevokeToken("short"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateToken("short", []string{"laptop"}); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateV1(t *testing.T) {
	path := t.TempDir() + "/old.db"
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	v1 := `
CREATE TABLE machines (
  id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, hostname TEXT NOT NULL DEFAULT '',
  os TEXT NOT NULL DEFAULT '', arch TEXT NOT NULL DEFAULT '', credential_hash BLOB NOT NULL,
  created_at INTEGER NOT NULL, last_seen_at INTEGER, revoked_at INTEGER
);
CREATE TABLE enrollment_codes (
  id TEXT PRIMARY KEY, code_hash BLOB NOT NULL UNIQUE, machine_name TEXT NOT NULL,
  created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL, used_at INTEGER
);
CREATE TABLE tokens (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, token_hash BLOB NOT NULL UNIQUE,
  machines TEXT NOT NULL, created_at INTEGER NOT NULL, revoked_at INTEGER, last_used_at INTEGER
);
CREATE UNIQUE INDEX idx_tokens_name_active ON tokens(name) WHERE revoked_at IS NULL;
CREATE TABLE jobs (
  id TEXT PRIMARY KEY, machine_name TEXT NOT NULL, command TEXT NOT NULL, status TEXT NOT NULL,
  exit_code INTEGER, error TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL, finished_at INTEGER
);
PRAGMA user_version = 1;
`
	if _, err := db.Exec(v1); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.CreateApproval(time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateTokenTTL("kept", []string{"*"}, time.Hour); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListAudit(AuditFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("migrated v1 db has audit rows: %d", len(rows))
	}
}

func TestAuditMigrateV2(t *testing.T) {
	path := t.TempDir() + "/v2.db"
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schemaV2 + `PRAGMA user_version = 2;`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.AddAudit(AuditEvent{TokenName: "cursor", Machine: "box", Tool: "run_command", Args: `{"command":"echo hi"}`, OK: true}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListAudit(AuditFilter{Tool: "run_command", Machine: "box", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].TokenName != "cursor" || !rows[0].OK {
		t.Fatalf("rows %+v", rows)
	}
	other, err := s.ListAudit(AuditFilter{Tool: "read_file"})
	if err != nil || len(other) != 0 {
		t.Fatalf("filter: %v %+v", err, other)
	}
}
