package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

func TestDockerArgs(t *testing.T) {
	if runtime.GOOS == "windows" {
		if err := (&Docker{Image: "alpine:3.22", Network: "none", Roots: []string{`C:\work`}}).validate(); err == nil {
			t.Fatal("windows accepted a docker sandbox")
		}
		return
	}
	d := &Docker{Image: "alpine:3.22", Network: "none", Roots: []string{"/work"}}
	cmd, cleanup, err := d.command("echo hi", "/work", []string{"FOO=bar"})
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	args := cmd.Args
	joined := strings.Join(args, "\n")
	for _, want := range []string{"--network\nnone", "--cap-drop\nALL", "--read-only", "-v\n/work:/work", "-w\n/work", "-e\nFOO=bar", "alpine:3.22\nsh\n-c\necho hi"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args missing %q\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "HOME=") {
		t.Fatalf("host environment leaked into args\n%s", joined)
	}
	if err := (&Docker{Image: "alpine && true", Network: "none", Roots: []string{"/work"}}).validate(); err == nil {
		t.Fatal("accepted an image with a shell metacharacter")
	}
	if err := (&Docker{Image: "alpine:3.22", Network: "none", Roots: []string{"/work/a:b"}}).validate(); err == nil {
		t.Fatal("accepted a mount path with a colon")
	}
}

func TestDockerSandboxLive(t *testing.T) {
	if os.Getenv("FLEET_DOCKER_SANDBOX") != "1" {
		if runtime.GOOS == "windows" {
			t.Skip("docker sandbox is not supported on windows")
		}
		if _, err := exec.LookPath("docker"); err != nil {
			t.Skip("docker not installed")
		}
		if exec.Command("docker", "info").Run() != nil {
			t.Skip("docker daemon not available")
		}
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "marker.txt"), []byte("fleet-docker-sandbox\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("host-secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := testExec(t, root)
	e.Docker = &Docker{Image: defaultDockerImage, Network: "none", Roots: []string{root}}
	e.Jobs.Docker = e.Docker
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := e.Exec(ctx, "run_command", map[string]any{
		"command": "cat marker.txt; ls /sys/class/net; cat " + outside + " || true",
		"cwd":     root,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "fleet-docker-sandbox") {
		t.Fatalf("marker missing: %s", out)
	}
	if strings.Contains(out, "host-secret") {
		t.Fatalf("container read a file outside the root: %s", out)
	}
	if strings.Contains(out, "eth0") {
		t.Fatalf("container has a network interface: %s", out)
	}

	err = e.Jobs.Start(protocol.JobStart{ID: "job-docker", Command: "echo fleet-docker-job", Cwd: root}, root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		view, err := e.Jobs.Status("job-docker")
		if err != nil {
			t.Fatal(err)
		}
		if view.Status == "completed" {
			logs, err := e.Jobs.Logs("job-docker", 0, 20)
			if err != nil {
				t.Fatal(err)
			}
			text := ""
			for _, line := range logs.Lines {
				text += line.Text + "\n"
			}
			if !strings.Contains(text, "fleet-docker-job") {
				t.Fatalf("job logs %s", text)
			}
			return
		}
		if view.Status == "failed" {
			t.Fatalf("job failed: %s", view.Error)
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("job did not finish")
}
