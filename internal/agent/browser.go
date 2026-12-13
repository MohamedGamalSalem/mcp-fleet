package agent

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

//go:embed browser_worker.mjs
var browserWorkerScript []byte

const (
	defaultBrowserIdleTimeout = 10 * time.Minute
	// Accommodates base64-encoded MaxImage (~2 MiB) plus JSON metadata.
	maxWorkerLineBytes = 4 << 20
)

// BrowserRequest is one action sent to the agent's headless Playwright worker.
type BrowserRequest struct {
	Action   string `json:"action"`
	URL      string `json:"url"`
	Selector string `json:"selector"`
	Text     string `json:"text"`
	Key      string `json:"key"`
	FullPage bool   `json:"full_page"`
}

// BrowserActionNeedsApproval reports whether a browser action mutates page
// state or navigates and should pass through operator approval when enabled.
func BrowserActionNeedsApproval(action string) bool {
	switch action {
	case "snapshot", "screenshot", "close":
		return false
	default:
		return true
	}
}

// Browser manages an on-demand loopback origin-enforcing proxy and a headless
// Playwright Node worker. All RPC calls are serialized.
type Browser struct {
	origins   []string
	originSet map[string]struct{}

	// Unexported knobs for tests.
	idleTimeout time.Duration
	workerCmd   func(proxy *browserProxy) *exec.Cmd

	sem       chan struct{} // cap 1; serializes worker/proxy lifecycle & RPC calls
	closeOnce sync.Once
	closeCh   chan struct{}

	proxy  *browserProxy
	worker *browserWorker
	nextID uint64

	idleMu    sync.Mutex
	idleTimer *time.Timer
	idleGen   uint64
}

type browserWorker struct {
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stderr     *syncLimitBuffer
	scriptPath string
	lines      chan []byte
	stopRead   chan struct{}
	done       chan struct{}
	scanErr    error
	waitErr    error
	stopOnce   sync.Once
}

type workerRequest struct {
	ID       string `json:"id"`
	Action   string `json:"action"`
	URL      string `json:"url,omitempty"`
	Selector string `json:"selector,omitempty"`
	Text     string `json:"text,omitempty"`
	Key      string `json:"key,omitempty"`
	FullPage bool   `json:"full_page,omitempty"`
}

type workerResponse struct {
	ID          string `json:"id"`
	OK          bool   `json:"ok"`
	Content     string `json:"content"`
	ImageBase64 string `json:"image_base64"`
	ImageMIME   string `json:"image_mime"`
	Error       string `json:"error"`
}

// NewBrowser validates origins and returns a Browser controller. The proxy and
// Playwright worker start lazily on the first non-close Call.
func NewBrowser(origins []string) (*Browser, error) {
	parsed, err := ParseBrowserOrigins(origins)
	if err != nil {
		return nil, err
	}
	if len(parsed) == 0 {
		return nil, errors.New("browser requires at least one allowed origin")
	}
	set := make(map[string]struct{}, len(parsed))
	for _, o := range parsed {
		set[o] = struct{}{}
	}
	return &Browser{
		origins:     parsed,
		originSet:   set,
		idleTimeout: defaultBrowserIdleTimeout,
		sem:         make(chan struct{}, 1),
		closeCh:     make(chan struct{}),
	}, nil
}

// Validate checks req's action, required arguments, and allowed origin without
// starting the proxy or Playwright worker.
func (b *Browser) Validate(req BrowserRequest) error {
	return b.validateRequest(req)
}

