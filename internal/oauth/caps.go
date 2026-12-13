package oauth

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Capability names the operator can grant, per machine.
const (
	CapRead     = "read"
	CapWrite    = "write"
	CapShell    = "shell"
	CapGit      = "git"
	CapTransfer = "transfer"
	CapBrowser  = "browser"
	CapComputer = "computer"
)

// KnownCaps is the grant set shown on the approval page and accepted by the CLI.
var KnownCaps = []string{CapRead, CapWrite, CapShell, CapGit, CapTransfer, CapBrowser, CapComputer}

// KnownCap reports whether name is a capability.
func KnownCap(name string) bool {
	switch name {
	case CapRead, CapWrite, CapShell, CapGit, CapTransfer, CapBrowser, CapComputer:
		return true
	default:
		return false
	}
}

// DefaultCheckedCap reports whether name starts checked on the approval page.
func DefaultCheckedCap(name string) bool {
	switch name {
	case CapRead, CapWrite, CapShell, CapGit, CapTransfer:
		return true
	default:
		return false
	}
}

// ParseGrantSpec parses "machine=read,git".
func ParseGrantSpec(spec string) (machine string, caps []string, err error) {
	machine, list, ok := strings.Cut(spec, "=")
	if !ok || strings.TrimSpace(machine) == "" || strings.TrimSpace(list) == "" {
		return "", nil, fmt.Errorf("grant must look like machine=read,git")
	}
	machine = strings.TrimSpace(machine)
	for _, part := range strings.Split(list, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !KnownCap(part) {
			return "", nil, fmt.Errorf("unknown capability %q", part)
		}
		caps = append(caps, part)
	}
	if len(caps) == 0 {
		return "", nil, fmt.Errorf("grant %q has no capabilities", spec)
	}
	return machine, caps, nil
}

// GrantsJSON encodes a grant map. An empty map encodes as an empty string,
// which the relay treats as every capability.
func GrantsJSON(grants map[string][]string) (string, error) {
	if len(grants) == 0 {
		return "", nil
	}
	b, err := json.Marshal(grants)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
