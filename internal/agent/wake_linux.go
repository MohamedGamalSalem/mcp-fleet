//go:build linux

package agent

import (
	"fmt"
	"os/exec"
	"time"
)

func platformWaker() waker { return inhibitWaker{} }

// inhibitWaker runs systemd-inhibit until stop closes the helper's stdin.
// The lock covers sleep and idle. No user session is not fatal.
type inhibitWaker struct{}

func (inhibitWaker) start() (func(), error) {
	path, err := exec.LookPath("systemd-inhibit")
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path,
		"--what=sleep:idle",
		"--who=fleet-agent",
		"--why=mcp-fleet job running",
		"--mode=block",
		"cat")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		_ = stdin.Close()
		if err == nil {
			err = fmt.Errorf("exited immediately")
		}
		return nil, fmt.Errorf("systemd-inhibit: %w", err)
	case <-time.After(200 * time.Millisecond):
	}
	return func() {
		_ = stdin.Close()
		select {
		case <-exited:
		case <-time.After(2 * time.Second):
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-exited
		}
	}, nil
}