// Call validates req and runs it against the headless browser worker.
func (b *Browser) Call(ctx context.Context, req BrowserRequest) (protocol.ToolResult, error) {
	if err := b.Validate(req); err != nil {
		return protocol.ToolResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return protocol.ToolResult{}, err
	}

	select {
	case <-b.closeCh:
		return protocol.ToolResult{}, errors.New("browser is closed")
	case <-ctx.Done():
		return protocol.ToolResult{}, ctx.Err()
	case b.sem <- struct{}{}:
	}
	defer func() { <-b.sem }()

	// Re-check closeCh in case Close raced with semaphore acquisition.
	select {
	case <-b.closeCh:
		return protocol.ToolResult{}, errors.New("browser is closed")
	default:
	}

	b.pauseIdleLocked()

	if req.Action == "close" {
		b.gracefulCloseLocked(ctx)
		return protocol.ToolResult{OK: true, Content: "browser closed"}, nil
	}

	defer b.resetIdleLocked()

	if err := b.ensureRunningLocked(); err != nil {
		return protocol.ToolResult{}, err
	}

	b.nextID++
	reqID := strconv.FormatUint(b.nextID, 10)
	wireReq := workerRequest{
		ID:       reqID,
		Action:   req.Action,
		URL:      req.URL,
		Selector: req.Selector,
		Text:     req.Text,
		Key:      req.Key,
		FullPage: req.FullPage,
	}

	resp, err := b.roundTripLocked(ctx, wireReq)
	if err != nil {
		if req.Action == "fill" {
			err = errors.New(scrubSecret(err.Error(), req.Text))
		}
		return protocol.ToolResult{}, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "browser action failed"
		}
		if req.Action == "fill" {
			msg = scrubSecret(msg, req.Text)
		}
		return protocol.ToolResult{}, errors.New(msg)
	}

	res := protocol.ToolResult{
		OK:      true,
		Content: limits.Truncate(resp.Content, limits.MaxToolOutput),
	}
	if resp.ImageBase64 != "" {
		img, err := base64.StdEncoding.DecodeString(resp.ImageBase64)
		if err != nil {
			return protocol.ToolResult{}, fmt.Errorf("decode screenshot: %w", err)
		}
		if len(img) > limits.MaxImage {
			return protocol.ToolResult{}, fmt.Errorf("screenshot exceeds %d bytes (%d bytes)", limits.MaxImage, len(img))
		}
		res.Image = img
		if resp.ImageMIME != "" {
			res.ImageMIME = resp.ImageMIME
		} else {
			res.ImageMIME = "image/jpeg"
		}
	}
	return res, nil
}

// Close shuts down the worker process group, removes any temporary worker
// script, and closes the loopback proxy. It is safe to call more than once and
// unblocks any in-flight Call.
func (b *Browser) Close() error {
	b.closeOnce.Do(func() { close(b.closeCh) })
	b.sem <- struct{}{}
	defer func() { <-b.sem }()
	b.pauseIdleLocked()
	return b.stopLocked()
}

func (b *Browser) validateRequest(req BrowserRequest) error {
	switch req.Action {
	case "goto":
		if strings.TrimSpace(req.URL) == "" {
			return errors.New("url is required for goto")
		}
		origin, _, _, _, err := canonicalOrigin(req.URL)
		if err != nil {
			return fmt.Errorf("invalid url: %w", err)
		}
		if _, ok := b.originSet[origin]; !ok {
			return fmt.Errorf("origin %q is not in browser_origins", origin)
		}
		return nil
	case "click", "fill":
		if strings.TrimSpace(req.Selector) == "" {
			return fmt.Errorf("selector is required for %s", req.Action)
		}
		return nil
	case "press":
		if strings.TrimSpace(req.Key) == "" {
			return errors.New("key is required for press")
		}
		return nil
	case "snapshot", "screenshot", "back", "reload", "close":
		return nil
	default:
		return fmt.Errorf("unknown browser action %q", req.Action)
	}
}

func (b *Browser) ensureRunningLocked() error {
	if b.worker != nil {
		select {
		case <-b.worker.done:
			_ = b.stopWorkerLocked()
		default:
			if b.proxy != nil {
				return nil
			}
		}
	}

	if b.proxy == nil {
		p, err := newBrowserProxy(b.origins)
		if err != nil {
			return err
		}
		b.proxy = p
	}

	w, err := b.startWorkerLocked(b.proxy)
	if err != nil {
		_ = b.proxy.Close()
		b.proxy = nil
		return err
	}
	b.worker = w
	return nil
}

