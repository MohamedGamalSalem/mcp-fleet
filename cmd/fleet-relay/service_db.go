package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func serviceDB() (string, error) {
	if runtime.GOOS != "linux" {
		return "", nil
	}

	out, err := exec.Command("systemctl", "--system", "show", "fleet-relay.service",
		"--property=MainPID", "--property=User", "--property=LoadState").Output()
	properties := make(map[string]string)
	for line := range strings.SplitSeq(string(out), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			properties[key] = value
		}
	}
	pidText := properties["MainPID"]
	if properties["LoadState"] == "not-found" && (pidText == "" || pidText == "0") {
		return "", nil
	}
	if err != nil {
		if _, statErr := os.Stat("/run/systemd/system"); os.IsNotExist(statErr) {
			return "", nil
		}
		return "", fmt.Errorf("query fleet-relay.service MainPID with systemctl: %w (fix systemctl access or pass --db)", err)
	}
	pid, err := strconv.Atoi(pidText)
	if err != nil || pid < 0 {
		return "", fmt.Errorf("systemctl returned no valid MainPID for fleet-relay.service; check the unit or pass --db")
	}
	if pid == 0 {
		return "", nil
	}

	hint := "run fleet-relay oauth code as the service user or pass --db"
	if properties["User"] != "" {
		hint = `run sudo -u "$(systemctl show fleet-relay -p User --value)" fleet-relay oauth code or pass --db`
	}
	// Hold the proc directory open so subsequent reads cannot follow a reused PID.
	proc, err := os.OpenRoot(filepath.Join("/proc", strconv.Itoa(pid)))
	if err != nil {
		return "", fmt.Errorf("open fleet-relay.service process %d: %w; %s", pid, err, hint)
	}
	defer proc.Close()
	status, err := proc.ReadFile("status")
	if err != nil {
		return "", fmt.Errorf("read fleet-relay.service process %d status: %w; %s", pid, err, hint)
	}
	var uids []string
	for line := range strings.SplitSeq(string(status), "\n") {
		if value, ok := strings.CutPrefix(line, "Uid:"); ok {
			uids = strings.Fields(value)
			break
		}
	}
	if len(uids) != 4 {
		return "", fmt.Errorf("cannot determine fleet-relay.service process %d UID; %s", pid, hint)
	}
	uid := strconv.Itoa(os.Geteuid())
	for _, processUID := range uids {
		if processUID != uid {
			return "", fmt.Errorf("fleet-relay.service process %d runs under a different UID; %s", pid, hint)
		}
	}

	cmdline, err := proc.ReadFile("cmdline")
	if err != nil {
		return "", fmt.Errorf("read fleet-relay.service process %d arguments: %w; %s", pid, err, hint)
	}
	args := strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")
	if len(args) < 2 || args[1] != "serve" {
		return "", fmt.Errorf("fleet-relay.service MainPID is not running the serve subcommand; check the unit or pass --db")
	}
	return openServiceDatabasePath(proc)
}

func openServiceDatabasePath(proc *os.Root) (string, error) {
	dir, err := proc.Open("fd")
	if err != nil {
		return "", fmt.Errorf("read fleet-relay.service open files: %w (pass --db)", err)
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return "", fmt.Errorf("list fleet-relay.service open files: %w (pass --db)", err)
	}

	// store.Open keeps the database and its SQLite WAL open together.
	files := make(map[string]string)
	for _, name := range names {
		path, err := proc.Readlink("fd/" + name)
		if err == nil && filepath.IsAbs(path) {
			files[path] = name
		}
	}
	var db string
	for path := range files {
		if files[path+"-wal"] == "" {
			continue
		}
		if db != "" {
			return "", fmt.Errorf("fleet-relay.service has multiple open databases, specify --db")
		}
		db = path
	}
	if db == "" {
		return "", fmt.Errorf("cannot identify the open fleet-relay.service database, specify --db")
	}
	for _, path := range []string{db, db + "-wal"} {
		local, err := os.Stat(path)
		if err != nil {
			return "", fmt.Errorf("access fleet-relay.service database: %w (pass --db)", err)
		}
		remote, err := os.Stat(fmt.Sprintf("/proc/self/fd/%d/%s", dir.Fd(), files[path]))
		if err != nil || !os.SameFile(local, remote) {
			return "", fmt.Errorf("%s does not match the file open by fleet-relay.service, specify --db", path)
		}
	}
	return db, nil
}
