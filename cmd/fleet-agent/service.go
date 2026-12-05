package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
)

const (
	systemdUnitName = "mcp-fleet-agent.service"
	launchdLabel    = "com.mcp-fleet.agent"
	taskName        = "mcp-fleet-agent"
)

func systemdUnit(exe, config string) string {
	return fmt.Sprintf(`[Unit]
Description=mcp-fleet machine agent
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=%s run --config %s
Restart=on-failure
RestartSec=3
NoNewPrivileges=true

[Install]
WantedBy=default.target
`, systemdQuote(exe), systemdQuote(config))
}

func systemdQuote(s string) string {
	if !strings.ContainsAny(s, " \t\"\\$") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `$$`).Replace(s) + `"`
}

func launchdPlist(exe, config string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.mcp-fleet.agent</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>run</string>
    <string>--config</string>
    <string>%s</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
  </dict>
</dict>
</plist>
`, xmlText(exe), xmlText(config))
}

func windowsTaskXML(exe, config string) string {
	args := "run --config " + windowsArg(config)
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>mcp-fleet machine agent</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <StartWhenAvailable>true</StartWhenAvailable>
    <Enabled>true</Enabled>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <RestartOnFailure>
      <Interval>PT1M</Interval>
      <Count>999</Count>
    </RestartOnFailure>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>%s</Command>
      <Arguments>%s</Arguments>
    </Exec>
  </Actions>
</Task>
`, xmlText(exe), xmlText(args))
}

