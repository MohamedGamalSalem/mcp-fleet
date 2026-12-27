package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
)

// join is the interactive path for a second computer. It cannot overwrite a
// prior identity or silently resume a configuration with broader privileges.
func join(args []string, in io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("join", flag.ContinueOnError)
	config := fs.String("config", "", "path for this device's configuration")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: fleet-agent join [--config PATH]")
	}
	path, err := configPath(*config)
	if err != nil {
		return err
	}
	cfg, err := agent.LoadConfig(path)
	if err == nil {
		if !cfg.ReadOnly || len(cfg.AllowedRoots) != 1 || cfg.DisableDefaultDenylist {
			return fmt.Errorf("your existing configuration at %s has different permissions. Use fleet-agent run for that device, or join with a separate --config path", path)
		}
		if err := checkPrivateRelay(cfg.RelayURL); err != nil {
			return err
		}
		if err := checkConfigLocation(path, cfg.AllowedRoots); err != nil {
			return err
		}
		fmt.Fprintf(out, "Reconnecting %s to %s. Sharing %s read-only. Ctrl+C disconnects.\n", cfg.Name, cfg.RelayURL, cfg.AllowedRoots[0])
		return run([]string{"--config", path})
	}
	if !os.IsNotExist(err) {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	host, _, _ = strings.Cut(host, ".")
	return promptJoin(in, out, path, host, filepath.Join(home, "Fleet Shared"), enroll)
}

func promptJoin(in io.Reader, out io.Writer, path, host, folder string, start func([]string) error) error {
	input := bufio.NewScanner(in)
	ask := func(prompt, fallback string) (string, error) {
		fmt.Fprint(out, prompt)
		if fallback != "" {
			fmt.Fprintf(out, " [%s]", fallback)
		}
		fmt.Fprint(out, ": ")
		if !input.Scan() {
			if err := input.Err(); err != nil {
				return "", err
			}
			return "", errors.New("setup canceled")
		}
		if answer := strings.TrimSpace(input.Text()); answer != "" {
			return answer, nil
		}
		return fallback, nil
	}

	fmt.Fprintln(out, "Join your Fleet. Use the address from Pair on a relay you trust.")
	fmt.Fprintln(out, "The relay itself can read your shared folder. Choose a folder without private files.")
	address, err := ask("Relay address", "")
	if err != nil {
		return err
	}
	address = strings.TrimRight(address, "/")
	for _, suffix := range []string{"/admin/pair", "/admin", "/mcp"} {
		if strings.HasSuffix(address, suffix) {
			address = strings.TrimSuffix(address, suffix)
			break
		}
	}
	if err := checkPrivateRelay(address); err != nil {
		return err
	}

	validName := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	if !validName.MatchString(host) {
		host = "my-computer"
	}
	name, err := ask("Computer name", host)
	if err != nil {
		return err
	}
	if !validName.MatchString(name) {
		return errors.New("choose a name of up to 64 letters, digits, hyphens or underscores, starting with a letter or digit")
	}

	fmt.Fprintln(out, "Press Enter for a new empty folder, or paste the path of a folder you want to share.")
	root, err := ask("Read-only folder", "")
	if err != nil {
		return err
	}
	create := root == ""
	if create {
		root = folder
		if info, err := os.Lstat(root); err == nil {
			if !info.IsDir() {
				return fmt.Errorf("choose another folder. %s is not a local directory", root)
			}
			answer, err := ask("The folder "+root+" already exists. Share its contents? Type yes to continue", "no")
			if err != nil {
				return err
			}
			if !strings.EqualFold(answer, "yes") {
				fmt.Fprintln(out, "Canceled. No connection made.")
				return nil
			}
			create = false
		} else if !os.IsNotExist(err) {
			return err
		}
	} else {
		root = strings.Trim(root, `"`)
		if !filepath.IsAbs(root) {
			return errors.New("use the full path to an existing folder")
		}
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			return err
		}
	}
	if !create {
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			return errors.New("choose an existing folder")
		}
	}
	fmt.Fprintf(out, "\nComputer: %s\nRelay: %s\nRead-only folder: %s\n", name, address, root)
	fmt.Fprintln(out, "This shares the computer name, OS and folder contents. Editing, shell access and system reporting are off.")
	confirm, err := ask("Request pairing? Type yes to continue", "no")
	if err != nil {
		return err
	}
	if !strings.EqualFold(confirm, "yes") {
		fmt.Fprintln(out, "Canceled. No connection made.")
		return nil
	}
	if create {
		if err := os.Mkdir(root, 0o700); err != nil {
			return err
		}
	}
	return start([]string{"--relay", address, "--name", name, "--root", root, "--config", path, "--read-only", "--run"})
}
