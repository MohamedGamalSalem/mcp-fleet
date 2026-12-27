//go:build darwin || linux

package pty

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

func startCmd(cmd *exec.Cmd, cols, rows int) (*Console, error) {
	master, slave, err := openPTY()
	if err != nil {
		return nil, err
	}
	defer slave.Close()
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	if err = setSize(master, cols, rows); err != nil {
		master.Close()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err = cmd.Start(); err != nil {
		master.Close()
		return nil, err
	}
	pid := cmd.Process.Pid
	return &Console{
		r: master, w: master, wait: cmd.Wait,
		resize: func(cols, rows int) error { return setSize(master, cols, rows) },
		kill: func() {
			// An interactive shell gives its foreground job a separate process group.
			// Only signal a group belonging to the session created above.
			if fg, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPGRP); err == nil && fg > 1 && fg != pid {
				if sid, err := unix.Getsid(fg); err == nil && sid == pid {
					_ = syscall.Kill(-fg, syscall.SIGKILL)
				}
			}
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = cmd.Process.Kill()
		},
	}, nil
}
