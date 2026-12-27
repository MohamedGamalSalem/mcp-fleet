// Package pty starts a process attached to a terminal.
// Unix uses the kernel pty. Windows uses a ConPTY.
package pty

import (
	"errors"
	"fmt"
	"io"
	"sync"
)

// Console is one running terminal process.
// Read returns output. Write sends input.
type Console struct {
	r       io.ReadCloser
	w       io.WriteCloser
	wait    func() error
	kill    func()
	resize  func(int, int) error
	release func()
	mu      sync.Mutex
	ended   bool
	once    sync.Once
}

// Read reads terminal output.
func (c *Console) Read(p []byte) (int, error) {
	if c == nil || c.r == nil {
		return 0, io.EOF
	}
	return c.r.Read(p)
}

// Write sends input to the terminal.
func (c *Console) Write(p []byte) (int, error) {
	if c == nil || c.w == nil {
		return 0, io.ErrClosedPipe
	}
	return c.w.Write(p)
}

// Wait blocks until the process exits.
func (c *Console) Wait() error {
	if c == nil || c.wait == nil {
		return nil
	}
	err := c.wait()
	c.mu.Lock()
	c.ended = true
	c.mu.Unlock()
	if c.release != nil {
		c.release()
	}
	return err
}

// Kill stops the process. It does not close the terminal pipes.
func (c *Console) Kill() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ended && c.kill != nil {
		c.kill()
	}
}

// Resize sets columns and rows without racing process handle cleanup.
func (c *Console) Resize(cols, rows int) error {
	if cols < 1 || rows < 1 || cols > 500 || rows > 200 {
		return errors.New("invalid terminal size")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended || c.resize == nil {
		return io.ErrClosedPipe
	}
	return c.resize(cols, rows)
}

type exitStatus int

func (e exitStatus) Error() string { return fmt.Sprintf("exit status %d", e) }
func (e exitStatus) ExitCode() int { return int(e) }

// ExitCode returns the process exit code, or -1 for an interrupted process.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	if status, ok := err.(interface{ ExitCode() int }); ok {
		return status.ExitCode()
	}
	return -1
}

// Close kills the process and closes the terminal.
func (c *Console) Close() error {
	if c == nil {
		return nil
	}
	var err error
	c.once.Do(func() {
		c.Kill()
		if c.w != nil && (c.r == nil || differentCloser(c.r, c.w)) {
			err = c.w.Close()
		}
		if c.r != nil {
			if e := c.r.Close(); err == nil {
				err = e
			}
		}
	})
	return err
}

func differentCloser(a, b io.Closer) bool {
	return a != b
}
