package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

func TestJobLogsAndCancel(t *testing.T) {
	root := t.TempDir()
	jobs := NewJobs()
	err := jobs.Start(protocol.JobStart{ID: "echo1", Command: "echo fleet-job-marker"}, root, os.Environ(), nil)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var logs protocol.JobLogs
	for {
		logs, err = jobs.Logs("echo1", 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(logText(logs), "fleet-job-marker") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("logs %v", logs.Lines)
		}
		time.Sleep(20 * time.Millisecond)
	}
	view, err := jobs.Status("echo1")
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "completed" && view.Status != "running" {
		t.Fatalf("status %s", view.Status)
	}

	long := "sleep 30"
	if runtime.GOOS == "windows" {
		long = "ping -n 30 127.0.0.1"
	}
	if err := jobs.Start(protocol.JobStart{ID: "long1", Command: long}, root, os.Environ(), nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := jobs.Cancel("long1"); err != nil {
		t.Fatal(err)
	}
	view, err = jobs.Status("long1")
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "cancelled" {
		t.Fatalf("status after cancel: %s (%s)", view.Status, view.Error)
	}
}

func TestShutdownKillsJobTreeAndReports(t *testing.T) {
	root := t.TempDir()
	jobs := NewJobs()
	reported := make(chan protocol.JobEvent, 1)
	pidfile := filepath.Join(root, "child.pid")
	command := fmt.Sprintf("sleep 40 & echo $! > '%s'; sleep 40", pidfile)
	if runtime.GOOS == "windows" {
		command = "ping -n 40 127.0.0.1"
		pidfile = ""
	}
	err := jobs.Start(protocol.JobStart{ID: "shut1", Command: command}, root, os.Environ(), func(ev protocol.JobEvent) {
		reported <- ev
	})
	if err != nil {
		t.Fatal(err)
	}
	if pidfile != "" {
		deadline := time.Now().Add(2 * time.Second)
		for {
			if _, err := os.Stat(pidfile); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("child pid file was not written")
			}
			time.Sleep(20 * time.Millisecond)
		}
	} else {
		time.Sleep(200 * time.Millisecond)
	}
	jobs.Shutdown(8 * time.Second)
	view, err := jobs.Status("shut1")
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "cancelled" {
		t.Fatalf("status %s (%s)", view.Status, view.Error)
	}
	select {
	case ev := <-reported:
		if ev.Status != "cancelled" || ev.ID != "shut1" {
			t.Fatalf("event %+v", ev)
		}
	default:
		t.Fatal("shutdown did not report final job state")
	}
	if pidfile == "" {
		return
	}
	raw, err := os.ReadFile(pidfile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for processAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("child pid %d is still running", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func logText(logs protocol.JobLogs) string {
	var b strings.Builder
	for _, ln := range logs.Lines {
		b.WriteString(ln.Text)
		b.WriteByte('\n')
	}
	return b.String()
}
