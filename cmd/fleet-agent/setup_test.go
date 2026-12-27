package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
)

func TestDoctorChecksPublicHealthOnly(t *testing.T) {
	const credential = "test-credential-never-print"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" || r.Method != "GET" || r.Header.Get("Authorization") != "" {
			t.Error("doctor should request only unauthenticated health")
		}
		io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "device.json")
	cfg := agent.Config{RelayURL: srv.URL, Credential: credential, Name: "laptop", AllowedRoots: []string{t.TempDir()}}
	if err := agent.SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := doctor([]string{"--config", path}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Relay reachable") || !strings.Contains(out.String(), srv.URL+"/mcp") || strings.Contains(out.String(), credential) {
		t.Fatal("expected health and setup addresses without credentials")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("doctor changed the configuration")
	}
	if err := doctor([]string{"--config", path + ".missing"}, io.Discard); err == nil || !strings.Contains(err.Error(), "enroll") {
		t.Fatal("missing configuration needs an actionable next step")
	}
}

func TestDoctorRejectsRedirectOrWrongServer(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusTemporaryRedirect, http.StatusForbidden} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/healthz" {
				t.Error("doctor followed a redirect")
			}
			w.Header().Set("Location", "/redirected")
			w.WriteHeader(status)
			io.WriteString(w, "wrong server")
		}))
		path := filepath.Join(t.TempDir(), "agent.json")
		cfg := agent.Config{RelayURL: srv.URL, Credential: "test", Name: "dev", AllowedRoots: []string{t.TempDir()}}
		if err := agent.SaveConfig(path, cfg); err != nil {
			t.Fatal(err)
		}
		err := doctor([]string{"--config", path}, io.Discard)
		srv.Close()
		if err == nil {
			t.Fatalf("unexpected server accepted (HTTP %d)", status)
		}
	}
}

func TestEnrollmentChecksBeforePairing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid local configuration reached the relay")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	root := t.TempDir()
	path := filepath.Join(t.TempDir(), "agent.json")
	if err := os.WriteFile(path, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ config, root string }{
		{path, root},
		{path + ".new", filepath.Join(root, "missing")},
		{filepath.Join(root, "agent.json"), root},
	} {
		if err := enroll([]string{"--run", "--relay", srv.URL, "--code", "unused", "--name", "pc", "--root", c.root, "--config", c.config}); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "preserve" {
		t.Fatal("existing agent replaced")
	}
	for _, raw := range []string{"http://relay.example", "https://example.com/mcp", "https://example.com/admin/pair", "https://name:secret@example.com", "https://example.com/?code=secret", "file:///tmp"} {
		if err := checkPrivateRelay(raw); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsafe relay URL accepted or error contained credentials")
		}
	}
}

func TestGuidedJoin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.json")
	folder := filepath.Join(t.TempDir(), "Fleet Shared")
	var got []string
	start := func(args []string) error { got = args; return nil }
	prompt := func(answer string) error {
		return promptJoin(strings.NewReader("https://fleet.example/admin/pair\n\n\n"+answer+"\n"), io.Discard, path, "laptop", folder, start)
	}
	if err := prompt(""); err != nil || got != nil {
		t.Fatalf("expected cancellation before starting: %v", err)
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Fatal("created folder before confirmation")
	}
	if err := prompt("yes"); err != nil {
		t.Fatal(err)
	}
	want := []string{"--relay", "https://fleet.example", "--name", "laptop", "--root", folder, "--config", path, "--read-only", "--run"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if files, err := os.ReadDir(folder); err != nil || len(files) != 0 {
		t.Fatal("expected an empty private folder")
	}
	got = nil
	if err := prompt(""); err != nil || got != nil {
		t.Fatal("must not automatically share an existing folder")
	}
	cfg := agent.Config{RelayURL: "https://fleet.example", Name: "existing", Credential: "test", AllowedRoots: []string{folder}}
	if err := agent.SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	if err := join([]string{"--config", path}, strings.NewReader(""), io.Discard); err == nil || !strings.Contains(err.Error(), "different permissions") {
		t.Fatal("join must not silently start a full-access configuration")
	}
}
