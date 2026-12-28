package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOAuthCodeDatabase(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("FLEET_DB", "")
	t.Setenv("PATH", dir)
	if err := os.WriteFile("systemctl", []byte("#!/bin/sh\necho MainPID=0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join("data", "fleet.db")
	if err := oauthCmd([]string{"code"}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected a missing database error, got %v", err)
	}
	if _, err := os.Stat(local); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("oauth code created a local database")
	}
	t.Setenv("FLEET_DB", "env.db")
	if err := oauthCmd([]string{"code", "--db", local}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("env.db"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("--db did not override FLEET_DB")
	}
	if err := oauthCmd([]string{"code", "--db="}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("env.db"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLEET_DB", "")
	if err := oauthCmd([]string{"code"}); err != nil {
		t.Fatal(err)
	}
}
