package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/version"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "enroll":
		if err := enroll(os.Args[2:]); err != nil {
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
  fleet-agent enroll --relay URL --code CODE --name NAME --root DIR [--root DIR] [--config PATH] [--docker-sandbox] [--docker-image IMAGE] [--docker-network NAME]
  fleet-agent run [--config PATH] [--approval]
  fleet-agent print-service systemd|launchd [--config PATH]

--root is an allow-list. File tools and command working directories must stay
inside one of those directories. run_command is still a shell running as the
user who started the agent, unless --docker-sandbox is set. See the README
security section.

Service install is not automatic. print-service writes a unit you can install.
`, version.Version)
}

func configPath(flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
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
	relay := fs.String("relay", "", "relay base URL, for example http://127.0.0.1:8787")
	code := fs.String("code", "", "one-time enrollment code")
	name := fs.String("name", "", "machine name, must match the code")
	config := fs.String("config", "", "config path (default is the user config dir)")
	var roots stringList
	fs.Var(&roots, "root", "allowed root directory (repeatable)")
	approval := fs.Bool("approval", false, "require approval for mutating tools and commands")
	dockerSandbox := fs.Bool("docker-sandbox", false, "run shell commands in a container")
	dockerImage := fs.String("docker-image", "", "container image (default alpine:3.22)")
	dockerNetwork := fs.String("docker-network", "", "docker network (default none)")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *relay == "" || *code == "" || *name == "" || len(roots) == 0 {
		return fmt.Errorf("--relay, --code, --name, and at least one --root are required")
	}
	path, err := configPath(*config)
	if err != nil {
		return err
	}
	ctx := context.Background()
	id, cred, err := agent.EnrollRemote(ctx, *relay, *code, *name)
	if err != nil {
		return err
	}
	cfg := agent.Config{
		RelayURL:        *relay,
		Name:            *name,
		MachineID:       id,
		Credential:      cred,
		AllowedRoots:    []string(roots),
		RequireApproval: *approval,
		DockerSandbox:   *dockerSandbox,
		DockerImage:     *dockerImage,
		DockerNetwork:   *dockerNetwork,
	}
	if err := agent.SaveConfig(path, cfg); err != nil {
		return err
	}
	fmt.Printf("enrolled %s\nconfig: %s\nNext: fleet-agent run --config %s\n", *name, path, path)
	return nil
}

func run(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	config := fs.String("config", "", "config path")
	approval := fs.Bool("approval", false, "require approval even if the config says otherwise")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	path, err := configPath(*config)
	if err != nil {
		return err
	}
	cfg, err := agent.LoadConfig(path)
	if err != nil {
		return err
	}
	if *approval {
		cfg.RequireApproval = true
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ag, err := agent.New(cfg, log)
	if err != nil {
		return err
	}
	if cfg.RequireApproval {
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
	return ag.Run(ctx)
}

func printService(args []string) error {
	fs := flag.NewFlagSet("print-service", flag.ContinueOnError)
	config := fs.String("config", "", "config path")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: fleet-agent print-service systemd|launchd")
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
	default:
		return fmt.Errorf("unknown service kind %q", fs.Arg(0))
	}
	return nil
}
