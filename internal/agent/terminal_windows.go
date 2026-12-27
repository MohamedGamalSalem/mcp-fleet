package agent

import (
	"os/exec"
	"path/filepath"
	"unsafe"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"golang.org/x/sys/windows"
)

func elevatedAgent() bool {
	var elevated, length uint32
	err := windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenElevation, (*byte)(unsafe.Pointer(&elevated)), 4, &length)
	return err != nil || length != 4 || elevated != 0
}

func startDashboardShell(s *Sessions, cwd string, q protocol.TerminalRequest) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(system, "cmd.exe"), "/D")
	env := terminalEnv("SystemRoot", "WINDIR", "USERPROFILE", "USERNAME", "TEMP", "TMP", "APPDATA", "LOCALAPPDATA", "HOMEDRIVE", "HOMEPATH", "PATHEXT")
	env = append(env, "ComSpec="+cmd.Path, "PATH="+system+";"+filepath.Dir(system)+";"+filepath.Join(system, "WindowsPowerShell", "v1.0"), "PROMPT=$G$S")
	spec := protocol.SessionStart{ID: q.ID, Command: cmd.Path, Cols: q.Cols, Rows: q.Rows}
	return s.start(spec, cwd, env, nil, cmd)
}
