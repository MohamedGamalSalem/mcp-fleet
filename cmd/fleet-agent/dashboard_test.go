package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDashboardOpensOnlyTheBaseOrigin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.json")
	before := []byte(`{"relay_url":"https://relay.test:9443","credential":"secret","name":"private","other":"settings"}`)
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	var opened []string
	open := func(target string) error { opened = append(opened, target); return nil }
	if err := dashboard([]string{"--config", path}, strings.NewReader(""), &out, open); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || opened[0] != "https://relay.test:9443/admin" || strings.Contains(out.String(), "secret") {
		t.Fatal("unexpected browser launch or output")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("config changed")
	}
	out.Reset()
	if err := dashboard([]string{"--print", "--relay", "https://another.test/mcp"}, strings.NewReader(""), &out, open); err != nil || len(opened) != 1 || out.String() != "https://another.test/admin\n" {
		t.Fatal("print-only failed", err)
	}
	if err := dashboard([]string{"--relay", "https://user:secret@host"}, strings.NewReader(""), &out, open); err == nil || len(opened) != 1 {
		t.Fatal("opened a URL with credentials")
	}
}

func TestDashboardAddressPrompt(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"HOME", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(name, home)
	}
	var out bytes.Buffer
	target := ""
	if err := dashboard(nil, strings.NewReader("https://example.test/admin\n"), &out, func(u string) error { target = u; return nil }); err != nil || target != "https://example.test/admin" {
		t.Fatal("manual address failed", err)
	}
	for _, args := range [][]string{{"--print"}, {"--config", filepath.Join(home, "missing.json")}, {"--config", "path", "--relay", "https://other.test"}} {
		out.Reset()
		if err := dashboard(args, strings.NewReader("https://example.test"), &out, func(string) error {
			t.Fatal("unexpected browser open")
			return nil
		}); err == nil || out.Len() != 0 {
			t.Error("unexpected prompt or success", args)
		}
	}
}
