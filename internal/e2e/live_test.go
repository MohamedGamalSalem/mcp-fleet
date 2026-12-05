//go:build e2e

package e2e

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/oauth"
)

func TestLiveToolsAndOAuth(t *testing.T) {
	base := env(t, "FLEET_E2E_URL")
	both := env(t, "FLEET_E2E_TOKEN")
	one := env(t, "FLEET_E2E_TOKEN_ONE")
	laptop := env(t, "FLEET_E2E_LAPTOP")
	work := env(t, "FLEET_E2E_WORK")
	approval := env(t, "FLEET_E2E_APPROVAL")
	ctx := context.Background()
	s := connect(t, ctx, base, both)
	defer s.Close()

	found := call(t, ctx, s, "search_tools", map[string]any{"query": "git diff"})
	if !strings.Contains(found, `"name": "git_diff"`) || strings.Contains(found, `"name": "run_command"`) {
		t.Fatalf("search_tools %s", found)
	}
	text := call(t, ctx, s, "list_machines", map[string]any{})
	if !strings.Contains(text, "laptop") || !strings.Contains(text, "workstation") || !strings.Contains(text, `"online": true`) {
		t.Fatalf("list_machines %s", text)
	}
	note := filepath.Join(laptop, "note.txt")
	call(t, ctx, s, "write_file", map[string]any{"machine": "laptop", "path": note, "content": "alpha beta"})
	if got := call(t, ctx, s, "read_file", map[string]any{"machine": "laptop", "path": "note.txt"}); !strings.Contains(got, "alpha beta") {
		t.Fatalf("read %s", got)
	}
	call(t, ctx, s, "edit_file", map[string]any{"machine": "laptop", "path": "note.txt", "old_string": "beta", "new_string": "gamma"})
	body, err := os.ReadFile(note)
	if err != nil || string(body) != "alpha gamma" {
		t.Fatalf("edit %q %v", body, err)
	}
	if got := call(t, ctx, s, "list_dir", map[string]any{"machine": "laptop", "path": laptop}); !strings.Contains(got, "note.txt") {
		t.Fatalf("list_dir %s", got)
	}
	if got := call(t, ctx, s, "search_files", map[string]any{"machine": "laptop", "path": laptop, "pattern": "gamma", "glob": "*.txt"}); !strings.Contains(got, "gamma") {
		t.Fatalf("search %s", got)
	}
	if got := call(t, ctx, s, "run_command", map[string]any{"machine": "laptop", "command": "echo fleet-e2e-marker", "cwd": laptop}); !strings.Contains(got, "fleet-e2e-marker") {
		t.Fatalf("run %s", got)
	}
	git := exec.Command("git", "init", "-b", "main")
	git.Dir = laptop
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git init %v %s", err, out)
	}
	if got := call(t, ctx, s, "git_status", map[string]any{"machine": "laptop", "path": laptop}); !strings.Contains(got, "note.txt") {
		t.Fatalf("status %s", got)
	}
	if got := call(t, ctx, s, "git_diff", map[string]any{"machine": "laptop", "path": laptop}); got == "" {
		t.Fatal("empty diff")
	}

	src := filepath.Join(laptop, "blob.bin")
	dst := filepath.Join(work, "blob.bin")
	sum := writeBlob(t, src, 20<<20)
	moved := call(t, ctx, s, "transfer_file", map[string]any{
		"from_machine": "laptop", "to_machine": "workstation",
		"from_path": src, "to_path": dst, "mode": "relay",
	})
	if !strings.Contains(moved, "20971520") {
		t.Fatalf("transfer %s", moved)
	}
	got, err := os.ReadFile(dst)
	if err != nil || len(got) != 20<<20 || sha256.Sum256(got) != sum {
		t.Fatalf("blob len %d err %v", len(got), err)
	}

	started := call(t, ctx, s, "start_job", map[string]any{
		"machine": "laptop", "command": "echo fleet-job-marker; sleep 25", "cwd": laptop,
	})
	jobID := between(t, started, `"job_id": "`, `"`)
	s.Close()
	s2 := connect(t, ctx, base, both)
	defer s2.Close()
	if status := call(t, ctx, s2, "job_status", map[string]any{"job_id": jobID}); !strings.Contains(status, "running") {
		t.Fatalf("job after disconnect %s", status)
	}
	deadline := time.Now().Add(5 * time.Second)
	var logs string
	for time.Now().Before(deadline) {
		logs = call(t, ctx, s2, "job_logs", map[string]any{"job_id": jobID})
		if strings.Contains(logs, "fleet-job-marker") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(logs, "fleet-job-marker") {
		t.Fatalf("logs %s", logs)
	}
	if cancelled := call(t, ctx, s2, "cancel_job", map[string]any{"job_id": jobID}); !strings.Contains(cancelled, "cancelled") {
		t.Fatalf("cancel %s", cancelled)
	}

	narrow := connect(t, ctx, base, one)
	defer narrow.Close()
	if _, err := callErr(ctx, narrow, "run_command", map[string]any{"machine": "workstation", "command": "echo no", "cwd": work}); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("narrow token: %v", err)
	}
	if _, err := callErr(ctx, s2, "read_file", map[string]any{"machine": "laptop", "path": filepath.Join(laptop, "..", "passwd")}); err == nil {
		t.Fatal("traversal accepted")
	}
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(laptop, "escape")
	_ = os.Remove(link)
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if _, err := callErr(ctx, s2, "read_file", map[string]any{"machine": "laptop", "path": link}); err == nil {
		t.Fatal("symlink escape accepted")
	}
	if _, err := callErr(ctx, s2, "write_file", map[string]any{"machine": "laptop", "path": filepath.Join(laptop, ".ssh", "id_rsa"), "content": "nope"}); err == nil {
		t.Fatal("denylist allowed a write")
	}
	for _, cmd := range []string{"sudo -n true", "shutdown -h now", "echo hi && reboot"} {
		msg, err := callErr(ctx, s2, "run_command", map[string]any{"machine": "laptop", "command": cmd, "cwd": laptop})
		if err == nil || !strings.Contains(err.Error(), "blocked by policy") {
			t.Fatalf("policy %s: %v %s", cmd, err, msg)
		}
	}
	if _, err := callErr(ctx, s2, "start_job", map[string]any{"machine": "laptop", "command": "sudo id", "cwd": laptop}); err == nil || !strings.Contains(err.Error(), "blocked by policy") {
		t.Fatalf("start_job sudo: %v", err)
	}
	sessionStarted := call(t, ctx, s2, "start_session", map[string]any{"machine": "laptop", "command": "cat", "cwd": laptop})
	sessionID := between(t, sessionStarted, `"session_id": "`, `"`)
	call(t, ctx, s2, "session_write", map[string]any{"session_id": sessionID, "data": "fleet-pty\n"})
	var sessionOut string
	sessionDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(sessionDeadline) {
		sessionOut = call(t, ctx, s2, "session_read", map[string]any{"session_id": sessionID})
		if strings.Contains(sessionOut, "fleet-pty") {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !strings.Contains(sessionOut, "fleet-pty") {
		t.Fatalf("session %s", sessionOut)
	}
	listed := call(t, ctx, s2, "list_sessions", map[string]any{"machine": "laptop"})
	if !strings.Contains(listed, sessionID) {
		t.Fatalf("list_sessions %s", listed)
	}
	if killed := call(t, ctx, s2, "kill_session", map[string]any{"session_id": sessionID}); !strings.Contains(killed, sessionID) {
		t.Fatalf("kill_session %s", killed)
	}
	if _, err := callErr(ctx, s2, "start_session", map[string]any{"machine": "laptop", "command": "sudo id", "cwd": laptop}); err == nil || !strings.Contains(err.Error(), "blocked by policy") {
		t.Fatalf("start_session sudo: %v", err)
	}

	oauthFlow(t, base, approval)

	if pid := os.Getenv("FLEET_E2E_WORK_PID"); pid != "" {
		signal(t, pid)
		var off error
		for i := 0; i < 25; i++ {
			_, off = callErr(ctx, s2, "run_command", map[string]any{"machine": "workstation", "command": "echo hi", "cwd": work})
			if off != nil && strings.Contains(off.Error(), "offline") {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if off == nil || !strings.Contains(off.Error(), "offline") {
			t.Fatalf("offline: %v", off)
		}
	}
	if pid := os.Getenv("FLEET_E2E_LAPTOP_PID"); pid != "" {
		childFile := filepath.Join(laptop, "child.pid")
		_ = os.Remove(childFile)
		started := call(t, ctx, s2, "start_job", map[string]any{
			"machine": "laptop", "command": "sleep 40 & echo $! > child.pid; sleep 40", "cwd": laptop,
		})
		id := between(t, started, `"job_id": "`, `"`)
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(childFile); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		childRaw, err := os.ReadFile(childFile)
		if err != nil {
			t.Fatal(err)
		}
		child, err := strconv.Atoi(strings.TrimSpace(string(childRaw)))
		if err != nil {
			t.Fatal(err)
		}
		signal(t, pid)
		deadline = time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if !processAlive(child) {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if processAlive(child) {
			t.Fatal("job child still running after SIGTERM")
		}
		status := call(t, ctx, s2, "job_status", map[string]any{"job_id": id})
		if !strings.Contains(status, "cancelled") {
			t.Fatalf("status after SIGTERM %s", status)
		}
	}
}

func processAlive(pid int) bool {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	// The state character sits after the command in parentheses.
	text := string(stat)
	end := strings.LastIndex(text, ")")
	if end < 0 || end+2 >= len(text) {
		return true
	}
	state := text[end+2]
	return state != 'Z' && state != 'X'
}

func signal(t *testing.T, pid string) {
	t.Helper()
	n, err := strconv.Atoi(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(n, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(n, 0); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("pid %s survived SIGTERM", pid)
}

func oauthFlow(t *testing.T, base, approval string) {
	t.Helper()
	resource := strings.TrimRight(base, "/") + "/mcp"
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	reg, _ := json.Marshal(map[string]any{
		"client_name": "e2e", "redirect_uris": []string{"http://127.0.0.1:1111/callback"},
		"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"},
	})
	res, err := http.Post(base+"/register", "application/json", strings.NewReader(string(reg)))
	if err != nil {
		t.Fatal(err)
	}
	var client map[string]any
	if err := json.NewDecoder(res.Body).Decode(&client); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("register %d %v", res.StatusCode, client)
	}
	clientID, _ := client["client_id"].(string)
	verifier := pkceVerifier(t)
	q := url.Values{
		"response_type": {"code"}, "client_id": {clientID},
		"redirect_uri": {"http://127.0.0.1:2222/callback"}, "code_challenge": {oauth.S256Challenge(verifier)},
		"code_challenge_method": {"S256"}, "resource": {resource}, "state": {"e2e"},
	}
	page, err := http.Get(base + "/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	html, _ := io.ReadAll(page.Body)
	page.Body.Close()
	requestID := between(t, string(html), `name="request" value="`, `"`)
	form := url.Values{"request": {requestID}, "code": {approval}, "grant": {"laptop:read"}}
	consent, err := noRedirect.PostForm(base+"/authorize", form)
	if err != nil {
		t.Fatal(err)
	}
	consent.Body.Close()
	loc, err := url.Parse(consent.Header.Get("Location"))
	if err != nil || loc.Port() != "2222" {
		t.Fatalf("redirect %v %v", consent.Header.Get("Location"), err)
	}
	tokRes, err := http.PostForm(base+"/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")},
		"redirect_uri": {"http://127.0.0.1:2222/callback"}, "client_id": {clientID},
		"code_verifier": {verifier}, "resource": {resource},
	})
	if err != nil {
		t.Fatal(err)
	}
	var tok map[string]any
	if err := json.NewDecoder(tokRes.Body).Decode(&tok); err != nil {
		t.Fatal(err)
	}
	tokRes.Body.Close()
	access, _ := tok["access_token"].(string)
	refresh, _ := tok["refresh_token"].(string)
	if access == "" || refresh == "" {
		t.Fatalf("tokens %v", tok)
	}
	ctx := context.Background()
	session := connect(t, ctx, base, access)
	if listed := call(t, ctx, session, "list_machines", map[string]any{}); !strings.Contains(listed, "laptop") {
		t.Fatalf("oauth list %s", listed)
	}
	session.Close()
	ref, err := http.PostForm(base+"/token", url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID}, "resource": {resource},
	})
	if err != nil {
		t.Fatal(err)
	}
	var rotated map[string]any
	if err := json.NewDecoder(ref.Body).Decode(&rotated); err != nil {
		t.Fatal(err)
	}
	ref.Body.Close()
	if rotated["refresh_token"] == refresh || rotated["access_token"] == "" {
		t.Fatalf("rotation %v", rotated)
	}
	reuse, err := http.PostForm(base+"/token", url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID}, "resource": {resource},
	})
	if err != nil {
		t.Fatal(err)
	}
	reuseBody, _ := io.ReadAll(reuse.Body)
	reuse.Body.Close()
	if reuse.StatusCode != http.StatusBadRequest || !strings.Contains(string(reuseBody), "invalid_grant") {
		t.Fatalf("reuse %d %s", reuse.StatusCode, reuseBody)
	}
	rev, err := http.PostForm(base+"/revoke", url.Values{"token": {rotated["refresh_token"].(string)}, "client_id": {clientID}})
	if err != nil {
		t.Fatal(err)
	}
	rev.Body.Close()
	if rev.StatusCode != http.StatusOK {
		t.Fatalf("revoke %d", rev.StatusCode)
	}
}

