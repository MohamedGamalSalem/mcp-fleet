package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/relay"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestRelayAndAgentThroughMCP(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	codeBox, err := st.CreateEnrollment("box", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	codeOther, err := st.CreateEnrollment("other", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := st.CreateToken("cursor", []string{"box", "other"})
	if err != nil {
		t.Fatal(err)
	}
	limited, _, err := st.CreateToken("narrow", []string{"other"})
	if err != nil {
		t.Fatal(err)
	}

	srv := relay.New(st, nil)
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)

	boxRoot := t.TempDir()
	otherRoot := t.TempDir()
	if _, cred, err := agent.EnrollRemote(context.Background(), httpSrv.URL, codeBox, "box"); err != nil {
		t.Fatal(err)
	} else {
		startAgent(t, httpSrv.URL, "box", cred, boxRoot)
	}
	if _, cred, err := agent.EnrollRemote(context.Background(), httpSrv.URL, codeOther, "other"); err != nil {
		t.Fatal(err)
	} else {
		startAgent(t, httpSrv.URL, "other", cred, otherRoot)
	}

	session := connectMCP(t, httpSrv.URL, raw)
	defer session.Close()

	t.Run("list", func(t *testing.T) {
		text := callOK(t, session, "list_machines", map[string]any{})
		if !strings.Contains(text, "box") || !strings.Contains(text, `"online": true`) {
			t.Fatalf("list_machines: %s", text)
		}
	})

	t.Run("files", func(t *testing.T) {
		callOK(t, session, "write_file", map[string]any{
			"machine": "box",
			"path":    filepath.Join(boxRoot, "note.txt"),
			"content": "alpha beta",
		})
		got := callOK(t, session, "read_file", map[string]any{
			"machine": "box",
			"path":    "note.txt",
		})
		if !strings.Contains(got, "alpha beta") {
			t.Fatalf("read: %s", got)
		}
		callOK(t, session, "edit_file", map[string]any{
			"machine":    "box",
			"path":       "note.txt",
			"old_string": "beta",
			"new_string": "gamma",
		})
		got = callOK(t, session, "read_file", map[string]any{
			"machine": "box",
			"path":    filepath.Join(boxRoot, "note.txt"),
		})
		if !strings.Contains(got, "alpha gamma") {
			t.Fatalf("after edit: %s", got)
		}
		listing := callOK(t, session, "list_dir", map[string]any{
			"machine": "box",
			"path":    boxRoot,
		})
		if !strings.Contains(listing, "note.txt") {
			t.Fatalf("list: %s", listing)
		}
		found := callOK(t, session, "search_files", map[string]any{
			"machine": "box",
			"path":    boxRoot,
			"pattern": "gamma",
		})
		if !strings.Contains(found, "gamma") {
			t.Fatalf("search: %s", found)
		}
		if _, err := callErr(t, session, "read_file", map[string]any{
			"machine": "box",
			"path":    filepath.Join(boxRoot, "..", "passwd"),
		}); err == nil {
			t.Fatal("expected traversal to fail")
		}
	})

	t.Run("command", func(t *testing.T) {
		out := callOK(t, session, "run_command", map[string]any{
			"machine": "box",
			"command": "echo fleet-mcp-marker",
			"cwd":     boxRoot,
		})
		if !strings.Contains(out, "fleet-mcp-marker") {
			t.Fatalf("command: %s", out)
		}
	})

	t.Run("git", func(t *testing.T) {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git is not installed")
		}
		cmd := exec.Command("git", "init")
		cmd.Dir = boxRoot
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, out)
		}
		status := callOK(t, session, "git_status", map[string]any{
			"machine": "box",
			"path":    boxRoot,
		})
		if !strings.Contains(status, "note.txt") && !strings.Contains(strings.ToLower(status), "branch") {
			t.Fatalf("git status: %s", status)
		}
		diff := callOK(t, session, "git_diff", map[string]any{
			"machine": "box",
			"path":    boxRoot,
		})
		if diff == "" {
			t.Fatal("empty diff result")
		}
	})

	t.Run("jobs", func(t *testing.T) {
		started := callOK(t, session, "start_job", map[string]any{
			"machine": "box",
			"command": "echo fleet-job-marker",
			"cwd":     boxRoot,
		})
		id := jobID(t, started)
		deadline := time.Now().Add(8 * time.Second)
		var logs string
		for {
			logs = callOK(t, session, "job_logs", map[string]any{"job_id": id})
			if strings.Contains(logs, "fleet-job-marker") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("logs: %s", logs)
			}
			time.Sleep(30 * time.Millisecond)
		}
		status := callOK(t, session, "job_status", map[string]any{"job_id": id})
		if !strings.Contains(status, "completed") && !strings.Contains(status, "running") {
			t.Fatalf("status: %s", status)
		}

		long := "sleep 30"
		if runtime.GOOS == "windows" {
			long = "ping -n 30 127.0.0.1"
		}
		started = callOK(t, session, "start_job", map[string]any{
			"machine": "box",
			"command": long,
			"cwd":     boxRoot,
		})
		longID := jobID(t, started)
		time.Sleep(150 * time.Millisecond)
		cancelled := callOK(t, session, "cancel_job", map[string]any{"job_id": longID})
		if !strings.Contains(cancelled, "cancelled") {
			t.Fatalf("cancel: %s", cancelled)
		}
	})

	t.Run("transfer", func(t *testing.T) {
		src := filepath.Join(boxRoot, "payload.txt")
		if err := os.WriteFile(src, []byte("from-box-to-other"), 0o644); err != nil {
			t.Fatal(err)
		}
		out := callOK(t, session, "transfer_file", map[string]any{
			"from_machine": "box",
			"to_machine":   "other",
			"from_path":    src,
			"to_path":      filepath.Join(otherRoot, "payload.txt"),
			"mode":         "relay",
		})
		if !strings.Contains(out, "copied") {
			t.Fatalf("transfer: %s", out)
		}
		got, err := os.ReadFile(filepath.Join(otherRoot, "payload.txt"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "from-box-to-other" {
			t.Fatalf("copied bytes %q", got)
		}
		if _, err := callErr(t, session, "transfer_file", map[string]any{
			"from_machine": "box",
			"to_machine":   "other",
			"from_path":    src,
			"to_path":      filepath.Join(otherRoot, "nope.txt"),
			"mode":         "p2p",
		}); err == nil {
			t.Fatal("p2p mode was accepted")
		}
	})

	t.Run("session", func(t *testing.T) {
		command := "cat"
		if runtime.GOOS == "windows" {
			command = "echo fleet-pty-session"
		}
		started := callOK(t, session, "start_session", map[string]any{
			"machine": "box",
			"command": command,
			"cwd":     boxRoot,
		})
		id := sessionID(t, started)
		listed := callOK(t, session, "list_sessions", map[string]any{"machine": "box"})
		if !strings.Contains(listed, id) {
			t.Fatalf("list %s", listed)
		}
		if runtime.GOOS == "windows" {
			waitSession(t, session, id, "fleet-pty-session")
			return
		}
		callOK(t, session, "session_write", map[string]any{"session_id": id, "data": "fleet-pty\n"})
		waitSession(t, session, id, "fleet-pty")
		killed := callOK(t, session, "kill_session", map[string]any{"session_id": id})
		if !strings.Contains(killed, id) {
			t.Fatalf("kill %s", killed)
		}
	})

	t.Run("scope", func(t *testing.T) {
		narrow := connectMCP(t, httpSrv.URL, limited)
		defer narrow.Close()
		if _, err := callErr(t, narrow, "run_command", map[string]any{
			"machine": "box",
			"command": "echo no",
			"cwd":     boxRoot,
		}); err == nil {
			t.Fatal("narrow token was allowed to use box")
		}
	})

	t.Run("policy", func(t *testing.T) {
		for _, cmd := range []string{"sudo -n true", "shutdown -h now", "echo hi && reboot"} {
			msg, err := callErr(t, session, "run_command", map[string]any{
				"machine": "box",
				"command": cmd,
				"cwd":     boxRoot,
			})
			if err == nil || !strings.Contains(err.Error(), "blocked by policy") {
				t.Fatalf("%s: %v %s", cmd, err, msg)
			}
		}
		if _, err := callErr(t, session, "start_job", map[string]any{
			"machine": "box",
			"command": "sudo id",
			"cwd":     boxRoot,
		}); err == nil || !strings.Contains(err.Error(), "blocked by policy") {
			t.Fatalf("start_job sudo: %v", err)
		}
		if _, err := callErr(t, session, "start_session", map[string]any{
			"machine": "box",
			"command": "sudo -n true",
			"cwd":     boxRoot,
		}); err == nil || !strings.Contains(err.Error(), "blocked by policy") {
			t.Fatalf("start_session sudo: %v", err)
		}
		out := callOK(t, session, "run_command", map[string]any{
			"machine": "box",
			"command": "echo sudo",
			"cwd":     boxRoot,
		})
		if !strings.Contains(out, "sudo") {
			t.Fatalf("echo sudo: %s", out)
		}
	})

	t.Run("audit", func(t *testing.T) {
		rows, err := st.ListAudit(store.AuditFilter{Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		var sawWrite, sawCommand, sawBlock bool
		for _, row := range rows {
			if strings.Contains(row.Args, "alpha beta") || strings.Contains(row.Args, "alpha gamma") || strings.Contains(row.Args, raw) {
				t.Fatalf("audit stored a secret or file body: %s", row.Args)
			}
			if row.Tool == "write_file" && row.OK && row.TokenName == "cursor" && strings.Contains(row.Args, "[redacted]") {
				sawWrite = true
			}
			if row.Tool == "run_command" && row.OK && row.Machine == "box" && row.TokenName == "cursor" {
				sawCommand = true
			}
			if row.Tool == "run_command" && !row.OK && strings.Contains(row.Error, "blocked by policy") {
				sawBlock = true
			}
		}
		if !sawWrite || !sawCommand || !sawBlock {
			t.Fatalf("audit write=%v command=%v block=%v rows=%d", sawWrite, sawCommand, sawBlock, len(rows))
		}
	})

	t.Run("revoke", func(t *testing.T) {
		if err := st.RevokeToken("cursor"); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name:      "list_machines",
			Arguments: map[string]any{},
		})
		if err == nil {
			t.Fatal("revoked token was still accepted")
		}
	})
}

func startAgent(t *testing.T, relayURL, name, cred, root string) {
	t.Helper()
	ag, err := agent.New(agent.Config{
		RelayURL:     relayURL,
		Name:         name,
		Credential:   cred,
		AllowedRoots: []string{root},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = ag.Run(ctx) }()
	select {
	case <-ag.Ready():
	case <-time.After(5 * time.Second):
		t.Fatalf("agent %s did not connect", name)
	}
}

func connectMCP(t *testing.T, base, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "fleet-integration", Version: "0.1.0"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: base + "/mcp",
		HTTPClient: &http.Client{Transport: bearerTripper{
			base:  http.DefaultTransport,
			token: token,
		}},
	}, nil)
	if err != nil {
		t.Fatalf("mcp connect: %v", err)
	}
	return session
}

