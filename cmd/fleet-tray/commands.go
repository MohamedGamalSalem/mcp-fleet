package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
)

// dispatch runs a tray subcommand. handled is false when the caller should
// open the menu, which only the cgo build can do.
func dispatch(args []string) (handled bool, err error) {
	if len(args) == 0 {
		return false, nil
	}
	path, rest := splitConfig(args)
	if len(rest) == 0 {
		return false, nil
	}
	if path == "" {
		path, err = agent.DefaultConfigPath()
		if err != nil {
			return true, err
		}
	}
	switch rest[0] {
	case "help", "-h", "--help":
		fmt.Fprintf(os.Stderr, "fleet-tray [--config PATH] status|keep-awake on|off|dashboard|logs|service start|stop|restart|install|uninstall\n")
		return true, nil
	case "status":
		st, err := ReadStatus(agent.StatusFile(path))
		if err != nil {
			return true, err
		}
		state := "disconnected"
		if st.Connected {
			state = "connected"
		}
		fmt.Printf("%s\t%s\t%s\n", state, st.Name, st.RelayURL)
		return true, nil
	case "keep-awake":
		if len(rest) != 2 || (rest[1] != "on" && rest[1] != "off") {
			return true, fmt.Errorf("keep-awake requires on or off")
		}
		if err := SetKeepAwake(path, rest[1] == "on"); err != nil {
			return true, err
		}
		fmt.Printf("keep-awake %s\n", rest[1])
		return true, nil
	case "dashboard":
		cfg, err := agent.LoadConfig(path)
		if err != nil {
			return true, err
		}
		return true, openURL(DashboardURL(cfg.RelayURL))
	case "logs":
		name, logArgs := logsCommand()
		cmd := execCommand(name, logArgs...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return true, cmd.Run()
	case "service":
		if len(rest) != 2 {
			return true, fmt.Errorf("service requires an action")
		}
		switch rest[1] {
		case "start", "stop", "restart", "install", "uninstall", "status":
		default:
			return true, fmt.Errorf("unknown service action %q", rest[1])
		}
		return true, runAgent("service", rest[1], "--config", path)
	default:
		return false, fmt.Errorf("unknown command %q", strings.Join(rest, " "))
	}
}

func splitConfig(args []string) (config string, rest []string) {
	for i := 0; i < len(args); i++ {
		if args[i] == "--config" && i+1 < len(args) {
			config = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	return config, rest
}
