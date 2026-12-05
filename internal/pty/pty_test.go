package pty

import (
	"bytes"
	"io"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

func TestStartEcho(t *testing.T) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("cmd", "/C", "echo fleet-pty")
	default:
		cmd = exec.Command("sh", "-c", "echo fleet-pty")
	}
	con, err := Start(cmd, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buf, con)
		close(done)
	}()
	waitDone := make(chan struct{})
	go func() {
		_ = con.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(8 * time.Second):
		con.Kill()
		t.Fatal("process did not exit")
	}
	con.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("read did not finish")
	}
	if !bytes.Contains(buf.Bytes(), []byte("fleet-pty")) {
		t.Fatalf("output %q", buf.String())
	}
}
