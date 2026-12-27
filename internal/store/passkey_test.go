package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestPasskeyLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fleet.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://relay.example:9443"
	_, owner, err := s.CreateAdminSession(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	k := Passkey{Name: "Phone", Handle: []byte("test-handle"), CredentialID: []byte("credential-id"), Data: []byte("initial")}
	if err = s.AddPasskey(origin, "not-an-owner", k); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("unknown owner: %v", err)
	}
	if err = s.AddPasskey(origin, owner.ID, k); err != nil {
		t.Fatal(err)
	}
	if err = s.AddPasskey(origin, owner.ID, k); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate: %v", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	keys, err := s.Passkeys(origin)
	if err != nil || len(keys) != 1 || keys[0].Name != "Phone" {
		t.Fatal("missing saved key", err)
	}
	if other, err := s.Passkeys("https://relay.example"); err != nil || len(other) != 0 {
		t.Fatal("origin mismatch", err)
	}
	k = keys[0]
	if _, err = s.PasskeySession("https://relay.example", k, []byte("bad")); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("other origin: %v", err)
	}
	token, err := s.PasskeySession(origin, k, []byte("updated"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.AdminSessionByToken(token); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PasskeySession(origin, k, []byte("older")); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("stale update: %v", err)
	}
	keys, err = s.Passkeys(origin)
	if err != nil || len(keys) != 1 || string(keys[0].Data) != "updated" || keys[0].LastUsed.IsZero() {
		t.Fatal("missing update", err)
	}
	if err = s.RemovePasskey(origin, owner.ID, keys[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AdminSessionByToken(token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("session still valid: %v", err)
	}
	if _, err = s.PasskeySession(origin, keys[0], []byte("late")); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("removed key signed in: %v", err)
	}
	if err = s.AddPasskey(origin, owner.ID, k); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("signed-out session: %v", err)
	}
}

func TestPasskeyLimitAndNames(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, owner, err := s.CreateAdminSession(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://relay.example"
	k := Passkey{Handle: []byte("test-owner"), CredentialID: []byte("initial"), Data: []byte("test")}
	for _, name := range []string{"", "   ", "phone\n", "1234567890123456789012345678901234567890123456789"} {
		k.Name = name
		if err := s.AddPasskey(origin, owner.ID, k); !errors.Is(err, ErrBadName) {
			t.Errorf("invalid name accepted %q: %v", name, err)
		}
	}
	for i := range MaxPasskeys {
		k.Name = fmt.Sprintf("Phone %d", i)
		k.CredentialID = []byte(k.Name)
		if err := s.AddPasskey(origin, owner.ID, k); err != nil {
			t.Fatal(err)
		}
	}
	k.CredentialID = []byte("extra")
	if err := s.AddPasskey(origin, owner.ID, k); !errors.Is(err, ErrExists) {
		t.Fatal("limit was not enforced", err)
	}
}

func TestPasskeyChangesRequireFreshOwner(t *testing.T) {
	s := openTest(t)
	const origin = "https://owner.test"
	raw, owner, err := s.CreateAdminSession(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	k := Passkey{Name: "Key", Handle: []byte("owner"), CredentialID: []byte("first"), Data: []byte("info")}
	if err = s.AddPasskey(origin, owner.ID, k); err != nil {
		t.Fatal(err)
	}
	keys, err := s.Passkeys(origin)
	if err != nil || len(keys) != 1 {
		t.Fatal("missing key", err)
	}
	if _, err = s.db.Exec("UPDATE admin_sessions SET created_at=0"); err != nil {
		t.Fatal(err)
	}
	if sess, e := s.AdminSessionByToken(raw); e != nil || sess.Fresh() {
		t.Fatal("ordinary session should still work without permission to change keys")
	}
	if err = s.RemovePasskey(origin, owner.ID, keys[0].ID); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("stale remove: %v", err)
	}
	k.CredentialID = []byte("second")
	if err = s.AddPasskey(origin, owner.ID, k); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("stale add: %v", err)
	}
}

func TestPasskeyStepUpRequiresCurrentPasskeySession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fleet.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://relay.example"
	_, code, err := s.CreateAdminSession(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	key := Passkey{Name: "Personal phone", Handle: []byte("handle"), CredentialID: []byte("id"), Data: []byte("A")}
	if err = s.AddPasskey(origin, code.ID, key); err != nil {
		t.Fatal(err)
	}
	keys, err := s.Passkeys(origin)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.PasskeySession(origin, keys[0], []byte("B"))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	owner, err := s.AdminSessionByToken(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !s.PasskeyOwner(origin, owner.ID) || s.PasskeyOwner(origin, code.ID) || s.PasskeyOwner("https://other.example", owner.ID) {
		t.Fatal("step-up requires a current passkey login for the same origin")
	}
	keys, err = s.Passkeys(origin)
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "missing", code.ID} {
		if err := s.StepUpPasskey(origin, invalid, keys[0], []byte("C")); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("invalid session: %v", err)
		}
	}
	if err := s.StepUpPasskey(origin, owner.ID, keys[0], []byte("C")); err != nil {
		t.Fatal(err)
	}
	if err := s.StepUpPasskey(origin, owner.ID, keys[0], []byte("D")); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("accepted stale credential")
	}
	keys, err = s.Passkeys(origin)
	if err != nil || string(keys[0].Data) != "C" {
		t.Fatal("missing updated credential")
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM admin_sessions").Scan(&count); err != nil || count != 2 {
		t.Fatal("step-up issued another session")
	}
	if _, err = s.db.Exec("UPDATE admin_sessions SET expires_at=0 WHERE id=?", owner.ID); err != nil {
		t.Fatal(err)
	}
	if s.PasskeyOwner(origin, owner.ID) || !errors.Is(s.StepUpPasskey(origin, owner.ID, keys[0], []byte("D")), ErrUnauthorized) {
		t.Fatal("accepted expired session")
	}
	if err = s.DeleteAdminSession(owner.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT COUNT(*) FROM admin_passkey_sessions").Scan(&count); err != nil || count != 0 {
		t.Fatal("orphan session link")
	}
}
