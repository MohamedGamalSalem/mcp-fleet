package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/sandbox"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

// Executor runs tools inside a sandbox. Jobs live here so they survive
// WebSocket reconnects.
type Executor struct {
	Policy          sandbox.Policy
	RequireApproval bool
	Approver        Approver
	Jobs            *Jobs
	Sessions        *Sessions
	OnJob           func(protocol.JobEvent)
	OnSession       func(protocol.SessionEvent)
	Awake           *awake
	// Docker is nil unless the operator turned the sandbox on.
	Docker *Docker
	// Browser is nil unless browser_origins is configured.
	Browser *Browser
	// Computer is nil unless computer_use is enabled.
	Computer *Computer

	mu        sync.Mutex
	transfers map[string]*transferFile
}

// Exec runs one local tool and returns its text content. name is the agent
// tool name, not the MCP name.
func (e *Executor) Exec(ctx context.Context, name string, args map[string]any) (string, error) {
	res, err := e.ExecResult(ctx, name, args)
	if err != nil {
		return "", err
	}
	return res.Content, nil
}

// ExecResult runs one local tool and returns its full ToolResult, including
// optional image bytes.
func (e *Executor) ExecResult(ctx context.Context, name string, args map[string]any) (protocol.ToolResult, error) {
	switch name {
	case "browser":
		if e.Browser == nil {
			return protocol.ToolResult{}, errors.New("browser tool is disabled; configure browser_origins on the agent")
		}
		var in BrowserRequest
		if err := bind(args, &in); err != nil {
			return protocol.ToolResult{}, err
		}
		if err := e.Browser.Validate(in); err != nil {
			return protocol.ToolResult{}, err
		}
		if BrowserActionNeedsApproval(in.Action) {
			if err := e.gate(ctx, "browser", browserApprovalDetail(in)); err != nil {
				return protocol.ToolResult{}, err
			}
		}
		return e.Browser.Call(ctx, in)
	case "computer_screenshot":
		if e.Computer == nil {
			return protocol.ToolResult{}, errors.New("computer use is disabled; enable computer_use on the agent")
		}
		var in ComputerScreenshotRequest
		if err := bind(args, &in); err != nil {
			return protocol.ToolResult{}, err
		}
		if err := ValidateScreenshot(in); err != nil {
			return protocol.ToolResult{}, err
		}
		if err := e.gate(ctx, "computer_screenshot", in.ApprovalDetail()); err != nil {
			return protocol.ToolResult{}, err
		}
		return e.Computer.Screenshot(ctx, in)
	case "computer_action":
		if e.Computer == nil {
			return protocol.ToolResult{}, errors.New("computer use is disabled; enable computer_use on the agent")
		}
		var in ComputerActionRequest
		if err := bind(args, &in); err != nil {
			return protocol.ToolResult{}, err
		}
		if err := ValidateAction(in); err != nil {
			return protocol.ToolResult{}, err
		}
		if err := e.gate(ctx, "computer_action", in.ApprovalDetail()); err != nil {
			return protocol.ToolResult{}, err
		}
		return e.Computer.Action(ctx, in)
	default:
		text, err := e.execText(ctx, name, args)
		if err != nil {
			return protocol.ToolResult{}, err
		}
		return protocol.ToolResult{OK: true, Content: text}, nil
	}
}

func browserApprovalDetail(in BrowserRequest) string {
	action := sanitizeApprovalText(strings.TrimSpace(in.Action))
	if action == "" {
		action = "unknown"
	}
	switch action {
	case "goto":
		if u, err := url.Parse(strings.TrimSpace(in.URL)); err == nil && u.Scheme != "" && u.Host != "" {
			u.User = nil
			u.RawQuery = ""
			u.ForceQuery = false
			u.Fragment = ""
			u.RawFragment = ""
			return "goto " + sanitizeApprovalText(u.String())
		}
		return "goto"
	case "click":
		if sel := sanitizeApprovalText(strings.TrimSpace(in.Selector)); sel != "" {
			return "click " + sel
		}
		return "click"
	case "fill":
		if sel := sanitizeApprovalText(strings.TrimSpace(in.Selector)); sel != "" {
			return "fill " + sel + " (redacted)"
		}
		return "fill (redacted)"
	case "press":
		if key := sanitizeApprovalText(strings.TrimSpace(in.Key)); key != "" {
			return "press " + key
		}
		return "press"
	default:
		return action
	}
}

