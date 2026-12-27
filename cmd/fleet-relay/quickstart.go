package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/oauth"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/relay"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/sandbox"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func quickstart(args []string) error {
	fs := flag.NewFlagSet("quickstart", flag.ContinueOnError)
	open := fs.Bool("open", false, "open the local dashboard in the default browser")
	root := fs.String("root", "", "existing folder to share read-only (default: a separate sample folder)")
	port := fs.Int("port", 8787, "loopback port (0 chooses a free port)")
	report := fs.Bool("report-system", false, "share system health with read clients for this run")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 || *port < 0 || *port > 65535 {
		return errors.New("usage: fleet-relay quickstart [--open] [--root DIR] [--port 0..65535] [--report-system]")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return fmt.Errorf("could not start Fleet on port %d: %w\nCheck for another Fleet window. To use a free port, try fleet-relay quickstart --port 0", *port, err)
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runQuickstart(ctx, listener, quickstartOptions{
		base: filepath.Join(dir, "mcp-fleet", "quickstart"), root: *root, report: *report, open: *open,
		in: os.Stdin, out: os.Stdout,
	})
}

// Keep grants and credentials separate for each canonical root. Choosing a
// different project must never give an existing client access to that project.
func quickstartPaths(base, root string) (string, string, error) {
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", "", err
	}
	base, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", "", err
	}
	if root == "" {
		root = filepath.Join(base, "workspace")
		if err := os.Mkdir(root, 0o700); err == nil {
			const sample = "# Welcome to Fleet\n\nYour read-only connection works. Try listing this folder or searching for the word fleet.\n"
			if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(sample), 0o600); err != nil {
				return "", "", err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return "", "", err
		}
		if info, err := os.Lstat(root); err != nil || !info.IsDir() {
			return "", "", fmt.Errorf("expected a local sample directory at %q", root)
		}
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", fmt.Errorf("choose an existing folder with --root: %w", err)
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return "", "", fmt.Errorf("--root must be a directory: %q", root)
	}
	if _, err := (sandbox.Policy{Roots: []string{root}}).WithDefaults().Resolve(root); err != nil {
		return "", "", fmt.Errorf("choose a project outside protected folders: %w", err)
	}
	state := filepath.Join(base, "profiles")
	if info, err := os.Lstat(state); err == nil && !info.IsDir() {
		return "", "", fmt.Errorf("expected a private directory at %q", state)
	} else if err != nil && !os.IsNotExist(err) {
		return "", "", err
	}
	if containsDir(root, state) || containsDir(state, root) {
		return "", "", errors.New("choose a separate project folder with --root so that Fleet's private state stays outside it")
	}
	return root, filepath.Join(state, fmt.Sprintf("%x", sha256.Sum256([]byte(root)))), nil
}

func containsDir(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && filepath.IsLocal(rel)
}

// Publish the new database and agent identity together. A failed first run
// leaves no half-enrolled machine behind.
func initProfile(dir, root, origin string) error {
	if info, err := os.Lstat(dir); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("expected a private profile directory at %q", dir)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".start-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	st, err := store.Open(filepath.Join(stage, "fleet.db"))
	if err != nil {
		return err
	}
	const name = "local"
	code, err := st.CreateEnrollment(name, time.Minute)
	if err != nil {
		st.Close()
		return err
	}
	host, _ := os.Hostname()
	id, credential, err := st.Enroll(code, name, host, runtime.GOOS, runtime.GOARCH)
	closeErr := st.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	cfg := agent.Config{RelayURL: origin, Name: name, MachineID: id, Credential: credential, AllowedRoots: []string{root}, ReadOnly: true, RequireApproval: true}
	if err := agent.SaveConfig(filepath.Join(stage, "agent.json"), cfg); err != nil {
		return err
	}
	if err := os.Rename(stage, dir); err != nil {
		return fmt.Errorf("create quickstart profile: %w (another start may have finished first, retry)", err)
	}
	return nil
}

type quickstartOptions struct {
	base, root   string
	report, open bool
	in           io.Reader
	out          io.Writer
}

