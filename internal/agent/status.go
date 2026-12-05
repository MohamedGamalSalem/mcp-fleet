package agent

import (
	"encoding/json"
	"os"
	"time"
)

// StatusFile is the name suffix next to the agent config. The tray reads it.
// It does not contain the machine credential.
func StatusFile(configPath string) string {
	if configPath == "" {
		return ""
	}
	return configPath + ".status"
}

func (a *Agent) writeStatus(connected bool) {
	path := a.Config.StatusPath
	if path == "" {
		return
	}
	body, err := json.Marshal(map[string]any{
		"connected": connected,
		"relay_url": a.Config.RelayURL,
		"name":      a.Config.Name,
		"updated":   time.Now().Unix(),
	})
	if err != nil {
		return
	}
	body = append(body, '\n')
	_ = os.WriteFile(path, body, 0o600)
}
