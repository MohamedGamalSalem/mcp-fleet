package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
)

func TestBrowserActionNeedsApproval(t *testing.T) {
	needApproval := []string{"goto", "click", "fill", "press", "back", "reload"}
	for _, a := range needApproval {
		if !BrowserActionNeedsApproval(a) {
			t.Errorf("BrowserActionNeedsApproval(%q) = false, want true", a)
		}
	}
	noApproval := []string{"snapshot", "screenshot", "close"}
	for _, a := range noApproval {
		if BrowserActionNeedsApproval(a) {
			t.Errorf("BrowserActionNeedsApproval(%q) = true, want false", a)
		}
	}
}

// TestBrowserHelperProcess acts as a cross-platform mock browser worker when
// invoked by tests with FLEET_BROWSER_HELPER=1.
func TestBrowserHelperProcess(t *testing.T) {
	if os.Getenv("FLEET_BROWSER_HELPER") != "1" {
		return
	}
	defer os.Exit(0)

	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	curURL := "about:blank"
	for sc.Scan() {
		var req workerRequest
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			writeHelperResp(workerResponse{OK: false, Error: err.Error()})
			continue
		}
		switch req.Action {
		case "goto":
			curURL = req.URL
			writeHelperResp(workerResponse{
				ID:      req.ID,
				OK:      true,
				Content: fmt.Sprintf(`{"url":%q,"title":"Mock Page"}`, curURL),
			})
		case "snapshot":
			writeHelperResp(workerResponse{
				ID:      req.ID,
				OK:      true,
				Content: fmt.Sprintf(`{"url":%q,"title":"Mock Page","snapshot":"heading \"Hello\""}`, curURL),
			})
		case "screenshot":
			if req.FullPage {
				// Oversized payload > limits.MaxImage to test Go-side size enforcement.
				big := bytes.Repeat([]byte{0xAB}, limits.MaxImage+16)
				writeHelperResp(workerResponse{
					ID:          req.ID,
					OK:          true,
					Content:     fmt.Sprintf(`{"url":%q,"title":"Mock Page"}`, curURL),
					ImageBase64: base64.StdEncoding.EncodeToString(big),
					ImageMIME:   "image/jpeg",
				})
				continue
			}
			jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0xFF, 0xD9}
			writeHelperResp(workerResponse{
				ID:          req.ID,
				OK:          true,
				Content:     fmt.Sprintf(`{"url":%q,"title":"Mock Page"}`, curURL),
				ImageBase64: base64.StdEncoding.EncodeToString(jpeg),
				ImageMIME:   "image/jpeg",
			})
		case "fill":
			if req.Selector == "#fail-secret" {
				writeHelperResp(workerResponse{
					ID:    req.ID,
					OK:    false,
					Error: fmt.Sprintf("locator.fill: failed setting value %q on #fail-secret", req.Text),
				})
				continue
			}
			writeHelperResp(workerResponse{
				ID:      req.ID,
				OK:      true,
				Content: fmt.Sprintf(`{"url":%q,"title":"Mock Page"}`, curURL),
			})
		case "click":
			if req.Selector == "#hang" {
				time.Sleep(10 * time.Second)
			}
			writeHelperResp(workerResponse{
				ID:      req.ID,
				OK:      true,
				Content: fmt.Sprintf(`{"url":%q,"title":"Mock Page"}`, curURL),
			})
		case "press", "back", "reload":
			writeHelperResp(workerResponse{
				ID:      req.ID,
				OK:      true,
				Content: fmt.Sprintf(`{"url":%q,"title":"Mock Page"}`, curURL),
			})
		case "close":
			writeHelperResp(workerResponse{
				ID:      req.ID,
				OK:      true,
				Content: "browser closed",
			})
			return
		default:
			writeHelperResp(workerResponse{
				ID:    req.ID,
				OK:    false,
				Error: "unknown action",
			})
		}
	}
}

func writeHelperResp(resp workerResponse) {
	b, _ := json.Marshal(resp)
	_, _ = os.Stdout.Write(append(b, '\n'))
}