type bearerTripper struct {
	base  http.RoundTripper
	token string
}

func (b bearerTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}

func callOK(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	text, err := callErr(t, session, name, args)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return text
}

func callErr(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "", err
	}
	text := textOf(res)
	if res.IsError {
		return text, errTool(text)
	}
	return text, nil
}

type errTool string

func (e errTool) Error() string { return string(e) }

func textOf(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

func jobID(t *testing.T, body string) string {
	t.Helper()
	const key = `"job_id": "`
	i := strings.Index(body, key)
	if i < 0 {
		t.Fatalf("no job id in %s", body)
	}
	rest := body[i+len(key):]
	j := strings.Index(rest, `"`)
	if j < 0 {
		t.Fatalf("bad job id in %s", body)
	}
	return rest[:j]
}

func sessionID(t *testing.T, body string) string {
	t.Helper()
	const key = `"session_id": "`
	i := strings.Index(body, key)
	if i < 0 {
		t.Fatalf("no session id in %s", body)
	}
	rest := body[i+len(key):]
	j := strings.Index(rest, `"`)
	if j < 0 {
		t.Fatalf("bad session id in %s", body)
	}
	return rest[:j]
}

func waitSession(t *testing.T, session *mcp.ClientSession, id, needle string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		last = callOK(t, session, "session_read", map[string]any{"session_id": id})
		if strings.Contains(last, needle) {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("session output %s", last)
}
