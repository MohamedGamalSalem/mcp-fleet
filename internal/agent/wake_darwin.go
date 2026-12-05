//go:build darwin

package agent

import (
	"fmt"
	"os/exec"
	"time"
)

func platformWaker() waker { return caffeinateWaker{} }

// caffeinateWaker runs caffeinate, which takes an IOPMAssertion, until stop
// kills it. -i blocks idle sleep. -s blocks system sleep on AC power.
type caffeinateWaker struct{}

func (caffeinateWaker) start() (func(), error) {
	path, err := exec.LookPath("caffeinate")
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path, "-i", "-s")
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		if err == nil {
			err = fmt.Errorf("exited immediately")
		}
		return nil, fmt.Errorf("caffeinate: %w", err)
	case <-time.After(200 * time.Millisecond):
	}
	return func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-exited
	}, nil
}