func newMockBrowser(t *testing.T, origins []string, starts *atomic.Int32) *Browser {
	t.Helper()
	b, err := NewBrowser(origins)
	if err != nil {
		t.Fatalf("NewBrowser: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	b.workerCmd = func(proxy *browserProxy) *exec.Cmd {
		if starts != nil {
			starts.Add(1)
		}
		cmd := exec.Command(exe, "-test.run=^TestBrowserHelperProcess$")
		cmd.Env = append(os.Environ(), "FLEET_BROWSER_HELPER=1")
		return cmd
	}
	return b
}

func TestBrowserMockWorker(t *testing.T) {
	if _, err := NewBrowser(nil); err == nil {
		t.Fatal("NewBrowser(nil) succeeded, want error")
	}

	var starts atomic.Int32
	b := newMockBrowser(t, []string{"http://127.0.0.1:3000"}, &starts)
	defer b.Close()

	ctx := context.Background()

	// Validation rejections must happen before spawning any worker.
	badReqs := []BrowserRequest{
		{Action: "eval"},
		{Action: "goto", URL: ""},
		{Action: "goto", URL: "file:///etc/passwd"},
		{Action: "goto", URL: "http://evil.example/"},
		{Action: "goto", URL: "http://user:pass@127.0.0.1:3000/"},
		{Action: "click", Selector: ""},
		{Action: "fill", Selector: ""},
		{Action: "press", Key: ""},
	}
	for _, req := range badReqs {
		if err := b.Validate(req); err == nil {
			t.Errorf("Validate(%+v) succeeded, want validation error", req)
		}
		if _, err := b.Call(ctx, req); err == nil {
			t.Errorf("Call(%+v) succeeded, want validation error", req)
		}
	}
	if starts.Load() != 0 {
		t.Fatalf("worker spawned %d times on invalid requests, want 0", starts.Load())
	}

	// Valid goto.
	res, err := b.Call(ctx, BrowserRequest{Action: "goto", URL: "http://127.0.0.1:3000/dashboard"})
	if err != nil || !res.OK || !strings.Contains(res.Content, "http://127.0.0.1:3000/dashboard") {
		t.Fatalf("goto = (%+v, %v)", res, err)
	}
	if starts.Load() != 1 {
		t.Fatalf("worker starts = %d, want 1", starts.Load())
	}

	// Snapshot reuses running worker.
	res, err = b.Call(ctx, BrowserRequest{Action: "snapshot"})
	if err != nil || !res.OK || !strings.Contains(res.Content, "Hello") {
		t.Fatalf("snapshot = (%+v, %v)", res, err)
	}
	if starts.Load() != 1 {
		t.Fatalf("worker starts = %d, want 1", starts.Load())
	}

	// Valid screenshot returns image bytes and MIME.
	res, err = b.Call(ctx, BrowserRequest{Action: "screenshot"})
	if err != nil || !res.OK {
		t.Fatalf("screenshot = (%+v, %v)", res, err)
	}
	if res.ImageMIME != "image/jpeg" || len(res.Image) < 4 || res.Image[0] != 0xFF || res.Image[1] != 0xD8 {
		t.Fatalf("unexpected screenshot image: mime=%q len=%d", res.ImageMIME, len(res.Image))
	}

	// Oversized screenshot (> limits.MaxImage) is rejected.
	if _, err := b.Call(ctx, BrowserRequest{Action: "screenshot", FullPage: true}); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversized screenshot err = %v, want size cap error", err)
	}

	// Fill error scrubs secret text.
	secret := "s3cr3t-passw0rd-xyz"
	_, err = b.Call(ctx, BrowserRequest{Action: "fill", Selector: "#fail-secret", Text: secret})
	if err == nil {
		t.Fatal("fill on #fail-secret succeeded, want error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("fill error leaked secret: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("fill error missing [REDACTED]: %q", err.Error())
	}

	// Context cancellation kills stuck worker and subsequent call recovers cleanly.
	cancelCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	_, err = b.Call(cancelCtx, BrowserRequest{Action: "click", Selector: "#hang"})
	cancel()
	if err == nil {
		t.Fatal("hung click succeeded, want context deadline error")
	}

	res, err = b.Call(ctx, BrowserRequest{Action: "snapshot"})
	if err != nil || !res.OK {
		t.Fatalf("recovery snapshot after cancel failed: (%+v, %v)", res, err)
	}
	if starts.Load() != 2 {
		t.Fatalf("worker starts after cancel recovery = %d, want 2", starts.Load())
	}

	// Explicit close action stops worker and returns OK.
	res, err = b.Call(ctx, BrowserRequest{Action: "close"})
	if err != nil || !res.OK || res.Content != "browser closed" {
		t.Fatalf("close action = (%+v, %v)", res, err)
	}

	// Close() is idempotent.
	if err := b.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestBrowserIdleReaper(t *testing.T) {
	var starts atomic.Int32
	b := newMockBrowser(t, []string{"http://127.0.0.1:3000"}, &starts)
	b.idleTimeout = 80 * time.Millisecond
	defer b.Close()

	if _, err := b.Call(context.Background(), BrowserRequest{Action: "snapshot"}); err != nil {
		t.Fatalf("first snapshot: %v", err)
	}
	if starts.Load() != 1 {
		t.Fatalf("starts = %d, want 1", starts.Load())
	}

	// Wait past idleTimeout so the reaper stops the worker and proxy.
	isStopped := func() bool {
		b.sem <- struct{}{}
		stopped := b.worker == nil && b.proxy == nil
		<-b.sem
		return stopped
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if isStopped() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !isStopped() {
		t.Fatal("idle reaper did not stop worker and proxy")
	}

	// Next call lazy-restarts cleanly.
	if _, err := b.Call(context.Background(), BrowserRequest{Action: "snapshot"}); err != nil {
		t.Fatalf("post-reap snapshot: %v", err)
	}
	if starts.Load() != 2 {
		t.Fatalf("starts after idle reap = %d, want 2", starts.Load())
	}
}

func TestBrowserCloseUnblocksInFlightCall(t *testing.T) {
	b := newMockBrowser(t, []string{"http://127.0.0.1:3000"}, nil)

	callDone := make(chan error, 1)
	go func() {
		_, err := b.Call(context.Background(), BrowserRequest{Action: "click", Selector: "#hang"})
		callDone <- err
	}()

	// Let the in-flight Call acquire the semaphore and enter roundTrip.
	time.Sleep(150 * time.Millisecond)

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- b.Close()
	}()

	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close deadlocked waiting for in-flight Call")
	}

	select {
	case err := <-callDone:
		if err == nil {
			t.Fatal("in-flight Call succeeded after Close, want error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight Call did not unblock after Close")
	}

	// Subsequent Call after Close fails fast.
	if _, err := b.Call(context.Background(), BrowserRequest{Action: "snapshot"}); err == nil {
		t.Fatal("Call after Close succeeded, want error")
	}
}

func TestBrowserWorkerScriptWithFakePlaywright(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}

	fakeDir := t.TempDir()
	fakeMod := filepath.Join(fakeDir, "fake-playwright.cjs")
	const fakeJS = `
let currentUrl = 'about:blank';
let routeHandler = null;
const page = {
  isClosed: () => false,
  url: () => currentUrl,
  title: async () => 'Fake Title',
  on: () => {},
  goto: async (url) => {
    if (url.includes('/off-origin')) {
      currentUrl = 'http://evil.example/pwn';
      return;
    }
    currentUrl = url;
  },
  goBack: async () => {},
  reload: async () => {},
  locator: (sel) => ({
    ariaSnapshot: async () => 'x'.repeat(70000),
    innerText: async () => 'fallback',
    first: () => ({
      click: async () => {},
      fill: async (val) => {
        if (sel === '#secret-err') {
          throw new Error('failed typing ' + val + ' into #secret-err');
        }
      },
    }),
  }),
  keyboard: { press: async () => {} },
  screenshot: async (opts) => {
    if (opts.quality === 80) {
      return Buffer.alloc(2 * 1024 * 1024, 0xaa);
    }
    return Buffer.from([0xff, 0xd8, 0xff, 0xd9]);
  },
};
const context = {
  newPage: async () => page,
  on: () => {},
  route: async (_pat, fn) => { routeHandler = fn; },
  close: async () => {},
};
const browser = {
  newContext: async () => context,
  on: () => {},
  close: async () => {},
};
module.exports = {
  chromium: {
    launch: async (opts) => {
      if (!opts.proxy || opts.proxy.bypass !== '<-loopback>') {
        throw new Error('missing <-loopback> proxy bypass');
      }
      const requiredArgs = [
        '--force-webrtc-ip-handling-policy=disable_non_proxied_udp',
        '--enforce-webrtc-ip-permission-check',
        '--disable-quic',
        '--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1',
      ];
      for (const flag of requiredArgs) {
        if (!Array.isArray(opts.args) || !opts.args.includes(flag)) {
          throw new Error('missing hardening arg: ' + flag);
        }
      }
      return browser;
    },
  },
};
`
	if err := os.WriteFile(fakeMod, []byte(fakeJS), 0o600); err != nil {
		t.Fatalf("write fake playwright: %v", err)
	}
	t.Setenv("FLEET_PLAYWRIGHT_PATH", fakeMod)

	b, err := NewBrowser([]string{"http://127.0.0.1:4123"})
	if err != nil {
		t.Fatalf("NewBrowser: %v", err)
	}
	defer b.Close()

	// This deadline covers launching Node and all six actions. A cold
	// Windows CI worker can spend more than 15 seconds in startup alone.
	timeout := 15 * time.Second
	if runtime.GOOS == "windows" {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	// 1. Allowed goto succeeds.
	res, err := b.Call(ctx, BrowserRequest{Action: "goto", URL: "http://127.0.0.1:4123/home"})
	if err != nil || !res.OK {
		t.Fatalf("goto home = (%+v, %v)", res, err)
	}

	// 2. Snapshot truncates >64 KiB cleanly.
	res, err = b.Call(ctx, BrowserRequest{Action: "snapshot"})
	if err != nil || !res.OK {
		t.Fatalf("snapshot = (%+v, %v)", res, err)
	}
	var snapObj struct {
		Snapshot string `json:"snapshot"`
	}
	if err := json.Unmarshal([]byte(res.Content), &snapObj); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if !strings.HasSuffix(snapObj.Snapshot, "\n...[truncated]") || len(snapObj.Snapshot) > 64*1024+32 {
		t.Fatalf("unexpected snapshot length=%d suffix=%q", len(snapObj.Snapshot), snapObj.Snapshot[max(0, len(snapObj.Snapshot)-20):])
	}

	// 3. Screenshot falls back from quality 80 (too big) to quality 60.
	res, err = b.Call(ctx, BrowserRequest{Action: "screenshot"})
	if err != nil || !res.OK || len(res.Image) != 4 || res.Image[0] != 0xFF || res.Image[1] != 0xD8 {
		t.Fatalf("screenshot fallback = (%+v, %v)", res, err)
	}

	// 4. Fill error scrubs secret inside worker JS.
	secret := "top-secret-token-99"
	_, err = b.Call(ctx, BrowserRequest{Action: "fill", Selector: "#secret-err", Text: secret})
	if err == nil || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("fill error scrubbing failed: %v", err)
	}

	// 5. Off-origin navigation after goto is caught and blocked.
	if _, err := b.Call(ctx, BrowserRequest{Action: "goto", URL: "http://127.0.0.1:4123/off-origin"}); err == nil {
		t.Fatal("off-origin navigation unexpectedly succeeded")
	}

	// 6. Close action exits cleanly.
	res, err = b.Call(ctx, BrowserRequest{Action: "close"})
	if err != nil || !res.OK {
		t.Fatalf("close = (%+v, %v)", res, err)
	}
}

func TestBrowserLivePlaywright(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	if !playwrightChromiumAvailable() {
		t.Skip("playwright or chromium executable is not installed")
	}

	var disallowedHits atomic.Int32
	disallowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		disallowedHits.Add(1)
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>Secret</title></head><body><h1>Forbidden</h1></body></html>`)
	}))
	defer disallowed.Close()

	allowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, disallowed.URL+"/secret", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>Allowed App</title></head><body><h1>Fleet Browser OK</h1></body></html>`)
	}))
	defer allowed.Close()

	b, err := NewBrowser([]string{allowed.URL})
	if err != nil {
		t.Fatalf("NewBrowser: %v", err)
	}
	defer b.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// 1. Allowed origin loads.
	res, err := b.Call(ctx, BrowserRequest{Action: "goto", URL: allowed.URL + "/"})
	if err != nil || !res.OK {
		t.Fatalf("live goto allowed failed: (%+v, %v)", res, err)
	}
	if !strings.Contains(res.Content, "Allowed App") {
		t.Fatalf("live goto content = %q, want title Allowed App", res.Content)
	}

	// Snapshot sees page content.
	res, err = b.Call(ctx, BrowserRequest{Action: "snapshot"})
	if err != nil || !res.OK || !strings.Contains(res.Content, "Fleet Browser OK") {
		t.Fatalf("live snapshot = (%+v, %v)", res, err)
	}

	// Screenshot returns valid JPEG under limits.MaxImage.
	res, err = b.Call(ctx, BrowserRequest{Action: "screenshot"})
	if err != nil || !res.OK {
		t.Fatalf("live screenshot = (%+v, %v)", res, err)
	}
	if res.ImageMIME != "image/jpeg" || len(res.Image) == 0 || len(res.Image) > limits.MaxImage {
		t.Fatalf("live screenshot invalid: mime=%q len=%d", res.ImageMIME, len(res.Image))
	}
	if len(res.Image) < 2 || res.Image[0] != 0xFF || res.Image[1] != 0xD8 {
		t.Fatalf("live screenshot is not valid JPEG header: %x", res.Image[:min(4, len(res.Image))])
	}

	// 2. 302 redirect from allowed -> disallowed is BLOCKED and disallowed server is never hit.
	if _, err := b.Call(ctx, BrowserRequest{Action: "goto", URL: allowed.URL + "/redirect"}); err == nil {
		t.Fatal("live 302 redirect to disallowed origin unexpectedly succeeded")
	}
	if disallowedHits.Load() != 0 {
		t.Fatalf("disallowed server received %d requests, want 0", disallowedHits.Load())
	}
}

