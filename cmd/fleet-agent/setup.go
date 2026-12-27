package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/version"
)

func reportSystem(args []string) error {
	fs := flag.NewFlagSet("report-system", flag.ContinueOnError)
	config := fs.String("config", "", "config path")
	if err := fs.Parse(flagsFirst(args)); err != nil {
		return err
	}
	if fs.NArg() != 1 || (fs.Arg(0) != "on" && fs.Arg(0) != "off") {
		return errors.New("usage: fleet-agent report-system on|off [--config PATH]")
	}
	path, err := configPath(*config)
	if err != nil {
		return err
	}
	if err := agent.SetReportSystem(path, fs.Arg(0) == "on"); err != nil {
		return err
	}
	fmt.Printf("System reporting is %s in %s. Restart the agent to apply.\n", fs.Arg(0), path)
	return nil
}

func checkRelayURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("use an HTTP or HTTPS relay URL without credentials, query or fragment")
	}
	path := strings.TrimRight(u.Path, "/")
	if strings.HasSuffix(path, "/mcp") || strings.HasSuffix(path, "/admin") || strings.HasSuffix(path, "/admin/pair") {
		return errors.New("use the relay base URL, for example https://relay.example.com, without /mcp or /admin")
	}
	return nil
}

// Guided pairing must use a trusted HTTPS endpoint off this machine.
func checkPrivateRelay(raw string) error {
	if err := checkRelayURL(raw); err != nil {
		return err
	}
	u, _ := url.Parse(raw)
	if u.Scheme != "https" && !net.ParseIP(u.Hostname()).IsLoopback() && !strings.EqualFold(u.Hostname(), "localhost") {
		return errors.New("use an HTTPS address for a relay on another computer")
	}
	return nil
}

func noRedirects(client *http.Client) *http.Client {
	if client == nil {
		client = &http.Client{}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

func checkConfigLocation(path string, roots []string) error {
	if file, err := filepath.EvalSymlinks(path); err == nil {
		path = file
	} else if !os.IsNotExist(err) {
		return err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return err
	}
	for _, root := range roots {
		root, err := filepath.Abs(root)
		if err != nil {
			return err
		}
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			return err
		}
		if rel, err := filepath.Rel(root, dir); err == nil && filepath.IsLocal(rel) {
			return errors.New("keep the machine credential private: choose a --config path outside every --root")
		}
	}
	return nil
}

// doctor checks the saved settings and the public health endpoint without
// opening a duplicate WebSocket or sending a machine bearer credential.
func doctor(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	config := fs.String("config", "", "path to the saved agent configuration")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: fleet-agent doctor [--config PATH]")
	}
	path, err := configPath(*config)
	if err != nil {
		return err
	}
	cfg, err := agent.LoadConfig(path)
	if os.IsNotExist(err) {
		return fmt.Errorf("no configuration at %q; run fleet-agent enroll or pass --config with your existing file", path)
	}
	if err != nil {
		return fmt.Errorf("check the agent configuration at %q: %w", path, err)
	}
	if err := checkRelayURL(cfg.RelayURL); err != nil {
		return err
	}
	fmt.Fprintf(out, "Agent %s  ·  %s\nConfig: %s\n", version.Version, cfg.Name, path)
	if _, err := agent.New(cfg, nil); err != nil {
		return fmt.Errorf("check the saved roots, TLS files and settings: %w", err)
	}
	if err := checkConfigLocation(path, cfg.AllowedRoots); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o077 != 0 {
			return errors.New("agent config is accessible to other users; restrict it to the owner with chmod 600")
		}
	}
	if cfg.ReadOnly {
		fmt.Fprintln(out, "Access: read only")
	}
	fmt.Fprintf(out, "OK  %d configured folder(s) found\nSystem reporting: %s\n", len(cfg.AllowedRoots), yesNo(cfg.ReportSystem))
	client, err := cfg.HTTPClient()
	if err != nil {
		return err
	}
	client = noRedirects(client)
	client.Timeout = 5 * time.Second
	base := strings.TrimRight(cfg.RelayURL, "/")
	res, err := client.Get(base + "/healthz")
	if err != nil {
		return fmt.Errorf("relay unreachable; check that it is running, the address and TLS trust: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("relay health returned HTTP %d; check the relay URL, proxy and --allow list", res.StatusCode)
	}
	var health struct{ OK bool }
	if err := json.NewDecoder(io.LimitReader(res.Body, 1024)).Decode(&health); err != nil || !health.OK {
		return errors.New("unexpected health response; check that the URL points to a Fleet relay")
	}
	fmt.Fprintf(out, "OK  Relay reachable\nDashboard: %s/admin\nMCP URL: %s/mcp\n", base, base)
	fmt.Fprintln(out, "Check the dashboard for live agent status. Start fleet-agent run if the agent is stopped.")
	return nil
}
