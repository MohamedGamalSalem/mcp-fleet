package agent

import (
	"os"
	"runtime"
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

func logText(logs protocol.JobLogs) string {
	var b strings.Builder
	for _, ln := range logs.Lines {
		b.WriteString(ln.Text)
		b.WriteByte('\n')
	}
	return b.String()
}
