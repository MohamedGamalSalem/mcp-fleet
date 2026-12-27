package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
)

const ext = ".exe"

var shortcutNames = []string{"Start Fleet.lnk", "Join Fleet.lnk", "Fleet Dashboard.lnk"}

func locations() (layout, error) {
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return layout{}, err
	}
	menu, err := windows.KnownFolderPath(windows.FOLDERID_Programs, 0)
	if err != nil {
		return layout{}, err
	}
	return layout{apps: filepath.Join(local, "Programs", "MCP Fleet"), menu: filepath.Join(menu, "MCP Fleet")}, nil
}

// Use the system shell with fixed commands. Paths are data, never script
// fragments, including when they contain spaces, quotes or dollar signs.
func powershell(command, source, dest string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference = 'Stop'; "+command)
	cmd.Env = append(os.Environ(), "FLEET_SRC="+source, "FLEET_DST="+dest)
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("Windows desktop setup failed: %w: %s", err, b)
	}
	return nil
}

func copyProgram(src, dst string) error {
	return powershell(`[IO.File]::Copy($env:FLEET_SRC, $env:FLEET_DST, $false)`, src, dst)
}

func shortcuts(apps, stage string) error {
	return powershell(`
$shell = New-Object -ComObject WScript.Shell
function Add-FleetShortcut($name, $program, $arguments) {
    $link = $shell.CreateShortcut((Join-Path $env:FLEET_DST ($name + '.lnk')))
    $link.TargetPath = Join-Path $env:FLEET_SRC $program
    $link.Arguments = $arguments
    $link.WorkingDirectory = $env:FLEET_SRC
    $link.Save()
}
Add-FleetShortcut 'Start Fleet' 'fleet-relay.exe' 'quickstart --open'
Add-FleetShortcut 'Join Fleet' 'fleet-agent.exe' 'join'
Add-FleetShortcut 'Fleet Dashboard' 'fleet-agent.exe' 'dashboard'
`, apps, stage)
}
