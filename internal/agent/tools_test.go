package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/sandbox"
)

type rejector struct{}

func (rejector) Approve(context.Context, Request) error {
	return errors.New("denied by test")
}

func testExec(t *testing.T, root string) *Executor {
	t.Helper()
	return &Executor{
		Policy: sandbox.Policy{Roots: []string{root}}.WithDefaults(),
		Jobs:   NewJobs(),
	}
}

func TestExecutorSandboxAndEdit(t *testing.T) {
	root := t.TempDir()
	e := testExec(t, root)
	ctx := context.Background()
	if _, err := e.Exec(ctx, "write_file", map[string]any{
		"path":    "note.txt",
		"content": "alpha beta",
	}); err != nil {
		t.Fatal(err)
	}
	got, err := e.Exec(ctx, "read_file", map[string]any{"path": "note.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "alpha beta") {
		t.Fatalf("read %q", got)
	}
	if _, err := e.Exec(ctx, "edit_file", map[string]any{
		"path":       "note.txt",
		"old_string": "beta",
		"new_string": "gamma",
	}); err != nil {
		t.Fatal(err)
	}
	got, err = e.Exec(ctx, "read_file", map[string]any{"path": "note.txt"})
	if err != nil || !strings.Contains(got, "alpha gamma") {
		t.Fatalf("after edit %q %v", got, err)
	}
	if _, err := e.Exec(ctx, "read_file", map[string]any{"path": filepath.Join(root, "..", "outside.txt")}); err == nil {
		t.Fatal("traversal was accepted")
	}
	if _, err := e.Exec(ctx, "write_file", map[string]any{
		"path":    filepath.Join(".ssh", "id_rsa"),
		"content": "nope",
	}); err == nil {
		t.Fatal("denylist was bypassed")
	}
}

func TestApprovalBlocksWrite(t *testing.T) {
	root := t.TempDir()
	e := testExec(t, root)
	e.RequireApproval = true
	e.Approver = rejector{}
	if _, err := e.Exec(context.Background(), "write_file", map[string]any{
		"path":    "a.txt",
		"content": "x",
	}); err == nil {
		t.Fatal("write was not gated")
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file exists after denied write: %v", err)
	}
}

func TestSearchDoesNotUseAShell(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := testExec(t, root)
	// This pattern is a valid regular expression and would create a file if it
	// were interpolated into a shell command.
	pattern := "hello; touch poked"
	out, err := e.Exec(context.Background(), "search_files", map[string]any{
		"path":    root,
		"pattern": pattern,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "no matches") && !strings.Contains(out, "(no matches)") {
		// rg and the walker both report no matches. Either wording is fine
		// as long as the shell did not run.
		if _, statErr := os.Stat(filepath.Join(root, "poked")); statErr == nil {
			t.Fatal("search invoked a shell")
		}
	}
	if _, err := os.Stat(filepath.Join(root, "poked")); err == nil {
		t.Fatal("search invoked a shell")
	}
	found, err := e.Exec(context.Background(), "search_files", map[string]any{
		"path":    root,
		"pattern": "hello",
		"glob":    "*.txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(found, "hello") {
		t.Fatalf("search missed the file: %q", found)
	}
}

func TestRunCommand(t *testing.T) {
	root := t.TempDir()
	e := testExec(t, root)
	out, err := e.Exec(context.Background(), "run_command", map[string]any{
		"command": "echo fleet-cmd-marker",
		"cwd":     root,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "fleet-cmd-marker") {
		t.Fatalf("output %q", out)
	}
	if _, err := e.Exec(context.Background(), "run_command", map[string]any{
		"command": "echo nope",
		"cwd":     filepath.Join(root, ".."),
	}); err == nil {
		t.Fatal("command cwd escaped the root")
	}
}

func TestSearchDenylist(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"id_rsa":         "SECRET_MARKER\n",
		"server.key":     "SECRET_MARKER\n",
		"cert.pem":       "SECRET_MARKER\n",
		"app.keystore":   "SECRET_MARKER\n",
		"sub/nested.key": "SECRET_MARKER\n",
		"notes.txt":      "SECRET_MARKER\n",
	}
	for rel, body := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	pol := sandbox.Policy{Roots: []string{root}, Denylist: []string{"*.keystore"}}.WithDefaults()
	ctx := context.Background()

	assertFiltered := func(t *testing.T, label, out string) {
		t.Helper()
		if !strings.Contains(out, "notes.txt:1:SECRET_MARKER") {
			t.Fatalf("%s missed allowed file: %q", label, out)
		}
		for _, denied := range []string{"id_rsa", "server.key", "cert.pem", "app.keystore", "nested.key"} {
			if strings.Contains(out, denied) {
				t.Fatalf("%s leaked denied file %s: %q", label, denied, out)
			}
		}
	}

	walkOut, err := searchWalk(ctx, pol, root, "SECRET_MARKER", "")
	if err != nil {
		t.Fatalf("searchWalk: %v", err)
	}
	assertFiltered(t, "searchWalk", walkOut)

	if _, err := exec.LookPath("rg"); err == nil {
		rgOut, err := searchRG(ctx, pol, root, "SECRET_MARKER", "")
		if err != nil {
			t.Fatalf("searchRG: %v", err)
		}
		assertFiltered(t, "searchRG", rgOut)

		// Caller glob matching a denied extension must not bypass the denylist.
		keyOnly, err := searchRG(ctx, pol, root, "SECRET_MARKER", "*.key")
		if err != nil {
			t.Fatalf("searchRG *.key: %v", err)
		}
		if keyOnly != "(no matches)" {
			t.Fatalf("searchRG *.key leaked: %q", keyOnly)
		}
	}

	e := &Executor{Policy: pol, Jobs: NewJobs()}
	execOut, err := e.Exec(ctx, "search_files", map[string]any{
		"path":    root,
		"pattern": "SECRET_MARKER",
	})
	if err != nil {
		t.Fatalf("search_files: %v", err)
	}
	assertFiltered(t, "search_files", execOut)
}

func TestSearchRGIgnoresRipgrepConfig(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg not installed")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("CFG_MARKER\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "ripgreprc")
	if err := os.WriteFile(cfgPath, []byte("--no-filename\n--json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RIPGREP_CONFIG_PATH", cfgPath)

	pol := sandbox.Policy{Roots: []string{root}}.WithDefaults()
	out, err := searchRG(context.Background(), pol, root, "CFG_MARKER", "")
	if err != nil {
		t.Fatalf("searchRG with RIPGREP_CONFIG_PATH: %v", err)
	}
	if !strings.Contains(out, "note.txt:1:CFG_MARKER") {
		t.Fatalf("unexpected output: %q", out)
	}
}

type recordingRejector struct {
	reqs []Request
}

func (r *recordingRejector) Approve(_ context.Context, req Request) error {
	r.reqs = append(r.reqs, req)
	return errors.New("denied by test")
}

func TestBrowserAndComputerDisabledByDefault(t *testing.T) {
	e := testExec(t, t.TempDir())
	ctx := context.Background()

	cases := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"browser", map[string]any{"action": "snapshot"}, "browser tool is disabled"},
		{"computer_screenshot", map[string]any{}, "computer use is disabled"},
		{"computer_action", map[string]any{"action": "click", "x": 10, "y": 20}, "computer use is disabled"},
	}
	for _, tc := range cases {
		_, err := e.ExecResult(ctx, tc.tool, tc.args)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want %q", tc.tool, err, tc.want)
		}
	}
}

