package desktop

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
)

// Open uses the system default app without a shell. Callers supply a
// validated dashboard URL without credentials or a configured local folder.
func Open(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/bin/open", target)
	case "windows":
		cmd = exec.Command("explorer.exe", target)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no desktop session")
		}
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
