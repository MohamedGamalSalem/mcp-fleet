package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestInstallServiceWritesUnit(t *testing.T) {
	home := t.TempDir()
	var calls []string
	path, err := installService("systemd", "/usr/local/bin/fleet-agent", filepath.Join(home, "agent.json"), home, "", 0, func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if !strings.Contains(text, "Restart=on-failure") || !strings.Contains(text, "WantedBy=default.target") {
		t.Fatalf("unit %s", text)
	}
	if len(calls) != 2 || !strings.Contains(calls[0], "daemon-reload") || !strings.Contains(calls[1], "enable --now mcp-fleet-agent.service") {
		t.Fatalf("calls %v", calls)
	}
	if err := uninstallService("systemd", home, "", 0, func(name string, args ...string) (string, error) {
		calls = append(calls, "uninstall "+strings.Join(args, " "))
		return "", nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unit still present: %v", err)
	}
}

func TestSystemdQuotesPaths(t *testing.T) {
	got := systemdUnit("/opt/fleet agent/fleet-agent", "/home/me/my config/agent.json")
	if !strings.Contains(got, `ExecStart="/opt/fleet agent/fleet-agent" run --config "/home/me/my config/agent.json"`) {
		t.Fatalf("unit %s", got)
	}
}

func TestLaunchdRestartsOnCrashOnly(t *testing.T) {
	got := launchdPlist("/usr/local/bin/fleet-agent", "/Users/me/agent.json")
	if !strings.Contains(got, "<key>SuccessfulExit</key>") || !strings.Contains(got, "<false/>") || !strings.Contains(got, "<key>RunAtLoad</key>") {
		t.Fatalf("plist %s", got)
	}
	home := t.TempDir()
	path, err := installService("launchd", "fleet-agent", "agent.json", home, "", 501, func(string, ...string) (string, error) {
		return "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(path, "LaunchAgents") {
		t.Fatalf("path %s", path)
	}
}

func TestWindowsTaskRestartsAndStartsAtLogon(t *testing.T) {
	xml := windowsTaskXML(`C:\Program Files\fleet-agent.exe`, `C:\Users\me\agent.json`)
	if !strings.Contains(xml, "LogonTrigger") || !strings.Contains(xml, "RestartOnFailure") || !strings.Contains(xml, "PT1M") {
		t.Fatalf("xml %s", xml)
	}
	home := t.TempDir()
	var got []string
	path, err := installService("task", `C:\fleet-agent.exe`, `C:\agent.json`, home, "", 0, func(name string, args ...string) (string, error) {
		got = append(got, name+" "+strings.Join(args, " "))
		return "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 2 || raw[0] != 0xFF || raw[1] != 0xFE {
		t.Fatal("task xml is not UTF-16 LE")
	}
	if !strings.Contains(decodeUTF16(raw), "LogonTrigger") {
		t.Fatal("decoded xml missing trigger")
	}
	if len(got) != 1 || !strings.Contains(got[0], "schtasks /Create") {
		t.Fatalf("calls %v", got)
	}
	st, err := serviceStatus("task", home, "", 0, func(string, ...string) (string, error) {
		return "Status: Ready\n", nil
	})
	if err != nil || !st.Installed || st.Running {
		t.Fatalf("status %+v %v", st, err)
	}
	missing, err := serviceStatus("task", home, "", 0, func(string, ...string) (string, error) {
		return "ERROR: The system cannot find the file specified", errors.New("exit status 1")
	})
	if err != nil || missing.Installed {
		t.Fatalf("missing %+v %v", missing, err)
	}
}

func TestSystemdStatusParse(t *testing.T) {
	st, err := serviceStatus("systemd", t.TempDir(), "", 0, func(string, ...string) (string, error) {
		return "LoadState=loaded\nActiveState=active\nUnitFileState=enabled\n", nil
	})
	if err != nil || !st.Installed || !st.Running || !st.Enabled {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestFlagsFirst(t *testing.T) {
	got := flagsFirst([]string{"systemd", "--config", "/tmp/agent.json"})
	if len(got) != 3 || got[0] != "--config" || got[2] != "systemd" {
		t.Fatalf("%v", got)
	}
}

func TestInstallServiceReportsLoaderFailure(t *testing.T) {
	home := t.TempDir()
	path, err := installService("systemd", "fleet-agent", "agent.json", home, "", 0, func(string, ...string) (string, error) {
		return "", errors.New("no user bus")
	})
	if err == nil || !strings.Contains(err.Error(), "no user bus") {
		t.Fatalf("err %v", err)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatal(statErr)
	}
}

func decodeUTF16(b []byte) string {
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		b = b[2:]
	}
	if len(b)%2 == 1 {
		b = b[:len(b)-1]
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[i*2]) | uint16(b[i*2+1])<<8
	}
	return string(utf16.Decode(u))
}

func TestControlService(t *testing.T) {
	var got []string
	run := func(name string, args ...string) (string, error) {
		got = append(got, name+" "+strings.Join(args, " "))
		return "", nil
	}
	if err := controlService("systemd", "restart", 0, run); err != nil {
		t.Fatal(err)
	}
	if err := controlService("launchd", "stop", 7, run); err != nil {
		t.Fatal(err)
	}
	if err := controlService("task", "start", 0, run); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(got, "\n")
	for _, want := range []string{
		"systemctl --user restart mcp-fleet-agent.service",
		"launchctl bootout gui/7/com.mcp-fleet.agent",
		"schtasks /Run /TN mcp-fleet-agent",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in %s", want, joined)
		}
	}
}
