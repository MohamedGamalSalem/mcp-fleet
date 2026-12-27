package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestQuickstartProfile(t *testing.T) {
	base := filepath.Join(t.TempDir(), "quickstart")
	root, dir, err := quickstartPaths(base, "")
	if err != nil {
		t.Fatal(err)
	}
	const origin = "http://127.0.0.1:8787"
	if err := initProfile(dir, root, origin); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "agent.json")
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	readme := filepath.Join(root, "README.md")
	if err := os.WriteFile(readme, []byte("my notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, again, err := quickstartPaths(base, "")
	if err != nil || again != dir {
		t.Fatalf("sample profile changed: %s, %v", again, err)
	}
	if err := initProfile(again, root, origin); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(first) {
		t.Fatal("restart replaced the original identity")
	}
	if got, err := os.ReadFile(readme); err != nil || string(got) != "my notes" {
		t.Fatal("restart overwrote a file")
	}
	project := t.TempDir()
	_, other, err := quickstartPaths(base, project)
	if err != nil || other == dir {
		t.Fatalf("expected independent project state: %v", err)
	}
	if items, err := os.ReadDir(project); err != nil || len(items) != 0 {
		t.Fatal("quickstart wrote to an existing project")
	}
	for _, invalid := range []string{base, dir, readme, filepath.Join(base, "missing")} {
		if _, _, err := quickstartPaths(base, invalid); err == nil {
			t.Fatalf("accepted invalid root %q", invalid)
		}
	}
}

func TestQuickstartThroughMCP(t *testing.T) {
	base := t.TempDir()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	origin := "http://" + listener.Addr().String()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := runQuickstart(ctx, listener, quickstartOptions{base: base, in: strings.NewReader("\n"), out: writer})
		writer.CloseWithError(err)
		done <- err
	}()
	defer func() {
		cancel()
		reader.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	scanner := bufio.NewScanner(reader)
	var codes []string
	for scanner.Scan() {
		if code, ok := strings.CutPrefix(scanner.Text(), "One-time code (15 min): "); ok {
			codes = append(codes, code)
			if len(codes) == 2 {
				break
			}
		}
	}
	if len(codes) != 2 || codes[0] == codes[1] {
		t.Fatalf("expected a fresh approval code on Enter: %v", scanner.Err())
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, want := range []int{http.StatusSeeOther, http.StatusUnauthorized} {
		form := url.Values{"code": {codes[0]}}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/admin/login", strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("sign-in status %d, want %d", res.StatusCode, want)
		}
	}
	_, dir, err := quickstartPaths(base, "")
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// Even an unrestricted test token cannot discover tools outside this mode.
	token, _, err := st.CreateToken("test", []string{"local"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, params string) string {
		t.Helper()
		body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + params + `}`
		req, err := http.NewRequestWithContext(ctx, "POST", origin+"/mcp", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("%s failed: %s %v", method, res.Status, err)
		}
		return string(data)
	}
	tools := call("tools/list", "{}")
	if !strings.Contains(tools, "read_file") || strings.Contains(tools, "run_command") || strings.Contains(tools, "write_file") {
		t.Fatal("unexpected quickstart catalog")
	}
	got := call("tools/call", `{"name":"read_file","arguments":{"machine":"local","path":"README.md"}}`)
	if !strings.Contains(got, "Welcome to Fleet") {
		t.Fatal("sample read failed")
	}
}
