package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/desktop"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/version"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "dashboard":
		if err := dashboard(os.Args[2:], os.Stdin, os.Stdout, desktop.Open); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "join":
		if err := join(os.Args[2:], os.Stdin, os.Stdout); err != nil && !errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "enroll":
		if err := enroll(os.Args[2:]); err != nil && !errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "doctor":
		if err := doctor(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "report-system":
		if err := reportSystem(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "run":
		if err := run(os.Args[2:]); err != nil && !errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "print-service":
		if err := printService(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "service":
		if err := serviceCmd(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "version", "--version", "-version":
		fmt.Println(version.Version)
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `mcp-fleet agent %s

Usage:
  fleet-agent dashboard [--config PATH | --relay URL] [--print]
  fleet-agent join [--config PATH]
  fleet-agent enroll --relay URL --name NAME --root DIR [--run] [--read-only] [--report-system] [--code CODE] [--root DIR] [--config PATH] [--browser-origin ORIGIN] [--computer-use] [--docker-sandbox] [--docker-image IMAGE] [--docker-network NAME] [--tls-cert file --tls-key file] [--tls-ca file]
  fleet-agent run [--config PATH] [--dashboard-terminal] [--report-system] [--approval] [--no-keep-awake] [--browser-origin ORIGIN] [--computer-use]
  fleet-agent doctor [--config PATH]
  fleet-agent report-system on|off [--config PATH]
  fleet-agent service install|uninstall|start|stop|restart|status [--config PATH]
  fleet-agent print-service systemd|launchd|task [--config PATH]

--root is an allow-list. File tools and command working directories must stay
inside one of those directories. run_command is still a shell running as the
user who started the agent, unless --docker-sandbox is set. See the README
security section.

service install writes a user unit and loads it. It starts at login and
restarts after a crash. print-service only writes the unit text.
--no-keep-awake lets the machine sleep while a job or command runs.
join guides you through sharing one folder read-only with a trusted relay.
Without --code, enroll prints a one-time pairing code and waits for approval.
Add --run to start immediately after pairing. Use doctor to check setup.
--dashboard-terminal allows a verified owner to start an interactive shell
as this user for this run only. It requires a private HTTPS relay and a
writable, non-elevated agent without approval mode or Docker sandboxing.
System reporting is opt-in. Clients with read access can see reported metrics.
`, version.Version)
}

func configPath(flagValue string) (string, error) {
	if flagValue != "" {
		return filepath.Abs(flagValue)
	}
	return agent.DefaultConfigPath()
}

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func enroll(args []string) error {
	fs := flag.NewFlagSet("enroll", flag.ContinueOnError)
	start := fs.Bool("run", false, "start the agent in the foreground after enrollment")
	readOnly := fs.Bool("read-only", false, "only allow listing, reading and searching files on this device")
	report := fs.Bool("report-system", false, "share system health with clients that have read access")
	relay := fs.String("relay", "", "relay base URL, for example http://127.0.0.1:8787")
	code := fs.String("code", "", "one-time enrollment code")
	name := fs.String("name", "", "machine name, must match the code")
	config := fs.String("config", "", "config path (default is the user config dir)")
	var roots stringList
	fs.Var(&roots, "root", "allowed root directory (repeatable)")
	approval := fs.Bool("approval", false, "require approval for mutating tools and commands")
	tlsCert := fs.String("tls-cert", "", "client certificate presented to the relay")
	tlsKey := fs.String("tls-key", "", "private key for --tls-cert")
	tlsCA := fs.String("tls-ca", "", "PEM CA for the relay certificate")
	dockerSandbox := fs.Bool("docker-sandbox", false, "run shell commands in a container")
	dockerImage := fs.String("docker-image", "", "container image (default alpine:3.22)")
	dockerNetwork := fs.String("docker-network", "", "docker network (default none)")
	noKeep := fs.Bool("no-keep-awake", false, "allow the machine to sleep while jobs and commands run")
	var browserOrigins stringList
	fs.Var(&browserOrigins, "browser-origin", "allowed http/https origin for the browser tool (repeatable)")
	computerUse := fs.Bool("computer-use", false, "enable desktop screenshots and input events")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if *relay == "" || *name == "" || len(roots) == 0 {
		return fmt.Errorf("--relay, --name, and at least one --root are required")
	}
	if (*tlsCert == "") != (*tlsKey == "") {
		return fmt.Errorf("--tls-cert and --tls-key must be set together")
	}
	parsedOrigins, err := agent.ParseBrowserOrigins([]string(browserOrigins))
	if err != nil {
		return err
	}
	path, err := configPath(*config)
	if err != nil {
		return err
	}
	guided := *start || *readOnly
	if guided {
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("config already exists at %q; use fleet-agent run with this config or choose another --config path", path)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	check := checkRelayURL
	if guided {
		check = checkPrivateRelay
	}
	if err := check(*relay); err != nil {
		return err
	}
	if *readOnly && (*computerUse || *dockerSandbox || len(browserOrigins) > 0) {
		return errors.New("read-only devices do not use desktop, browser or shell tools")
	}
	// User services can start in a different working directory.
	for i, root := range roots {
		if root == "" {
			return errors.New("--root must be a directory")
		}
		roots[i], err = filepath.Abs(root)
		if err != nil {
			return err
		}
	}
	for _, file := range []*string{tlsCert, tlsKey, tlsCA} {
		if *file != "" {
			*file, err = filepath.Abs(*file)
			if err != nil {
				return err
			}
		}
	}
	cfg := agent.Config{
		RelayURL:        *relay,
		Name:            *name,
		ReadOnly:        *readOnly,
		ReportSystem:    *report,
		AllowedRoots:    []string(roots),
		RequireApproval: *approval || *readOnly,
		TLSCert:         *tlsCert,
		TLSKey:          *tlsKey,
		TLSCA:           *tlsCA,
		DockerSandbox:   *dockerSandbox,
		DockerImage:     *dockerImage,
		DockerNetwork:   *dockerNetwork,
		BrowserOrigins:  parsedOrigins,
		ComputerUse:     *computerUse,
	}
	if *noKeep {
		off := false
		cfg.KeepAwake = &off
	}
	// Validate all local settings before consuming a single-use code.
	if _, err := agent.New(cfg, nil); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if guided {
		if err := checkConfigLocation(path, roots); err != nil {
			return err
		}
	}
	ctx := context.Background()
	httpClient, err := cfg.HTTPClient()
	if err != nil {
		return err
	}
	if guided {
		httpClient = noRedirects(httpClient)
	}
	var id, cred string
	if *code == "" {
		var pairCode string
		pairCode, cred, err = agent.BeginPair(ctx, *relay, *name, httpClient)
		if err != nil {
			return err
		}
		fmt.Printf("pairing code: %s\n", pairCode)
		fmt.Printf("Open %s/admin/pair and approve %s within 10 minutes.\n", strings.TrimRight(*relay, "/"), *name)
		waitCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		id, err = agent.WaitPair(waitCtx, *relay, pairCode, httpClient)
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("pairing timed out after 10 minutes. Start again to get a new code")
		}
		if err != nil {
			return err
		}
	} else {
		id, cred, err = agent.EnrollRemoteClient(ctx, *relay, *code, *name, httpClient)
		if err != nil {
			return err
		}
	}
	cfg.MachineID, cfg.Credential = id, cred
	save := agent.SaveConfig
	if guided {
		save = agent.SaveNewConfig
	}
	if err := save(path, cfg); err != nil {
		return err
	}
	fmt.Printf("enrolled %s\nconfig: %s\n", *name, path)
	if *start {
		fmt.Println("Leave this window open to stay connected. Ctrl+C disconnects.")
		return run([]string{"--config", path})
	}
	fmt.Printf("Next: fleet-agent run --config %q\n", path)
	return nil
}

func run(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	config := fs.String("config", "", "config path")
	approval := fs.Bool("approval", false, "require approval even if the config says otherwise")
	terminal := fs.Bool("dashboard-terminal", false, "allow the passkey owner to open a shell as this user for this run")
	report := fs.Bool("report-system", false, "share system health with read clients for this run")
	noKeep := fs.Bool("no-keep-awake", false, "allow the machine to sleep while jobs and commands run")
	var browserOrigins stringList
	fs.Var(&browserOrigins, "browser-origin", "allowed http/https origin for the browser tool (repeatable)")
	computerUse := fs.Bool("computer-use", false, "enable desktop screenshots and input events even if the config says otherwise")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(flagsFirst(args)); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	path, err := configPath(*config)
	if err != nil {
		return err
	}
	cfg, err := agent.LoadConfig(path)
	if err != nil {
		return err
	}
	cfg.StatusPath = agent.StatusFile(path)
	cfg.DashboardTerminal = *terminal
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "report-system" {
			cfg.ReportSystem = *report
		}
	})
	if *approval {
		cfg.RequireApproval = true
	}
	if *noKeep {
		off := false
		cfg.KeepAwake = &off
	}
	if len(browserOrigins) > 0 {
		parsedOrigins, err := agent.ParseBrowserOrigins([]string(browserOrigins))
		if err != nil {
			return err
		}
		cfg.BrowserOrigins = parsedOrigins
	}
	if *computerUse {
		cfg.ComputerUse = true
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ag, err := agent.New(cfg, log)
	if err != nil {
		return err
	}
	if cfg.DashboardTerminal {
		log.Warn("dashboard terminal enabled for this run. The relay owner can reach everything this OS user can access, including files outside shared folders.")
	}
	if cfg.ReadOnly {
		log.Info("read-only mode: file listing, reading and search only")
	} else if cfg.RequireApproval {
		ag.Approver = &agent.StdinApprover{In: os.Stdin, Out: os.Stderr}
		log.Info("approval mode on; mutating tools wait for 'approve <id>' on stdin")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Info("agent starting", "name", cfg.Name, "relay", cfg.RelayURL, "roots", cfg.AllowedRoots)
	if cfg.DockerSandbox {
		image := cfg.DockerImage
		if image == "" {
			image = "alpine:3.22"
		}
		network := cfg.DockerNetwork
		if network == "" {
			network = "none"
		}
		log.Info("docker sandbox", "image", image, "network", network)
	}
	if len(cfg.BrowserOrigins) > 0 {
		log.Info("browser tool enabled", "origins", cfg.BrowserOrigins)
	}
	if cfg.ComputerUse {
		log.Info("computer use enabled")
	}
	return ag.Run(ctx)
}

func serviceCmd(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("service requires install, uninstall, or status")
	}
	action := args[0]
	switch action {
	case "install", "uninstall", "status", "start", "stop", "restart":
	default:
		return fmt.Errorf("unknown service command %q", action)
	}
	fs := flag.NewFlagSet("service "+action, flag.ContinueOnError)
	config := fs.String("config", "", "config path")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(flagsFirst(args[1:])); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	kind, err := serviceKind()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	switch action {
	case "start", "stop", "restart":
		return controlService(kind, action, os.Getuid(), runExternal)
	case "install":
		path, err := configPath(*config)
		if err != nil {
			return err
		}
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("config %s: %w", path, err)
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		installed, err := installService(kind, exe, path, home, os.Getenv("XDG_CONFIG_HOME"), os.Getuid(), runExternal)
		if err != nil {
			return err
		}
		fmt.Printf("installed %s\n", installed)
		return nil
	case "uninstall":
		if err := uninstallService(kind, home, os.Getenv("XDG_CONFIG_HOME"), os.Getuid(), runExternal); err != nil {
			return err
		}
		fmt.Println("uninstalled")
		return nil
	default:
		st, err := serviceStatus(kind, home, os.Getenv("XDG_CONFIG_HOME"), os.Getuid(), runExternal)
		if err != nil {
			return err
		}
		fmt.Printf("installed: %s\nrunning: %s\nenabled: %s\n", yesNo(st.Installed), yesNo(st.Running), yesNo(st.Enabled))
		if st.Detail != "" {
			fmt.Println(st.Detail)
		}
		return nil
	}
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

func runExternal(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	var buf bytes.Buffer
	cmd.Stdout = io.MultiWriter(os.Stdout, &buf)
	cmd.Stderr = io.MultiWriter(os.Stderr, &buf)
	err := cmd.Run()
	return buf.String(), err
}

func printService(args []string) error {
	fs := flag.NewFlagSet("print-service", flag.ContinueOnError)
	config := fs.String("config", "", "config path")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(flagsFirst(args)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: fleet-agent print-service systemd|launchd|task")
	}
	path, err := configPath(*config)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		exe = "fleet-agent"
	}
	switch fs.Arg(0) {
	case "systemd":
		fmt.Print(systemdUnit(exe, path))
	case "launchd":
		fmt.Print(launchdPlist(exe, path))
	case "task":
		fmt.Print(windowsTaskXML(exe, path))
	default:
		return fmt.Errorf("unknown service kind %q", fs.Arg(0))
	}
	return nil
}

// flagsFirst moves flags in front of positionals so --config may follow a kind.
func flagsFirst(args []string) []string {
	var flags, rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flags = append(flags, a)
			name := strings.TrimLeft(strings.SplitN(a, "=", 2)[0], "-")
			if !strings.Contains(a, "=") && takesValue(name) && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		rest = append(rest, a)
	}
	return append(flags, rest...)
}

func takesValue(name string) bool {
	switch name {
	case "config", "relay", "code", "name", "root", "db", "listen", "ttl", "browser-origin":
		return true
	default:
		return false
	}
}