func (e *Executor) execText(ctx context.Context, name string, args map[string]any) (string, error) {
	switch name {
	case "run_command":
		var in struct {
			Command    string            `json:"command"`
			Cwd        string            `json:"cwd"`
			TimeoutSec int               `json:"timeout_sec"`
			Env        map[string]string `json:"env"`
		}
		if err := bind(args, &in); err != nil {
			return "", err
		}
		return e.runCommand(ctx, in.Command, in.Cwd, in.TimeoutSec, in.Env)
	case "read_file":
		var in struct {
			Path   string `json:"path"`
			Offset int    `json:"offset"`
			Limit  int    `json:"limit"`
		}
		if err := bind(args, &in); err != nil {
			return "", err
		}
		return e.readFile(in.Path, in.Offset, in.Limit)
	case "write_file":
		var in struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := bind(args, &in); err != nil {
			return "", err
		}
		return e.writeFile(ctx, in.Path, in.Content)
	case "edit_file":
		var in struct {
			Path      string `json:"path"`
			OldString string `json:"old_string"`
			NewString string `json:"new_string"`
		}
		if err := bind(args, &in); err != nil {
			return "", err
		}
		return e.editFile(ctx, in.Path, in.OldString, in.NewString)
	case "list_dir":
		var in struct {
			Path string `json:"path"`
		}
		if err := bind(args, &in); err != nil {
			return "", err
		}
		return e.listDir(in.Path)
	case "search_files":
		var in struct {
			Path    string `json:"path"`
			Pattern string `json:"pattern"`
			Glob    string `json:"glob"`
		}
		if err := bind(args, &in); err != nil {
			return "", err
		}
		return e.search(ctx, in.Path, in.Pattern, in.Glob)
	case "git_status":
		var in struct {
			Path string `json:"path"`
		}
		if err := bind(args, &in); err != nil {
			return "", err
		}
		return e.git(ctx, in.Path, "status", "--short", "--branch")
	case "git_diff":
		var in struct {
			Path   string `json:"path"`
			Staged bool   `json:"staged"`
		}
		if err := bind(args, &in); err != nil {
			return "", err
		}
		if in.Staged {
			return e.git(ctx, in.Path, "diff", "--cached")
		}
		return e.git(ctx, in.Path, "diff")
	default:
		return "", fmt.Errorf("unknown tool %q", name)
	}
}

func (e *Executor) gate(ctx context.Context, tool, detail string) error {
	if !e.RequireApproval {
		return nil
	}
	if e.Approver == nil {
		return errors.New("approval required but no approver is configured")
	}
	return e.Approver.Approve(ctx, Request{
		ID:     store.NewID("apr_"),
		Tool:   tool,
		Detail: detail,
	})
}

func (e *Executor) cwd(path string) (string, error) {
	if path == "" {
		if len(e.Policy.Roots) == 0 {
			return "", errors.New("no allowed roots configured")
		}
		return e.Policy.Roots[0], nil
	}
	resolved, err := e.Policy.Resolve(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("cwd is not a directory")
	}
	return resolved, nil
}

