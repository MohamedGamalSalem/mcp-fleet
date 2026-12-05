package agent

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
)

func shellCommand(command string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		return exec.Command("cmd", "/D", "/S", "/C", command)
	}
	return exec.Command("sh", "-c", command)
}

// runShell executes command as a single shell string.
// Non-command tools must not call this. The command string is one argument
// to the shell, so the agent does not concatenate it into a larger shell line.
func runShell(ctx context.Context, command, cwd string, env []string) (string, error) {
	if strings.TrimSpace(command) == "" {
		return "", fmt.Errorf("command is empty")
	}
	cmd := shellCommand(command)
	cmd.Dir = cwd
	cmd.Env = env
	setProcessGroup(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitWriter{w: &stdout, n: limits.MaxToolOutput}
	cmd.Stderr = &limitWriter{w: &stderr, n: limits.MaxToolOutput}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	var runErr error
	select {
	case runErr = <-wait:
	case <-ctx.Done():
		killProcessGroup(cmd)
		runErr = <-wait
		if ctx.Err() != nil {
			runErr = ctx.Err()
		}
	}
	text := formatOutput(stdout.String(), stderr.String())
	if runErr != nil {
		if text == "" {
			return "", runErr
		}
		return "", fmt.Errorf("%s\n%s", text, runErr.Error())
	}
	return text, nil
}

func formatOutput(stdout, stderr string) string {
	stdout = limits.Truncate(stdout, limits.MaxToolOutput)
	stderr = limits.Truncate(stderr, limits.MaxToolOutput)
	var b strings.Builder
	b.WriteString("--- stdout ---\n")
	b.WriteString(stdout)
	if !strings.HasSuffix(stdout, "\n") {
		b.WriteByte('\n')
	}
	b.WriteString("--- stderr ---\n")
	b.WriteString(stderr)
	if stderr != "" && !strings.HasSuffix(stderr, "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}

func mergeEnv(extra map[string]string) ([]string, error) {
	base := os.Environ()
	if len(extra) == 0 {
		return base, nil
	}
	index := map[string]int{}
	for i, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		index[k] = i
	}
	for k, v := range extra {
		if k == "" || strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, '\x00') {
			return nil, fmt.Errorf("invalid environment variable %q", k)
		}
		kv := k + "=" + v
		if i, ok := index[k]; ok {
			base[i] = kv
		} else {
			index[k] = len(base)
			base = append(base, kv)
		}
	}
	return base, nil
}

type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		chunk := p
		if len(chunk) > l.n {
			chunk = chunk[:l.n]
		}
		n, err := l.w.Write(chunk)
		l.n -= n
		if err != nil {
			return n, err
		}
	}
	return len(p), nil
}
