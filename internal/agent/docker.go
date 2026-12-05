package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const defaultDockerImage = "alpine:3.22"

var (
	dockerImageName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/-]{0,200}$`)
	dockerNetworkName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	envName           = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Docker runs run_command and start_job inside a container.
// File tools stay on the host. A nil Docker means the host shell.
type Docker struct {
	Image   string
	Network string
	Roots   []string
}

func (d *Docker) validate() error {
	if d == nil {
		return nil
	}
	if !dockerSupported() {
		return fmt.Errorf("docker sandbox is supported on linux and macOS")
	}
	if !dockerImageName.MatchString(d.Image) {
		return fmt.Errorf("docker image %q is not a single image name", d.Image)
	}
	if !dockerNetworkName.MatchString(d.Network) {
		return fmt.Errorf("docker network %q is not a network name", d.Network)
	}
	if len(d.Roots) == 0 {
		return fmt.Errorf("docker sandbox needs an allowed root to mount")
	}
	for _, root := range d.Roots {
		if strings.ContainsAny(root, ":\n") {
			return fmt.Errorf("docker sandbox cannot mount %q", root)
		}
	}
	return nil
}

// command returns a docker run process. cleanup removes the container if the
// client dies before the daemon's --rm handler runs.
func (d *Docker) command(command, cwd string, env []string) (*exec.Cmd, func(), error) {
	if err := d.validate(); err != nil {
		return nil, nil, err
	}
	name, err := dockerContainerName()
	if err != nil {
		return nil, nil, err
	}
	args := []string{
		"run", "--rm", "--name", name,
		"--network", d.Network,
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--read-only",
		"--tmpfs", "/tmp:rw,nosuid,nodev,size=64m",
		"--pids-limit", "256",
		"--label", "mcp-fleet=sandbox",
	}
	if user, ok := dockerUser(); ok {
		args = append(args, "--user", user)
	}
	for _, root := range d.Roots {
		args = append(args, "-v", root+":"+root)
	}
	args = append(args, "-w", cwd)
	seenPath := false
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || !envName.MatchString(k) {
			return nil, nil, fmt.Errorf("invalid environment variable %q", k)
		}
		if k == "PATH" {
			seenPath = true
		}
		args = append(args, "-e", kv)
	}
	if !seenPath {
		args = append(args, "-e", "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	}
	args = append(args, d.Image, "sh", "-c", command)
	cmd := exec.Command("docker", args...)
	setProcessGroup(cmd)
	return cmd, func() { removeContainer(name) }, nil
}

func dockerContainerName() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "mcp-fleet-" + hex.EncodeToString(b[:]), nil
}

func removeContainer(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "docker", "rm", "-f", name).Run()
}
