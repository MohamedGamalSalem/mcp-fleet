package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const ext = ""

var shortcutNames = []string{"Start Fleet.command", "Join Fleet.command", "Fleet Dashboard.command"}

func locations() (layout, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return layout{}, err
	}
	app := filepath.Join(home, "Applications", "MCP Fleet")
	return layout{apps: app, menu: app}, nil
}

func copyProgram(src, dst string) error {
	// Native cp retains extended attributes, including download metadata.
	return exec.Command("/bin/cp", "-p", src, dst).Run()
}

func shortcuts(_ string, stage string) error {
	for i, action := range []string{"./fleet-relay quickstart --open", "./fleet-agent join", "./fleet-agent dashboard"} {
		script := fmt.Sprintf(`#!/bin/sh
cd "$(/usr/bin/dirname "$0")" || exit 1
if ! %s; then
    printf '\nPress Enter to close. '
    read -r answer || true
    exit 1
fi
`, action)
		if err := os.WriteFile(filepath.Join(stage, shortcutNames[i]), []byte(script), 0700); err != nil {
			return err
		}
	}
	return nil
}
