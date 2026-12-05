package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
)

// Status is the file the agent writes beside its config. It has no credential.
type Status struct {
	Connected bool   `json:"connected"`
	RelayURL  string `json:"relay_url"`
	Name      string `json:"name"`
	Updated   int64  `json:"updated"`
}

func ReadStatus(path string) (Status, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Status{}, err
	}
	var st Status
	if err := json.Unmarshal(b, &st); err != nil {
		return Status{}, err
	}
	return st, nil
}

func SetKeepAwake(path string, on bool) error {
	cfg, err := agent.LoadConfig(path)
	if err != nil {
		return err
	}
	cfg.KeepAwake = &on
	return agent.SaveConfig(path, cfg)
}

func DashboardURL(relay string) string {
	return strings.TrimRight(relay, "/") + "/admin"
}

func openURL(raw string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", raw)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", raw)
	default:
		cmd = exec.Command("xdg-open", raw)
	}
	return cmd.Start()
}

func logsCommand() (string, []string) {
	switch runtime.GOOS {
	case "darwin":
		return "log", []string{"show", "--predicate", "subsystem == \"com.mcp-fleet.agent\"", "--last", "1h"}
	case "windows":
		return "wevtutil", []string{"qe", "Application", "/q:*[System[Provider[@Name='mcp-fleet-agent']]]", "/c:50", "/f:text"}
	default:
		return "journalctl", []string{"--user", "-u", "mcp-fleet-agent.service", "-n", "200", "--no-pager"}
	}
}

func agentExecutable() string {
	exe, err := os.Executable()
	if err == nil {
		name := "fleet-agent"
		if runtime.GOOS == "windows" {
			name = "fleet-agent.exe"
		}
		cand := strings.TrimSuffix(exe, "fleet-tray")
		cand = strings.TrimSuffix(cand, "fleet-tray.exe")
		path := cand + name
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	if runtime.GOOS == "windows" {
		return "fleet-agent.exe"
	}
	return "fleet-agent"
}

func runAgent(args ...string) error {
	cmd := exec.Command(agentExecutable(), args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", strings.Join(args, " "), err)
	}
	return nil
}
