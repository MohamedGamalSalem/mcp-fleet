package agent

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadConfigKeepAwakeDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.json")
	body := []byte(`{"relay_url":"http://127.0.0.1:8787","name":"laptop","credential":"fmc_test"}`)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.KeepAwakeEnabled() {
		t.Fatal("missing keep_awake should be on")
	}
	off := false
	cfg.KeepAwake = &off
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	again, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.KeepAwakeEnabled() {
		t.Fatal("saved false should stay off")
	}
}

func TestConfigBrowserAndComputerRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.json")
	body := []byte(`{"relay_url":"http://127.0.0.1:8787","name":"laptop","credential":"fmc_test"}`)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.BrowserOrigins) != 0 {
		t.Fatalf("default BrowserOrigins = %v, want empty", cfg.BrowserOrigins)
	}
	if cfg.ComputerUse {
		t.Fatal("default ComputerUse = true, want false")
	}

	wantOrigins := []string{"http://127.0.0.1:3000", "https://example.com"}
	cfg.BrowserOrigins = wantOrigins
	cfg.ComputerUse = true
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	again, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.BrowserOrigins, wantOrigins) {
		t.Fatalf("BrowserOrigins = %v, want %v", again.BrowserOrigins, wantOrigins)
	}
	if !again.ComputerUse {
		t.Fatal("ComputerUse = false after round-trip, want true")
	}
}
