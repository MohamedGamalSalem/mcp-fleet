package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/desktop"
)

func TestStatusAndKeepAwake(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "agent.json")
	cfg := agent.Config{
		RelayURL:   "http://127.0.0.1:8787",
		Name:       "laptop",
		MachineID:  "mch_test",
		Credential: "fmc_test",
	}
	if err := agent.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	body := []byte("{\"connected\":true,\"relay_url\":\"http://127.0.0.1:8787\",\"name\":\"laptop\",\"updated\":1}\n")
	if err := os.WriteFile(agent.StatusFile(cfgPath), body, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := ReadStatus(agent.StatusFile(cfgPath))
	if err != nil || !st.Connected || st.Name != "laptop" || st.RelayURL != "http://127.0.0.1:8787" {
		t.Fatalf("%+v %v", st, err)
	}
	if err := SetKeepAwake(cfgPath, false); err != nil {
		t.Fatal(err)
	}
	loaded, err := agent.LoadConfig(cfgPath)
	if err != nil || loaded.KeepAwake == nil || *loaded.KeepAwake {
		t.Fatalf("keep awake %+v %v", loaded.KeepAwake, err)
	}
	if got, err := desktop.DashboardURL(loaded.RelayURL); err != nil || got != "http://127.0.0.1:8787/admin" {
		t.Fatal(got)
	}
	out, _ := captureDispatch([]string{"status", "--config", cfgPath})
	if !strings.Contains(out, "connected\tlaptop\thttp://127.0.0.1:8787") {
		t.Fatalf("status command %q", out)
	}
}

func captureDispatch(args []string) (string, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	_, err = dispatch(args)
	w.Close()
	buf := make([]byte, 1024)
	n, _ := r.Read(buf)
	return string(buf[:n]), err
}