// Only called with the server's own loopback URL or the configured directory.
// No shell or browser-supplied argument. Never put an owner code in a URL.
func openDesktop(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/bin/open", target)
	case "windows":
		cmd = exec.Command("explorer.exe", target)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no desktop session")
		}
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func runQuickstart(ctx context.Context, listener net.Listener, opts quickstartOptions) error {
	origin := "http://" + listener.Addr().String()
	root, dir, err := quickstartPaths(opts.base, opts.root)
	if err != nil {
		return err
	}
	if err := initProfile(dir, root, origin); err != nil {
		return err
	}
	identity, err := agent.LoadConfig(filepath.Join(dir, "agent.json"))
	if err != nil {
		return fmt.Errorf("load quickstart identity: %w", err)
	}
	dbPath := filepath.Join(dir, "fleet.db")
	if _, err := os.Stat(dbPath); err != nil {
		return fmt.Errorf("restore the quickstart database: %w", err)
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	machine, err := st.AuthenticateMachine(identity.Credential)
	if err != nil || machine.ID != identity.MachineID || machine.Name != "local" {
		return fmt.Errorf("quickstart identity does not match the database in %q; restore the matching profile", dir)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	workspace := relay.LocalWorkspace{Root: root, ReportSystem: opts.report, Sample: opts.root == "", Stop: cancel}
	if opts.open {
		workspace.OpenFolder = func() error {
			info, err := os.Lstat(root)
			if err != nil || !info.IsDir() {
				return errors.New("shared folder is unavailable")
			}
			return openDesktop(root)
		}
	}
	server, err := relay.NewQuickstart(st, log, workspace)
	if err != nil {
		return err
	}
	server.PublicURL = origin
	// Always take the endpoint and allowed folder from this invocation.
	local, err := agent.New(agent.Config{
		RelayURL: origin, Name: machine.Name, MachineID: machine.ID, Credential: identity.Credential,
		AllowedRoots: []string{root}, ReadOnly: true, RequireApproval: true, ReportSystem: opts.report,
	}, log)
	if err != nil {
		return err
	}
	httpServer := &http.Server{Handler: server.Handler(), ReadHeaderTimeout: 10 * time.Second}
	serveErr := make(chan error, 1)
	go func() { serveErr <- httpServer.Serve(listener) }()
	agentDone := make(chan struct{})
	go func() {
		defer close(agentDone)
		_ = local.Run(ctx)
	}()
	defer func() {
		cancel()
		<-agentDone
		shutdown, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if err := httpServer.Shutdown(shutdown); err != nil {
			_ = httpServer.Close()
		}
	}()

	select {
	case <-ctx.Done():
		return nil
	case err := <-serveErr:
		return err
	case <-time.After(10 * time.Second):
		return errors.New("local agent could not connect in 10 seconds; check the warnings above and retry")
	case <-local.Ready():
	}

	out := opts.out
	fmt.Fprintln(out, "Fleet is ready on this computer. Keep this window open.")
	fmt.Fprintf(out, "\nDashboard  %s/admin\nMCP URL    %s/mcp\nFolder     %s (read only)\n", origin, origin, root)
	if !opts.open {
		fmt.Fprintf(out, "\nNew Codex connection (choose an unused name):\n  codex mcp add fleet-local --url %s/mcp\nAlready connected? Use codex mcp login fleet-local to sign in again.\n", origin)
	}
	fmt.Fprintln(out, "\nEnter the code below in your browser. Keep it private.")
	fmt.Fprintln(out, "Press Enter for another code. Ctrl+C stops Fleet.")
	lines := make(chan struct{})
	go func() {
		scanner := bufio.NewScanner(opts.in)
		for scanner.Scan() {
			if scanner.Text() == "" {
				select {
				case lines <- struct{}{}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	for {
		code, err := st.CreateApproval(oauth.ApprovalTTL)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "One-time code (15 min): %s\n", code)
		if opts.open {
			if err := openDesktop(origin + "/admin"); err != nil {
				fmt.Fprintf(out, "Open %s/admin in your browser to continue.\n", origin)
			}
			opts.open = false
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-serveErr:
			return err
		case <-lines:
		}
	}
}