func (e *Executor) runCommand(ctx context.Context, command, cwd string, timeoutSec int, env map[string]string) (string, error) {
	if err := CheckCommand(command); err != nil {
		return "", err
	}
	if err := e.gate(ctx, "run_command", command); err != nil {
		return "", err
	}
	dir, err := e.cwd(cwd)
	if err != nil {
		return "", err
	}
	merged, err := e.commandEnv(env)
	if err != nil {
		return "", err
	}
	d := time.Duration(timeoutSec) * time.Second
	if d <= 0 {
		d = limits.DefaultCommandTimeout
	}
	if d > limits.MaxSyncCommandTimeout {
		d = limits.MaxSyncCommandTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	if e.Awake != nil {
		e.Awake.enter()
		defer e.Awake.leave()
	}
	return runShell(ctx, command, dir, merged, e.Docker)
}

func (e *Executor) commandEnv(extra map[string]string) ([]string, error) {
	if e != nil && e.Docker != nil {
		return envList(extra)
	}
	return mergeEnv(extra)
}

func (e *Executor) readFile(path string, offset, limit int) (string, error) {
	resolved, err := e.Policy.Resolve(path)
	if err != nil {
		return "", err
	}
	f, err := os.Open(resolved)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("path is a directory")
	}
	if limit <= 0 {
		limit = 2000
	}
	if limit > 5000 {
		limit = 5000
	}
	if offset <= 0 {
		offset = 1
	}
	r := io.LimitReader(f, 2<<20)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	var b strings.Builder
	line := 0
	shown := 0
	for sc.Scan() {
		line++
		text := sc.Text()
		if strings.ContainsRune(text, '\x00') {
			return "", errors.New("binary file")
		}
		if line < offset {
			continue
		}
		if shown >= limit {
			break
		}
		fmt.Fprintf(&b, "%d\t%s\n", line, text)
		shown++
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	out := limits.Truncate(b.String(), limits.MaxToolOutput)
	if info.Size() > 2<<20 {
		out += "\n...[file exceeds 2MiB; showing a prefix]\n"
	}
	return out, nil
}

func (e *Executor) writeFile(ctx context.Context, path, content string) (string, error) {
	if len(content) > limits.MaxWrite {
		return "", fmt.Errorf("content exceeds %d bytes", limits.MaxWrite)
	}
	if err := e.gate(ctx, "write_file", path); err != nil {
		return "", err
	}
	resolved, err := e.Policy.Resolve(path)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(resolved), 0o755); err != nil {
		return "", err
	}
	// The parent directory must also stay inside the sandbox after mkdir.
	if _, err := e.Policy.Resolve(filepath.Dir(resolved)); err != nil {
		return "", err
	}
	if err := writeNewFile(resolved, []byte(content)); err != nil {
		return "", err
	}
	return fmt.Sprintf("wrote %d bytes to %s", len(content), resolved), nil
}

func writeNewFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".fleet-write-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil {
		os.Remove(tmpName)
		return werr
	}
	if cerr != nil {
		os.Remove(tmpName)
		return cerr
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

func (e *Executor) editFile(ctx context.Context, path, old, new string) (string, error) {
	if err := e.gate(ctx, "edit_file", path); err != nil {
		return "", err
	}
	resolved, err := e.Policy.Resolve(path)
	if err != nil {
		return "", err
	}
	if err := EditExact(resolved, old, new); err != nil {
		return "", err
	}
	return "updated " + resolved, nil
}

func (e *Executor) listDir(path string) (string, error) {
	resolved, err := e.Policy.Resolve(path)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(resolved)
	if err != nil {
		return "", err
	}
	const max = 1000
	truncated := false
	if len(entries) > max {
		entries = entries[:max]
		truncated = true
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", resolved)
	for _, ent := range entries {
		kind := "file"
		if ent.IsDir() {
			kind = "dir"
		} else if ent.Type()&os.ModeSymlink != 0 {
			kind = "symlink"
		}
		info, err := ent.Info()
		size := int64(0)
		if err == nil {
			size = info.Size()
		}
		fmt.Fprintf(&b, "%s\t%d\t%s\n", kind, size, ent.Name())
	}
	if truncated {
		b.WriteString("...[truncated]\n")
	}
	return b.String(), nil
}

func (e *Executor) search(ctx context.Context, path, pattern, glob string) (string, error) {
	if pattern == "" {
		return "", errors.New("pattern is required")
	}
	resolved, err := e.Policy.Resolve(path)
	if err != nil {
		return "", err
	}
	if _, err := exec.LookPath("rg"); err == nil {
		return searchRG(ctx, e.Policy, resolved, pattern, glob)
	}
	return searchWalk(ctx, e.Policy, resolved, pattern, glob)
}

func searchRG(ctx context.Context, policy sandbox.Policy, root, pattern, glob string) (string, error) {
	args := []string{
		"--no-config",
		"--line-number",
		"--no-heading",
		"--with-filename",
		"--color", "never",
		"--max-count", "50",
		"--max-filesize", "1M",
		"-0",
	}
	if glob != "" {
		args = append(args, "--glob="+glob)
	}
	// Denylist globs come after the caller's glob so they cannot be overridden.
	for _, pat := range policy.Denylist {
		if pat == "" {
			continue
		}
		args = append(args, "--glob=!"+pat, "--glob=!**/"+pat+"/**")
	}
	args = append(args, "--", pattern, root)
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(rctx, "rg", args...)
	stderr := &limitBuffer{limit: 8 << 10}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	rd := bufio.NewReaderSize(stdout, 64*1024)
	var b strings.Builder
	allowed := map[string]bool{}
	truncated := false
	for {
		line, rerr := rd.ReadBytes('\n')
		if len(line) > 0 {
			line = bytes.TrimSuffix(line, []byte{'\n'})
			if nul := bytes.IndexByte(line, 0); nul > 0 {
				filePath := string(line[:nul])
				if filepath.IsAbs(filePath) {
					ok, seen := allowed[filePath]
					if !seen {
						_, perr := policy.Resolve(filePath)
						ok = perr == nil
						allowed[filePath] = ok
					}
					if ok {
						b.WriteString(filePath)
						b.WriteByte(':')
						b.Write(line[nul+1:])
						b.WriteByte('\n')
						if b.Len() > limits.MaxToolOutput {
							truncated = true
							cancel()
							break
						}
					}
				}
			}
		}
		if rerr != nil {
			break
		}
	}
	waitErr := cmd.Wait()
	if truncated && ctx.Err() == nil {
		return limits.Truncate(b.String(), limits.MaxToolOutput), nil
	}
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			if ee.ExitCode() == 1 {
				return "(no matches)", nil
			}
			if ee.ExitCode() == 2 && b.Len() > 0 {
				return limits.Truncate(b.String(), limits.MaxToolOutput), nil
			}
		}
		errText := limits.Truncate(strings.TrimSpace(stderr.buf.String()), limits.MaxToolOutput)
		if errText == "" {
			return "", waitErr
		}
		return "", fmt.Errorf("%w\n%s", waitErr, errText)
	}
	if b.Len() == 0 {
		return "(no matches)", nil
	}
	return limits.Truncate(b.String(), limits.MaxToolOutput), nil
}

type limitBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (l *limitBuffer) Write(p []byte) (int, error) {
	rem := l.limit - l.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			l.buf.Write(p)
		} else {
			l.buf.Write(p[:rem])
		}
	}
	return len(p), nil
}

func searchWalk(ctx context.Context, policy sandbox.Policy, root, pattern, glob string) (string, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", fmt.Errorf("pattern: %w", err)
	}
	var b strings.Builder
	matches := 0
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err := policy.Resolve(path); err != nil {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if glob != "" {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return nil
			}
			target := filepath.Base(path)
			if strings.Contains(glob, "/") {
				target = filepath.ToSlash(rel)
			}
			ok, err := filepath.Match(glob, target)
			if err != nil || !ok {
				return nil
			}
		}
		info, err := d.Info()
		if err != nil || info.Size() > 1<<20 {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		line := 0
		fileMatches := 0
		for sc.Scan() {
			line++
			text := sc.Text()
			if bytes.IndexByte([]byte(text), 0) >= 0 {
				return nil
			}
			if !re.MatchString(text) {
				continue
			}
			fmt.Fprintf(&b, "%s:%d:%s\n", path, line, text)
			matches++
			fileMatches++
			if matches >= 200 || fileMatches >= 50 {
				return errStop
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return "", err
	}
	if matches == 0 {
		return "(no matches)", nil
	}
	return limits.Truncate(b.String(), limits.MaxToolOutput), nil
}

var errStop = errors.New("stop")

func (e *Executor) git(ctx context.Context, path string, args ...string) (string, error) {
	resolved, err := e.Policy.Resolve(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("path is not a directory")
	}
	cmdArgs := append([]string{"-C", resolved}, args...)
	cmd := exec.CommandContext(ctx, "git", cmdArgs...)
	out, err := cmd.CombinedOutput()
	text := limits.Truncate(string(out), limits.MaxToolOutput)
	if err != nil {
		if text == "" {
			return "", err
		}
		return "", fmt.Errorf("%s", strings.TrimSpace(text))
	}
	if strings.TrimSpace(text) == "" {
		return "(empty)", nil
	}
	return text, nil
}

func bind(args map[string]any, dst any) error {
	if args == nil {
		args = map[string]any{}
	}
	b, err := json.Marshal(args)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}
