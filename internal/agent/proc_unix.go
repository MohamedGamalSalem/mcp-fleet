//go:build !windows

package agent

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	// A zombie still answers kill(pid, 0). It is not running.
	if data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		if i := bytes.LastIndexByte(data, ')'); i >= 0 && i+2 < len(data) {
			state := data[i+2]
			return state != 'Z' && state != 'X'
		}
	}
	return syscall.Kill(pid, 0) == nil
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	// Some shells put background jobs in a new process group. Killing the
	// leader's group then misses those children, so walk the tree first.
	var descendants []int
	collectDescendants(pid, &descendants)
	for i := len(descendants) - 1; i >= 0; i-- {
		_ = syscall.Kill(descendants[i], syscall.SIGKILL)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

func collectDescendants(pid int, out *[]int) {
	for _, child := range childPIDs(pid) {
		collectDescendants(child, out)
		*out = append(*out, child)
	}
}

func childPIDs(pid int) []int {
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%d/children", pid, pid)); err == nil {
		return parsePIDs(string(b))
	}
	out, err := exec.Command("pgrep", "-P", strconv.Itoa(pid)).Output()
	if err != nil {
		return nil
	}
	return parsePIDs(string(out))
}

func parsePIDs(s string) []int {
	var pids []int
	for _, field := range strings.Fields(s) {
		n, err := strconv.Atoi(field)
		if err == nil && n > 0 {
			pids = append(pids, n)
		}
	}
	return pids
}