func playwrightChromiumAvailable() bool {
	nodePath, err := exec.LookPath("node")
	if err != nil {
		return false
	}
	const probe = `
const fs = require('node:fs');
const path = require('node:path');
const { createRequire } = require('node:module');
const req = createRequire(process.cwd() + '/probe.js');
const candidates = [];
if (process.env.FLEET_PLAYWRIGHT_PATH) {
  candidates.push(process.env.FLEET_PLAYWRIGHT_PATH);
}
candidates.push('playwright', 'playwright-core');
const dirs = [];
if (process.env.NODE_PATH) dirs.push(...process.env.NODE_PATH.split(path.delimiter));
if (process.env.FLEET_NPM_ROOT) dirs.push(process.env.FLEET_NPM_ROOT);
dirs.push('/opt/homebrew/lib/node_modules', '/usr/local/lib/node_modules', '/usr/lib/node_modules');
for (const d of dirs) {
  if (!d) continue;
  for (const sub of ['playwright', 'playwright-core', '@playwright/cli/node_modules/playwright', '@playwright/cli/node_modules/playwright-core']) {
    candidates.push(path.join(d, sub));
  }
}
for (const c of candidates) {
  try {
    const pw = req(c);
    if (pw && pw.chromium) {
      const exe = pw.chromium.executablePath();
      if (exe && fs.existsSync(exe)) {
        process.exit(0);
      }
    }
  } catch {}
}
process.exit(1);
`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, nodePath, "-e", probe)
	env := os.Environ()
	if root := cachedNPMGlobalRoot(); root != "" {
		env = append(env, "FLEET_NPM_ROOT="+root)
	}
	cmd.Env = env
	return cmd.Run() == nil
}
