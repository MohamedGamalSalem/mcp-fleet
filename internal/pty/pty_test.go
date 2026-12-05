package pty

import (
	"bytes"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

type deadliner interface {
	SetReadDeadline(time.Time) error
}

func TestStartEcho(t *testing.T) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/C", "echo fleet-pty")
	} else {
		cmd = exec.Command("echo", "fleet-pty")
	}
	con, err := Start(cmd, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer con.Close()
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		tmp := make([]byte, 256)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if d, ok := con.r.(deadliner); ok {
				_ = d.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			}
			n, err := con.Read(tmp)
			if n > 0 {
				buf.Write(tmp[:n])
			}
			if bytes.Contains(buf.Bytes(), []byte("fleet-pty")) || err != nil {
				break
			}
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(6 * time.Second):
		t.Fatal("timed out waiting for output")
	}
	if !bytes.Contains(buf.Bytes(), []byte("fleet-pty")) {
		t.Fatalf("output %q", buf.String())
	}
}
