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
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		con.Close()
		<-done
	}
	con.Close()
	if !bytes.Contains(buf.Bytes(), []byte("fleet-pty")) {
		t.Fatalf("output %q", buf.String())
	}
}

func TestInteractiveResizeInputAndExitStatus(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-i")
	input := "stty size\nexit 7\n"
	expected := []byte("39 101")
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd.exe", "/D", "/Q")
		input = "echo Fleet-console-ready\rexit /b 7\r"
		expected = []byte("Fleet-console-ready")
	}
	cmd.Dir = t.TempDir()
	con, err := Start(cmd, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer con.Close()
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() { _, _ = io.Copy(&buf, con); close(done) }()
	wait := make(chan error, 1)
	go func() { wait <- con.Wait() }()
	if err = con.Resize(0, 1); err == nil {
		t.Fatal("invalid resize accepted")
	}
	if err = con.Resize(101, 39); err != nil {
		t.Fatal(err)
	}
	if _, err = con.Write([]byte(input)); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-wait:
		if ExitCode(err) != 7 {
			t.Fatalf("missing exit code: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("terminal did not exit")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		con.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("reader not released")
		}
	}
	if !bytes.Contains(buf.Bytes(), expected) {
		t.Fatal("expected output not received")
	}
	if err = con.Resize(90, 24); err == nil {
		t.Error("resize accepted after exit")
	}
}

func TestInteractiveStopReleasesReader(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-i")
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd.exe", "/D", "/Q")
	}
	cmd.Dir = t.TempDir()
	con, err := Start(cmd, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer con.Close()
	done := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, con); close(done) }()
	wait := make(chan error, 1)
	go func() { wait <- con.Wait() }()
	con.Kill()
	select {
	case <-wait:
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not end the process")
	}
	con.Close()
	con.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("reader not released")
	}
}