func TestBrowserAndComputerApprovalGating(t *testing.T) {
	ctx := context.Background()
	e := testExec(t, t.TempDir())
	b := newMockBrowser(t, []string{"http://127.0.0.1:3000"}, nil)
	defer b.Close()
	e.Browser = b
	e.Computer = &Computer{
		captureFn: func(context.Context, ComputerScreenshotRequest) (screenCapture, error) {
			return screenCapture{Data: []byte{0xFF, 0xD8, 0xFF, 0xD9}, MIME: "image/jpeg", Width: 10, Height: 10}, nil
		},
		actionFn: func(context.Context, ComputerActionRequest) error { return nil },
	}
	rec := &recordingRejector{}
	e.RequireApproval = true
	e.Approver = rec

	blocked := []struct {
		tool   string
		args   map[string]any
		secret string
	}{
		{"computer_screenshot", map[string]any{"display": 0}, ""},
		{"computer_action", map[string]any{"action": "type", "text": "desktop-secret-pw"}, "desktop-secret-pw"},
		{"browser", map[string]any{"action": "goto", "url": "http://127.0.0.1:3000/app?token=query-secret#frag"}, "query-secret"},
		{"browser", map[string]any{"action": "click", "selector": "#submit"}, ""},
		{"browser", map[string]any{"action": "fill", "selector": "#pw", "text": "browser-secret-pw"}, "browser-secret-pw"},
		{"browser", map[string]any{"action": "press", "key": "Enter"}, ""},
		{"browser", map[string]any{"action": "back"}, ""},
		{"browser", map[string]any{"action": "reload"}, ""},
	}
	for _, tc := range blocked {
		before := len(rec.reqs)
		_, err := e.ExecResult(ctx, tc.tool, tc.args)
		if err == nil || !strings.Contains(err.Error(), "denied by test") {
			t.Fatalf("%s %v: err = %v, want approval denial", tc.tool, tc.args, err)
		}
		if len(rec.reqs) != before+1 {
			t.Fatalf("%s %v: approver not invoked", tc.tool, tc.args)
		}
		detail := rec.reqs[len(rec.reqs)-1].Detail
		if tc.secret != "" && strings.Contains(detail, tc.secret) {
			t.Fatalf("%s approval detail leaked secret %q: %q", tc.tool, tc.secret, detail)
		}
		if tc.tool == "browser" && tc.args["action"] == "goto" {
			if strings.Contains(detail, "frag") {
				t.Fatalf("browser goto detail leaked fragment: %q", detail)
			}
			if !strings.Contains(detail, "http://127.0.0.1:3000/app") {
				t.Fatalf("browser goto detail missing sanitized URL: %q", detail)
			}
		}
	}

	// Invalid/disallowed requests must fail validation BEFORE prompting the approver.
	invalidBefore := len(rec.reqs)
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"browser", map[string]any{"action": "goto", "url": "https://evil.example/"}},
		{"browser", map[string]any{"action": "goto", "url": "http://user:pass@127.0.0.1:3000/app"}},
		{"browser", map[string]any{"action": "eval"}},
		{"computer_screenshot", map[string]any{"display": -1}},
		{"computer_action", map[string]any{"action": "bogus"}},
	} {
		if _, err := e.ExecResult(ctx, tc.tool, tc.args); err == nil {
			t.Fatalf("%s %v: expected validation error", tc.tool, tc.args)
		}
	}
	if len(rec.reqs) != invalidBefore {
		t.Fatalf("invalid requests triggered approver %d times", len(rec.reqs)-invalidBefore)
	}
	if d := browserApprovalDetail(BrowserRequest{Action: "goto", URL: "http://user:pass@127.0.0.1:3000/app?k=v#f"}); strings.Contains(d, "user") || strings.Contains(d, "pass") || strings.Contains(d, "k=v") || strings.Contains(d, "#f") {
		t.Fatalf("browserApprovalDetail leaked URL parts: %q", d)
	}

	// Read-only browser actions must bypass approval and preserve image bytes.
	before := len(rec.reqs)
	snap, err := e.ExecResult(ctx, "browser", map[string]any{"action": "snapshot"})
	if err != nil || !snap.OK || !strings.Contains(snap.Content, "Hello") {
		t.Fatalf("browser snapshot = (%+v, %v)", snap, err)
	}
	shot, err := e.ExecResult(ctx, "browser", map[string]any{"action": "screenshot"})
	if err != nil || !shot.OK || shot.ImageMIME != "image/jpeg" || len(shot.Image) == 0 {
		t.Fatalf("browser screenshot = (%+v, %v)", shot, err)
	}
	closed, err := e.ExecResult(ctx, "browser", map[string]any{"action": "close"})
	if err != nil || !closed.OK || closed.Content != "browser closed" {
		t.Fatalf("browser close = (%+v, %v)", closed, err)
	}
	if len(rec.reqs) != before {
		t.Fatalf("read-only browser actions triggered %d approval prompts", len(rec.reqs)-before)
	}

	// Computer screenshot returns image bytes when approval is off.
	e.RequireApproval = false
	compShot, err := e.ExecResult(ctx, "computer_screenshot", map[string]any{"display": 0})
	if err != nil || !compShot.OK || compShot.ImageMIME != "image/jpeg" || len(compShot.Image) != 4 {
		t.Fatalf("computer_screenshot = (%+v, %v)", compShot, err)
	}
}
