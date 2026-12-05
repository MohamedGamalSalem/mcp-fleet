package pty

import "os/exec"

// Start runs cmd attached to a new terminal of the given size.
// cols and rows default to 80 and 24 when they are not positive.
func Start(cmd *exec.Cmd, cols, rows int) (*Console, error) {
	return startCmd(cmd, cols, rows)
}
