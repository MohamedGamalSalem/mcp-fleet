package relay

import (
	"encoding/json"
	"strings"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/oauth"
)

const (
	CapRead     = oauth.CapRead
	CapWrite    = oauth.CapWrite
	CapShell    = oauth.CapShell
	CapGit      = oauth.CapGit
	CapTransfer = oauth.CapTransfer
	CapBrowser  = oauth.CapBrowser
	CapComputer = oauth.CapComputer
)

// AllowsCap reports whether a stored capability JSON grants cap on machine.
// An empty document grants every capability, which is how tokens created
// before capability grants keep working.
func AllowsCap(raw, machine, cap string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return true
	}
	var grants map[string][]string
	if err := json.Unmarshal([]byte(raw), &grants); err != nil {
		return false
	}
	if len(grants) == 0 {
		return true
	}
	list, ok := grants[machine]
	if !ok {
		list = grants["*"]
	}
	for _, item := range list {
		if item == cap {
			return true
		}
	}
	return false
}
