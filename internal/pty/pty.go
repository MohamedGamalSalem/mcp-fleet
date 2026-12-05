// Package pty starts a process attached to a terminal.
// Unix uses the kernel pty. Windows uses a ConPTY.
package pty

import (
	"io"
	"sync"
)

// Console is one running terminal process.
// Read returns output. Write sends input.
type Console struct {
	r    io.ReadCloser
	w    io.WriteCloser
	wait func() error
	kill func()
	once sync.Once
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
	return c.wait()
}

// Kill stops the process. It does not close the terminal pipes.
func (c *Console) Kill() {
	if c != nil && c.kill != nil {
		c.kill()
	}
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