func (b *Browser) startWorkerLocked(proxy *browserProxy) (*browserWorker, error) {
	var cmd *exec.Cmd
	var scriptPath string

	if b.workerCmd != nil {
		cmd = b.workerCmd(proxy)
	} else {
		nodePath, err := exec.LookPath("node")
		if err != nil {
			return nil, errors.New("node is required for browser tools (install Node.js and playwright)")
		}
		tmp, err := os.CreateTemp("", "fleet-browser-*.mjs")
		if err != nil {
			return nil, fmt.Errorf("create browser worker script: %w", err)
		}
		scriptPath = tmp.Name()
		if _, err := tmp.Write(browserWorkerScript); err != nil {
			_ = tmp.Close()
			_ = os.Remove(scriptPath)
			return nil, fmt.Errorf("write browser worker script: %w", err)
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(scriptPath)
			return nil, fmt.Errorf("close browser worker script: %w", err)
		}

		originsJSON, err := json.Marshal(b.origins)
		if err != nil {
			_ = os.Remove(scriptPath)
			return nil, err
		}
		cmd = exec.Command(nodePath, scriptPath)
		env := append(os.Environ(),
			"FLEET_BROWSER_PROXY="+proxy.URL(),
			"FLEET_BROWSER_PROXY_USER="+proxy.username,
			"FLEET_BROWSER_PROXY_PASS="+proxy.password,
			"FLEET_BROWSER_ORIGINS="+string(originsJSON),
			"FLEET_BROWSER_MAX_IMAGE="+strconv.Itoa(limits.MaxImage),
		)
		if root := cachedNPMGlobalRoot(); root != "" {
			env = append(env, "FLEET_NPM_ROOT="+root)
		}
		cmd.Env = env
	}

	setProcessGroup(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		removeTempScript(scriptPath)
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		removeTempScript(scriptPath)
		return nil, err
	}
	stderr := &syncLimitBuffer{limit: 8 << 10}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		removeTempScript(scriptPath)
		return nil, fmt.Errorf("start browser worker: %w", err)
	}

	w := &browserWorker{
		cmd:        cmd,
		stdin:      stdin,
		stderr:     stderr,
		scriptPath: scriptPath,
		lines:      make(chan []byte, 1),
		stopRead:   make(chan struct{}),
		done:       make(chan struct{}),
	}

	go func() {
		defer close(w.done)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), maxWorkerLineBytes)
	readLoop:
		for sc.Scan() {
			line := append([]byte(nil), sc.Bytes()...)
			select {
			case w.lines <- line:
			case <-w.stopRead:
				break readLoop
			}
		}
		w.scanErr = sc.Err()
		close(w.lines)
		w.waitErr = cmd.Wait()
	}()

	return w, nil
}

func (b *Browser) roundTripLocked(ctx context.Context, req workerRequest) (workerResponse, error) {
	w := b.worker
	payload, err := json.Marshal(req)
	if err != nil {
		return workerResponse{}, err
	}
	payload = append(payload, '\n')
	if _, err := w.stdin.Write(payload); err != nil {
		msg := b.workerExitErrorLocked(w, err, false)
		_ = b.stopLocked()
		return workerResponse{}, errors.New(msg)
	}

	select {
	case <-b.closeCh:
		_ = b.stopLocked()
		return workerResponse{}, errors.New("browser is closed")
	case <-ctx.Done():
		// Kill the stuck worker so the next Call starts fresh without desynced JSON lines.
		_ = b.stopLocked()
		return workerResponse{}, ctx.Err()
	case line, ok := <-w.lines:
		if !ok {
			msg := b.workerExitErrorLocked(w, nil, true)
			_ = b.stopLocked()
			return workerResponse{}, errors.New(msg)
		}
		var resp workerResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			_ = b.stopLocked()
			return workerResponse{}, fmt.Errorf("invalid browser worker reply: %w", err)
		}
		if resp.ID != req.ID {
			_ = b.stopLocked()
			return workerResponse{}, fmt.Errorf("browser worker reply id mismatch: got %q, want %q", resp.ID, req.ID)
		}
		return resp, nil
	}
}