func connect(t *testing.T, ctx context.Context, base, token string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "0"}, nil)
	s, err := c.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: strings.TrimRight(base, "/") + "/mcp",
		HTTPClient: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			r = r.Clone(r.Context())
			r.Header.Set("Authorization", "Bearer "+token)
			return http.DefaultTransport.RoundTrip(r)
		})},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func call(t *testing.T, ctx context.Context, s *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	text, err := callErr(ctx, s, name, args)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return text
}

func callErr(ctx context.Context, s *mcp.ClientSession, name string, args map[string]any) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	res, err := s.CallTool(cctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	if res.IsError {
		return b.String(), errString(b.String())
	}
	return b.String(), nil
}

type errString string

func (e errString) Error() string { return string(e) }

func between(t *testing.T, s, a, b string) string {
	t.Helper()
	i := strings.Index(s, a)
	if i < 0 {
		t.Fatalf("missing %q in %s", a, s)
	}
	s = s[i+len(a):]
	j := strings.Index(s, b)
	if j < 0 {
		t.Fatalf("missing end in %s", s)
	}
	return s[:j]
}

func writeBlob(t *testing.T, path string, n int) [32]byte {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	buf := make([]byte, 1<<20)
	h := sha256.New()
	for n > 0 {
		chunk := len(buf)
		if chunk > n {
			chunk = n
		}
		if _, err := f.Write(buf[:chunk]); err != nil {
			t.Fatal(err)
		}
		_, _ = h.Write(buf[:chunk])
		n -= chunk
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func pkceVerifier(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

func env(t *testing.T, key string) string {
	t.Helper()
	v := os.Getenv(key)
	if v == "" {
		t.Fatal(key + " is required")
	}
	return v
}