func windowsArg(s string) string {
	if strings.ContainsAny(s, " \t\"") {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return s
}

func xmlText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// ServiceStatus is the result of service status.
type ServiceStatus struct {
	Installed bool
	Running   bool
	Enabled   bool
	Detail    string
}

type cmdRunner func(name string, args ...string) (string, error)

func serviceKind() (string, error) {
	switch runtime.GOOS {
	case "linux":
		return "systemd", nil
	case "darwin":
		return "launchd", nil
	case "windows":
		return "task", nil
	default:
		return "", fmt.Errorf("service install supports systemd, launchd, and a Windows scheduled task")
	}
}

func installService(kind, exe, config, home, xdg string, uid int, run cmdRunner) (string, error) {
	switch kind {
	case "systemd":
		dir := systemdUserDir(home, xdg)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		path := filepath.Join(dir, systemdUnitName)
		if err := os.WriteFile(path, []byte(systemdUnit(exe, config)), 0o644); err != nil {
			return "", err
		}
		if _, err := run("systemctl", "--user", "daemon-reload"); err != nil {
			return path, fmt.Errorf("wrote %s, but systemctl failed: %w", path, err)
		}
		if _, err := run("systemctl", "--user", "enable", "--now", systemdUnitName); err != nil {
			return path, fmt.Errorf("wrote %s, but systemctl failed: %w", path, err)
		}
		return path, nil
	case "launchd":
		dir := filepath.Join(home, "Library", "LaunchAgents")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		path := filepath.Join(dir, launchdLabel+".plist")
		if err := os.WriteFile(path, []byte(launchdPlist(exe, config)), 0o644); err != nil {
			return "", err
		}
		domain := fmt.Sprintf("gui/%d", uid)
		target := domain + "/" + launchdLabel
		_, _ = run("launchctl", "bootout", target)
		if _, err := run("launchctl", "bootstrap", domain, path); err != nil {
			return path, fmt.Errorf("wrote %s, but launchctl failed: %w", path, err)
		}
		if _, err := run("launchctl", "enable", target); err != nil {
			return path, fmt.Errorf("wrote %s, but launchctl failed: %w", path, err)
		}
		return path, nil
	case "task":
		dir := filepath.Join(home, "AppData", "Local", "mcp-fleet")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		path := filepath.Join(dir, "mcp-fleet-agent.xml")
		if err := os.WriteFile(path, encodeUTF16(windowsTaskXML(exe, config)), 0o644); err != nil {
			return "", err
		}
		if _, err := run("schtasks", "/Create", "/TN", taskName, "/XML", path, "/F"); err != nil {
			return path, fmt.Errorf("wrote %s, but schtasks failed: %w", path, err)
		}
		return path, nil
	default:
		return "", fmt.Errorf("unknown service kind %q", kind)
	}
}

func controlService(kind, action string, uid int, run cmdRunner) error {
	switch action {
	case "start", "stop", "restart":
	default:
		return fmt.Errorf("unknown service action %q", action)
	}
	switch kind {
	case "systemd":
		_, err := run("systemctl", "--user", action, systemdUnitName)
		return err
	case "launchd":
		target := fmt.Sprintf("gui/%d/%s", uid, launchdLabel)
		switch action {
		case "stop":
			_, err := run("launchctl", "bootout", target)
			return err
		case "start":
			_, err := run("launchctl", "kickstart", target)
			return err
		default:
			_, err := run("launchctl", "kickstart", "-k", target)
			return err
		}
	case "task":
		switch action {
		case "stop":
			_, err := run("schtasks", "/End", "/TN", taskName)
			return err
		case "restart":
			_, _ = run("schtasks", "/End", "/TN", taskName)
			_, err := run("schtasks", "/Run", "/TN", taskName)
			return err
		default:
			_, err := run("schtasks", "/Run", "/TN", taskName)
			return err
		}
	default:
		return fmt.Errorf("unknown service kind %q", kind)
	}
}

func uninstallService(kind, home, xdg string, uid int, run cmdRunner) error {
	switch kind {
	case "systemd":
		_, _ = run("systemctl", "--user", "disable", "--now", systemdUnitName)
		path := filepath.Join(systemdUserDir(home, xdg), systemdUnitName)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		_, err := run("systemctl", "--user", "daemon-reload")
		return err
	case "launchd":
		target := fmt.Sprintf("gui/%d/%s", uid, launchdLabel)
		_, _ = run("launchctl", "bootout", target)
		path := filepath.Join(home, "Library", "LaunchAgents", launchdLabel+".plist")
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	case "task":
		out, err := run("schtasks", "/Delete", "/TN", taskName, "/F")
		xmlPath := filepath.Join(home, "AppData", "Local", "mcp-fleet", "mcp-fleet-agent.xml")
		_ = os.Remove(xmlPath)
		if err != nil && !taskMissing(out+" "+err.Error()) {
			return err
		}
		return nil
	default:
		return fmt.Errorf("unknown service kind %q", kind)
	}
}

func serviceStatus(kind, home, xdg string, uid int, run cmdRunner) (ServiceStatus, error) {
	switch kind {
	case "systemd":
		out, err := run("systemctl", "--user", "show", systemdUnitName, "--property=LoadState,ActiveState,UnitFileState", "--no-pager")
		if err != nil && out == "" {
			return ServiceStatus{}, err
		}
		st := ServiceStatus{Detail: strings.TrimSpace(out)}
		fields := map[string]string{}
		for _, line := range strings.Split(out, "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
			if ok {
				fields[k] = v
			}
		}
		st.Installed = fields["LoadState"] == "loaded"
		st.Running = fields["ActiveState"] == "active"
		st.Enabled = fields["UnitFileState"] == "enabled"
		return st, nil
	case "launchd":
		path := filepath.Join(home, "Library", "LaunchAgents", launchdLabel+".plist")
		_, statErr := os.Stat(path)
		target := fmt.Sprintf("gui/%d/%s", uid, launchdLabel)
		out, err := run("launchctl", "print", target)
		st := ServiceStatus{Detail: strings.TrimSpace(out)}
		st.Installed = statErr == nil || err == nil
		st.Running = strings.Contains(out, "state = running")
		st.Enabled = err == nil
		return st, nil
	case "task":
		out, err := run("schtasks", "/Query", "/TN", taskName, "/FO", "LIST")
		if err != nil && taskMissing(out+" "+err.Error()) {
			return ServiceStatus{Detail: strings.TrimSpace(out)}, nil
		}
		if err != nil && out == "" {
			return ServiceStatus{}, err
		}
		st := ServiceStatus{Installed: err == nil, Detail: strings.TrimSpace(out), Enabled: err == nil}
		if strings.Contains(out, "Running") {
			st.Running = true
		}
		if strings.Contains(strings.ToLower(out), "disabled") {
			st.Enabled = false
		}
		return st, nil
	default:
		return ServiceStatus{}, fmt.Errorf("unknown service kind %q", kind)
	}
}

func taskMissing(s string) bool {
	l := strings.ToLower(s)
	return strings.Contains(l, "cannot find") || strings.Contains(l, "does not exist") || strings.Contains(l, "error:")
}

func systemdUserDir(home, xdg string) string {
	base := xdg
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "systemd", "user")
}

func encodeUTF16(s string) []byte {
	units := utf16.Encode([]rune(s))
	b := make([]byte, 2+len(units)*2)
	b[0], b[1] = 0xFF, 0xFE
	for i, u := range units {
		binary.LittleEndian.PutUint16(b[2+i*2:], u)
	}
	return b
}