func (b *Browser) gracefulCloseLocked(ctx context.Context) {
	if b.worker != nil {
		select {
		case <-b.worker.done:
		default:
			cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			b.nextID++
			_, _ = b.roundTripLocked(cctx, workerRequest{
				ID:     strconv.FormatUint(b.nextID, 10),
				Action: "close",
			})
			cancel()
		}
	}
	_ = b.stopLocked()
}

func (b *Browser) workerExitErrorLocked(w *browserWorker, writeErr error, linesClosed bool) string {
	exited := false
	select {
	case <-w.done:
		exited = true
	case <-time.After(1 * time.Second):
	}
	// scanErr is written before w.lines is closed, so reading it after !ok is race-free.
	if (linesClosed || exited) && w.scanErr != nil {
		return fmt.Sprintf("browser worker output error: %v", w.scanErr)
	}
	stderrText := strings.TrimSpace(w.stderr.String())
	if stderrText != "" {
		return fmt.Sprintf("browser worker exited: %s", limits.Truncate(stderrText, 2048))
	}
	if exited && w.waitErr != nil {
		return fmt.Sprintf("browser worker exited: %v", w.waitErr)
	}
	if writeErr != nil {
		return fmt.Sprintf("browser worker write failed: %v", writeErr)
	}
	return "browser worker exited unexpectedly"
}

func (b *Browser) stopWorkerLocked() error {
	w := b.worker
	b.worker = nil
	if w == nil {
		return nil
	}
	w.stopOnce.Do(func() { close(w.stopRead) })
	_ = w.stdin.Close()

	// Always kill the process group even if the leader already exited so
	// orphaned Chromium children cannot survive a Node crash.
	killProcessGroup(w.cmd)
	select {
	case <-w.done:
	case <-time.After(3 * time.Second):
	}
	removeTempScript(w.scriptPath)
	return nil
}

func (b *Browser) stopLocked() error {
	_ = b.stopWorkerLocked()
	var err error
	if b.proxy != nil {
		err = b.proxy.Close()
		b.proxy = nil
	}
	return err
}

func (b *Browser) pauseIdleLocked() {
	b.idleMu.Lock()
	b.idleGen++
	if b.idleTimer != nil {
		b.idleTimer.Stop()
		b.idleTimer = nil
	}
	b.idleMu.Unlock()
}

func (b *Browser) resetIdleLocked() {
	select {
	case <-b.closeCh:
		return
	default:
	}
	if b.worker == nil && b.proxy == nil {
		return
	}
	d := b.idleTimeout
	if d <= 0 {
		d = defaultBrowserIdleTimeout
	}
	b.idleMu.Lock()
	b.idleGen++
	gen := b.idleGen
	b.idleTimer = time.AfterFunc(d, func() {
		select {
		case <-b.closeCh:
			return
		case b.sem <- struct{}{}:
			defer func() { <-b.sem }()
		default:
			// A Call or Close is active and owns the lifecycle timer.
			return
		}
		b.idleMu.Lock()
		stale := b.idleGen != gen
		b.idleMu.Unlock()
		if stale {
			return
		}
		_ = b.stopLocked()
	})
	b.idleMu.Unlock()
}

func removeTempScript(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}

func scrubSecret(msg, secret string) string {
	if secret == "" || msg == "" {
		return msg
	}
	out := strings.ReplaceAll(msg, secret, "[REDACTED]")
	if q, err := json.Marshal(secret); err == nil && len(q) > 2 {
		escaped := string(q[1 : len(q)-1])
		if escaped != "" && escaped != secret {
			out = strings.ReplaceAll(out, escaped, "[REDACTED]")
		}
	}
	return out
}

type syncLimitBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (s *syncLimitBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rem := s.limit - s.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			s.buf.Write(p)
		} else {
			s.buf.Write(p[:rem])
		}
	}
	return len(p), nil
}

func (s *syncLimitBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

var (
	npmRootOnce sync.Once
	npmRootDir  string
)

func cachedNPMGlobalRoot() string {
	npmRootOnce.Do(func() {
		npmPath, err := exec.LookPath("npm")
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, npmPath, "root", "-g").Output()
		if err != nil {
			return
		}
		npmRootDir = strings.TrimSpace(string(out))
	})
	return npmRootDir
}
