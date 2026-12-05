//go:build windows

package agent

func dockerSupported() bool { return false }

func dockerUser() (string, bool) { return "", false }
