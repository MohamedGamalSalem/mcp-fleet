//go:build tray

package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
	"github.com/getlantern/systray"
)

func main() {
	handled, err := dispatch(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if handled {
		return
	}
	systray.Run(onReady, func() {})
}

func onReady() {
	path, err := agent.DefaultConfigPath()
	if err != nil {
		systray.SetTooltip(err.Error())
	}
	systray.SetTitle("mcp-fleet")
	systray.SetTooltip("mcp-fleet")
	status := systray.AddMenuItem("disconnected", "connection")
	status.Disable()
	systray.AddSeparator()
	start := systray.AddMenuItem("Start", "start the user service")
	stop := systray.AddMenuItem("Stop", "stop the user service")
	restart := systray.AddMenuItem("Restart", "restart the user service")
	login := systray.AddMenuItemCheckbox("Start at login", "install or remove the user service", false)
	awake := systray.AddMenuItemCheckbox("Keep awake", "hold a sleep lock while commands run", true)
	logs := systray.AddMenuItem("Open logs", "show recent service logs")
	dash := systray.AddMenuItem("Open dashboard", "open /admin in a browser")
	systray.AddSeparator()
	quit := systray.AddMenuItem("Quit", "quit the tray")

	go func() {
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			refreshTray(path, status, awake, login)
			<-tick.C
		}
	}()

	for {
		select {
		case <-start.ClickedCh:
			_ = runAgent("service", "start", "--config", path)
		case <-stop.ClickedCh:
			_ = runAgent("service", "stop", "--config", path)
		case <-restart.ClickedCh:
			_ = runAgent("service", "restart", "--config", path)
		case <-login.ClickedCh:
			if login.Checked() {
				_ = runAgent("service", "uninstall", "--config", path)
				login.Uncheck()
			} else {
				_ = runAgent("service", "install", "--config", path)
				login.Check()
			}
		case <-awake.ClickedCh:
			on := !awake.Checked()
			if err := SetKeepAwake(path, on); err == nil {
				if on {
					awake.Check()
				} else {
					awake.Uncheck()
				}
				_ = runAgent("service", "restart", "--config", path)
			}
		case <-logs.ClickedCh:
			name, args := logsCommand()
			cmd := execCommand(name, args...)
			_ = cmd.Start()
		case <-dash.ClickedCh:
			if cfg, err := agent.LoadConfig(path); err == nil {
				_ = openURL(DashboardURL(cfg.RelayURL))
			}
		case <-quit.ClickedCh:
			systray.Quit()
			return
		}
	}
}

func refreshTray(path string, status, awake, login *systray.MenuItem) {
	if st, err := ReadStatus(agent.StatusFile(path)); err == nil {
		if st.Connected {
			status.SetTitle("connected · " + st.Name + " · " + st.RelayURL)
		} else {
			status.SetTitle("disconnected · " + st.Name + " · " + st.RelayURL)
		}
	}
	if cfg, err := agent.LoadConfig(path); err == nil {
		if cfg.KeepAwake == nil || *cfg.KeepAwake {
			awake.Check()
		} else {
			awake.Uncheck()
		}
	}
	if out, err := runCapture(agentExecutable(), "service", "status", "--config", path); err == nil && strings.Contains(out, "installed: yes") {
		login.Check()
	} else {
		login.Uncheck()
	}
}

func runCapture(name string, args ...string) (string, error) {
	cmd := execCommand(name, args...)
	b, err := cmd.CombinedOutput()
	return string(b), err
}
