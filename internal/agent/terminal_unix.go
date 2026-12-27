//go:build linux || darwin

package agent

import (
	"os"
	"os/exec"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

func elevatedAgent() bool { return os.Geteuid() == 0 || os.Getuid() == 0 }

func startDashboardShell(s *Sessions, cwd string, q protocol.TerminalRequest) error {
	cmd := exec.Command("/bin/sh", "-i")
	if info, err := os.Stat("/bin/bash"); err == nil && !info.IsDir() {
		cmd = exec.Command("/bin/bash", "--noprofile", "--norc", "-i")
	}
	env := terminalEnv("HOME", "USER", "LOGNAME", "LANG", "LC_CTYPE", "TMPDIR")
	env = append(env, "PATH=/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin", "TERM=xterm-256color", "HISTFILE=/dev/null", "PS1=$ ", "SHELL="+cmd.Path)
	spec := protocol.SessionStart{ID: q.ID, Command: cmd.Path, Cols: q.Cols, Rows: q.Rows}
	return unprivilegedShell(func() error { return s.start(spec, cwd, env, nil, cmd) })
}
