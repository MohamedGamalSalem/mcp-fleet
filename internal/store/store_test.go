package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestEnrollmentOneTimeAndExpiry(t *testing.T) {
	s := openTest(t)
	code, err := s.CreateEnrollment("laptop", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	id, cred, err := s.Enroll(code, "laptop", "host", "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if id == "" || !strings.HasPrefix(cred, "fmc_") {
		t.Fatalf("id %q cred prefix", id)
	}
	if _, _, err := s.Enroll(code, "laptop", "host", "linux", "amd64"); !errors.Is(err, ErrUsed) {
		t.Fatalf("second enroll: %v", err)
	}

	expired, err := s.CreateEnrollment("other", -time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Enroll(expired, "other", "", "", ""); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
	}
	if _, _, err := s.Enroll("nope-nope-no", "laptop", "", "", ""); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("bad code: %v", err)
	}
}

func TestMachineRevokeAndReenroll(t *testing.T) {
	s := openTest(t)
	code, err := s.CreateEnrollment("box", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	_, cred, err := s.Enroll(code, "box", "h", "darwin", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateMachine(cred); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeMachine("box"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateMachine(cred); !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked auth: %v", err)
	}
	code2, err := s.CreateEnrollment("box", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	_, cred2, err := s.Enroll(code2, "box", "h", "darwin", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateMachine(cred2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateMachine(cred); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("old credential: %v", err)
	}
}

func TestTokenScopeRevokeAndHashAtRest(t *testing.T) {
	s := openTest(t)
	raw, tok, err := s.CreateToken("claude", []string{"mac-mini", "pc"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, "flt_") {
		t.Fatalf("token %q", raw)
	}
	got, err := s.AuthenticateToken(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "claude" || len(got.Machines) != 2 || got.Machines[0] != "mac-mini" {
		t.Fatalf("got %+v", got)
	}
	if err := s.RevokeToken("claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateToken(raw); !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked token: %v", err)
	}
	listed, err := s.ListTokens()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].RevokedAt == nil {
		t.Fatalf("list %+v", listed)
	}
	// The name can be reused after revocation.
	if _, _, err := s.CreateToken("claude", []string{"*"}); err != nil {
		t.Fatal(err)
	}

	// The database file must not contain the raw token.
	data := readDBBytes(t, s)
	if strings.Contains(string(data), raw) {
		t.Fatal("raw token was stored in sqlite")
	}
	if tok.ID == "" {
		t.Fatal("missing token id")
	}
}

func readDBBytes(t *testing.T, s *Store) []byte {
	t.Helper()
	// Checkpoint WAL so the assertion sees the main file.
	if _, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	var path string
	if err := s.db.QueryRow(`PRAGMA database_list`).Scan(new(int), new(string), &path); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wal, err := os.ReadFile(path + "-wal")
	if err == nil {
		b = append(b, wal...)
	}
	return b
}

func TestDBFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not honor Unix permission bits")
	}
	path := filepath.Join(t.TempDir(), "fleet.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, name := range []string{path, path + "-wal"} {
		fi, err := os.Stat(name)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %o, want 0600", name, fi.Mode().Perm())
		}
	}
}

func TestJobMetadata(t *testing.T) {
	s := openTest(t)
	if err := s.CreateJob("job1", "laptop", "echo hi"); err != nil {
		t.Fatal(err)
	}
	code := 0
	if err := s.UpdateJob("job1", "completed", &code, ""); err != nil {
		t.Fatal(err)
	}
	j, err := s.GetJob("job1")
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != "completed" || j.ExitCode == nil || *j.ExitCode != 0 || j.FinishedAt == nil {
		t.Fatalf("%+v", j)
	}
	if _, err := s.GetJob("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}
