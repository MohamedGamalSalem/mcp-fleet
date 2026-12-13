package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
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

func TestGetMachineByID(t *testing.T) {
	s := openTest(t)
	code, err := s.CreateEnrollment("box", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	id, _, err := s.Enroll(code, "box", "h", "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RenameMachine("box", "desk"); err != nil {
		t.Fatal(err)
	}
	m, err := s.GetMachineByID(id)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != id || m.Name != "desk" {
		t.Fatalf("got %+v", m)
	}
	if _, err := s.GetMachineByID("mch_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestReenrollAndRepairClearPaused(t *testing.T) {
	s := openTest(t)

	// Pause -> revoke -> re-enroll.
	code, err := s.CreateEnrollment("box", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Enroll(code, "box", "h", "linux", "amd64"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMachinePaused("box", true); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeMachine("box"); err != nil {
		t.Fatal(err)
	}
	code2, err := s.CreateEnrollment("box", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Enroll(code2, "box", "h", "linux", "amd64"); err != nil {
		t.Fatal(err)
	}
	m, err := s.GetMachine("box")
	if err != nil {
		t.Fatal(err)
	}
	if m.RevokedAt != nil || m.PausedAt != nil {
		t.Fatalf("after re-enroll: revoked=%v paused=%v", m.RevokedAt, m.PausedAt)
	}

	// Pause -> revoke -> re-pair.
	if err := s.SetMachinePaused("box", true); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeMachine("box"); err != nil {
		t.Fatal(err)
	}
	credHash := make([]byte, 32)
	credHash[0] = 42
	if err := s.CreatePairing("box", "ABCD-EFGH-JK", "h", "linux", "amd64", credHash, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApprovePairing("ABCD-EFGH-JK"); err != nil {
		t.Fatal(err)
	}
	m, err = s.GetMachine("box")
	if err != nil {
		t.Fatal(err)
	}
	if m.RevokedAt != nil || m.PausedAt != nil {
		t.Fatalf("after re-pair: revoked=%v paused=%v", m.RevokedAt, m.PausedAt)
	}
}

func TestUpdateJobAndSessionMonotonic(t *testing.T) {
	s := openTest(t)

	if err := s.UpdateJob("missing", "completed", nil, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing job: %v", err)
	}
	if err := s.CreateJob("j1", "box", "echo ok"); err != nil {
		t.Fatal(err)
	}
	zero := 0
	if err := s.UpdateJob("j1", "completed", &zero, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateJob("j1", "running", nil, ""); err != nil {
		t.Fatal(err)
	}
	j1, err := s.GetJob("j1")
	if err != nil || j1.Status != "completed" || j1.FinishedAt == nil {
		t.Fatalf("job regressed: %+v (%v)", j1, err)
	}

	if err := s.CreateJob("j2", "box", "sleep 30"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateJob("j2", "cancelled", nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateJob("j2", "failed", nil, "signal: killed"); err != nil {
		t.Fatal(err)
	}
	j2, err := s.GetJob("j2")
	if err != nil || j2.Status != "cancelled" {
		t.Fatalf("cancelled job overwritten: %+v (%v)", j2, err)
	}

	if err := s.UpdateSession("missing", "exited", nil, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing session: %v", err)
	}
	if err := s.CreateSession("s1", "box", "echo ok"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSession("s1", "exited", &zero, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSession("s1", "running", nil, ""); err != nil {
		t.Fatal(err)
	}
	s1, err := s.GetSession("s1")
	if err != nil || s1.Status != "exited" || s1.FinishedAt == nil {
		t.Fatalf("session regressed: %+v (%v)", s1, err)
	}

	if err := s.CreateSession("s2", "box", "cat"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSession("s2", "killed", nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSession("s2", "failed", nil, "signal: killed"); err != nil {
		t.Fatal(err)
	}
	s2, err := s.GetSession("s2")
	if err != nil || s2.Status != "killed" {
		t.Fatalf("killed session overwritten: %+v (%v)", s2, err)
	}
}

func TestMachineActiveWithCredential(t *testing.T) {
	s := openTest(t)
	code, err := s.CreateEnrollment("box", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	id, cred1, err := s.Enroll(code, "box", "h", "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	h1 := auth.HashSecret(cred1)

	ok, err := s.MachineActiveWithCredential(id, h1)
	if err != nil || !ok {
		t.Fatalf("active fresh: ok=%v err=%v", ok, err)
	}
	if err := s.RenameMachine("box", "desk"); err != nil {
		t.Fatal(err)
	}
	ok, err = s.MachineActiveWithCredential(id, h1)
	if err != nil || !ok {
		t.Fatalf("active after rename: ok=%v err=%v", ok, err)
	}
	if err := s.RevokeMachine("desk"); err != nil {
		t.Fatal(err)
	}
	ok, err = s.MachineActiveWithCredential(id, h1)
	if err != nil || ok {
		t.Fatalf("active after revoke: ok=%v err=%v", ok, err)
	}
	code2, err := s.CreateEnrollment("desk", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	id2, cred2, err := s.Enroll(code2, "desk", "h", "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if id2 != id {
		t.Fatalf("re-enroll id changed: %q vs %q", id2, id)
	}
	ok, err = s.MachineActiveWithCredential(id, h1)
	if err != nil || ok {
		t.Fatalf("old cred still active after re-enroll: ok=%v err=%v", ok, err)
	}
	ok, err = s.MachineActiveWithCredential(id, auth.HashSecret(cred2))
	if err != nil || !ok {
		t.Fatalf("new cred not active after re-enroll: ok=%v err=%v", ok, err)
	}
	ok, err = s.MachineActiveWithCredential("mch_missing", h1)
	if err != nil || ok {
		t.Fatalf("missing machine: ok=%v err=%v", ok, err)
	}
}
