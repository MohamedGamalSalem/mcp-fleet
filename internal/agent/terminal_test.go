package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

func terminalCall(t *testing.T, a *Agent, conn *terminalConnection, req protocol.TerminalRequest) protocol.TerminalReply {
	t.Helper()
	msg := protocol.Message{Type: protocol.TypeOwnerTerminal, Payload: protocol.Encode(req)}
	reply := a.dispatch(t.Context(), conn, msg)
	var out protocol.TerminalReply
	if err := protocol.Decode(reply.Payload, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTerminalPolicy(t *testing.T) {
	const safe = "https://relay.example:9443"
	base := Config{AllowedRoots: []string{t.TempDir()}, RelayURL: safe, Name: "desk", Credential: "example"}
	// A stored JSON property cannot opt an agent into a shell.
	if err := json.Unmarshal([]byte(`{"dashboard_terminal":true,"DashboardTerminal":true}`), &base); err != nil || base.DashboardTerminal {
		t.Fatal("unexpected persisted opt-in")
	}
	open := protocol.TerminalRequest{ID: "test-session", Op: "open", Cols: 80, Rows: 24}
	for _, tc := range []struct {
		name  string
		alter func(*Config)
	}{
		{"off", func(c *Config) { c.DashboardTerminal = false }},
		{"read-only", func(c *Config) { c.ReadOnly = true }},
		{"approval", func(c *Config) { c.RequireApproval = true }},
		{"sandbox", func(c *Config) { c.DockerSandbox = true }},
		{"cleartext", func(c *Config) { c.RelayURL = "http://localhost" }},
		{"userinfo", func(c *Config) { c.RelayURL = "https://x@example.com" }},
		{"query", func(c *Config) { c.RelayURL = safe + "?secret=example" }},
		{"IP", func(c *Config) { c.RelayURL = "https://127.0.0.1" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			cfg.DashboardTerminal = true
			tc.alter(&cfg)
			if _, err := New(cfg, nil); cfg.DashboardTerminal && err == nil {
				t.Error("unsafe startup allowed")
			}
			a, err := New(base, nil)
			if err != nil {
				t.Fatal(err)
			}
			a.Config = cfg
			var conn terminalConnection
			conn.allowed.Store(true)
			defer conn.close()
			if terminalCall(t, a, &conn, open).OK {
				t.Fatal("unexpected shell")
			}
		})
	}
	base.DashboardTerminal = true
	a, err := New(base, nil)
	if elevatedAgent() {
		if err == nil {
			t.Fatal("privileged agent enabled")
		}
	} else if err != nil || a.httpClient == nil || a.httpClient.CheckRedirect == nil {
		t.Fatalf("TLS redirect policy missing: %v", err)
	}
}

func TestOwnerTerminalIsolatedFromClients(t *testing.T) {
	if elevatedAgent() {
		t.Skip("elevated runner covers policy rejection and native console separately")
	}
	cfg := Config{AllowedRoots: []string{t.TempDir()}, DashboardTerminal: true, RelayURL: "https://relay.example:9443"}
	a, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	var conn terminalConnection
	defer conn.close()
	open := protocol.TerminalRequest{ID: "test-session", Op: "open", Cols: 80, Rows: 24}
	if terminalCall(t, a, &conn, open).OK {
		t.Fatal("opened before private relay welcome")
	}
	conn.allowed.Store(true)
	if !terminalCall(t, a, &conn, open).OK {
		t.Fatal("open")
	}
	if terminalCall(t, a, &conn, open).OK {
		t.Fatal("opened twice")
	}
	if len(a.exec.Sessions.List()) != 0 || len(a.exec.Sessions.Snapshot()) != 0 {
		t.Fatal("leaked to MCP sessions")
	}
	for _, typ := range []string{protocol.TypeSessionRead, protocol.TypeSessionWrite, protocol.TypeSessionKill} {
		msg := protocol.Message{Type: typ, Payload: protocol.Encode(protocol.SessionWrite{ID: open.ID, Data: "exit\r"})}
		if protocol.Failed(a.dispatch(t.Context(), &conn, msg).Payload) == nil {
			t.Fatalf("client RPC %s reached owner console", typ)
		}
	}
	var other terminalConnection
	other.allowed.Store(true)
	if terminalCall(t, a, &other, protocol.TerminalRequest{Op: "poll", ID: open.ID}).OK {
		t.Fatal("new connection inherited console")
	}
	req := protocol.TerminalRequest{Op: "poll", ID: open.ID}
	if !terminalCall(t, a, &conn, req).OK {
		t.Fatal("missing console after client RPCs")
	}
	req.ID = "wrong"
	if terminalCall(t, a, &conn, req).OK {
		t.Fatal("wrong terminal")
	}
	req.ID = open.ID
	conn.close()
	if terminalCall(t, a, &conn, req).OK || terminalCall(t, a, &conn, open).OK {
		t.Fatal("accepted work after disconnect")
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if protocol.Failed(a.dispatch(cancelled, &other, protocol.Message{Type: protocol.TypeOwnerTerminal, Payload: protocol.Encode(open)}).Payload) == nil {
		t.Fatal("opened after cancellation")
	}
}

func TestDashboardShellIO(t *testing.T) {
	// Exercise native PTY/ConPTY even when hosted CI itself runs elevated.
	// No network listener, external commands or real machine records.
	t.Setenv("FLEET_TEST_SECRET", "PRIVATE_VALUE")
	root := t.TempDir()
	path := filepath.Join(root, "notes.txt")
	var conn terminalConnection
	defer conn.close()
	req := protocol.TerminalRequest{ID: "test-session", Op: "open", Cols: 80, Rows: 24}
	if out := conn.open(root, req); !out.OK {
		t.Fatal("start")
	}
	req.Op = "poll"
	req.Cols, req.Rows = 95, 28
	req.Data = []byte("echo sample >> notes.txt\recho $FLEET_TEST_SECRET\recho Ready\r")
	if runtime.GOOS == "windows" {
		req.Data = []byte("echo sample>>notes.txt\recho %FLEET_TEST_SECRET%\recho Ready\r")
	}
	req.Seq = 2
	if conn.poll(req).OK {
		t.Fatal("skipped input sequence")
	}
	req.Seq = 1
	if !conn.poll(req).OK || !conn.poll(req).OK {
		t.Fatal("input or retransmission failed")
	}
	req.Seq = 0
	req.Data = nil
	req.Cols, req.Rows = 0, 0
	var output []byte
	deadline := time.Now().Add(10 * time.Second)
	for {
		out := conn.poll(req)
		if !out.OK {
			t.Fatal("output")
		}
		req.Offset = out.Next
		output = append(output, out.Data...)
		if bytes.Contains(output, []byte("Ready")) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing output")
		}
		time.Sleep(20 * time.Millisecond)
	}
	req.Seq = 2
	req.Data = []byte("exit 7\r")
	if !conn.poll(req).OK {
		t.Fatal("exit input")
	}
	req.Seq = 0
	req.Data = nil
	for {
		out := conn.poll(req)
		if !out.OK {
			t.Fatal("final output")
		}
		req.Offset = out.Next
		output = append(output, out.Data...)
		if out.Status != "running" {
			if out.ExitCode == nil || *out.ExitCode != 7 {
				t.Fatal("missing exit status")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("exit timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	b, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(b)) != "sample" {
		t.Fatal("input was replayed or wrong initial folder")
	}
	if bytes.Contains(output, []byte("PRIVATE_VALUE")) {
		t.Fatal("inherited a secret")
	}
}

func TestDashboardTerminalTimeouts(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct{ idle, seen, lifetime time.Duration }{
		{limits.TerminalIdle, 0, 0}, {0, limits.TerminalDisconnect, 0}, {0, 0, limits.TerminalLifetime},
	} {
		tm := &activeTerminal{lastInput: now.Add(-tc.idle), lastSeen: now.Add(-tc.seen), opened: now.Add(-tc.lifetime)}
		if !tm.expired(now) || tm.expired(now.Add(-time.Millisecond)) {
			t.Fatal("wrong expiry boundary")
		}
	}
}

func TestTerminalByteOffsetsPreserveSplitCharacters(t *testing.T) {
	var b byteBuf
	b.append([]byte("aμb"))
	x, n := b.raw(0, 2)
	y, next := b.raw(n, 20)
	if next != 4 || string(append(x, y...)) != "aμb" {
		t.Fatal("split UTF-8 corrupted")
	}
}

func TestOwnerTerminalNativeDisconnectAndIsolation(t *testing.T) {
	// Exercise the native table directly on every OS, even on CI machines whose
	// elevated account must refuse the network-facing opt-in. No socket is open.
	root := t.TempDir()
	a, err := New(Config{AllowedRoots: []string{root}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	open := protocol.TerminalRequest{ID: "temporary", Op: "open", Cols: 80, Rows: 24}
	var first, second terminalConnection
	defer first.close()
	defer second.close()
	if !first.open(root, open).OK {
		t.Fatal("first console")
	}
	if len(a.exec.Sessions.Snapshot()) != 0 {
		t.Fatal("owner console in reconnect snapshot")
	}
	for _, rpc := range []string{protocol.TypeSessionRead, protocol.TypeSessionWrite, protocol.TypeSessionKill} {
		msg := protocol.Message{Type: rpc, Payload: protocol.Encode(protocol.SessionWrite{ID: open.ID, Data: "exit\r"})}
		if protocol.Failed(a.dispatch(t.Context(), &first, msg).Payload) == nil {
			t.Fatalf("client %s reached owner console", rpc)
		}
	}
	poll := protocol.TerminalRequest{ID: open.ID, Op: "poll"}
	if !first.poll(poll).OK || second.poll(poll).OK {
		t.Fatal("wrong connection")
	}
	first.close()
	if first.poll(poll).OK || first.open(root, open).OK || second.poll(poll).OK {
		t.Fatal("reconnect retained a shell")
	}
	open.ID = "fresh"
	if !second.open(root, open).OK {
		t.Fatal("new connection could not open its own shell")
	}
	second.mu.Lock()
	sess := second.active
	sess.lastSeen = time.Now().Add(-limits.TerminalDisconnect)
	second.mu.Unlock()
	if second.poll(protocol.TerminalRequest{ID: open.ID, Op: "poll"}).OK {
		t.Fatal("expired console revived by poll")
	}
	select {
	case <-sess.done:
	case <-time.After(3 * time.Second):
		t.Fatal("independent agent watchdog did not run")
	}
	sess.sessions.mu.Lock()
	done := sess.sessions.all[open.ID].done
	sess.sessions.mu.Unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("orphan process after expiry")
	}
}
