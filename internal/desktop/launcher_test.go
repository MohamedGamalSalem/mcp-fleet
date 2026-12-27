//go:build linux || darwin || windows

package desktop

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A copy of the test binary stands in for each packaged executable. It
// records the launcher's choice without opening a browser or pairing a device.
func TestMain(m *testing.M) {
	if os.Getenv("FLEET_TEST_LAUNCHER") == "1" {
		fmt.Printf("%s %s\n", filepath.Base(os.Args[0]), strings.Join(os.Args[1:], " "))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestPackagedLaunchers(t *testing.T) {
	suffix := map[string]string{"linux": ".sh", "darwin": ".command", "windows": ".cmd"}[runtime.GOOS]
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("desktop builds are 64-bit")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	probe, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	for _, portable := range []bool{true, false} {
		t.Run(fmt.Sprintf("dual-architecture=%t", portable), func(t *testing.T) {
			folder := filepath.Join(t.TempDir(), "MCP Fleet")
			bin := folder
			if portable {
				if err := os.MkdirAll(filepath.Join(folder, "bin", "amd64"), 0700); err != nil {
					t.Fatal(err)
				}
				bin = filepath.Join(folder, "bin", runtime.GOARCH)
			}
			if err := os.MkdirAll(bin, 0700); err != nil {
				t.Fatal(err)
			}
			for _, name := range programs {
				if err := os.WriteFile(filepath.Join(bin, name+ext), probe, 0700); err != nil {
					t.Fatal(err)
				}
			}
			for _, action := range []string{"Start Fleet", "Install Fleet", "Join Fleet", "Fleet Dashboard"} {
				file := action + suffix
				src := filepath.Join("..", "..", "scripts", "launch", runtime.GOOS, file)
				if err := os.WriteFile(filepath.Join(folder, file), []byte(read(t, src)), 0700); err != nil {
					t.Fatal(err)
				}
			}
			for _, c := range []struct{ action, program, args string }{
				{"Start Fleet", "fleet-relay", "quickstart --open"}, {"Install Fleet", "fleet-relay", "install --open"},
				{"Join Fleet", "fleet-agent", "join"}, {"Fleet Dashboard", "fleet-agent", "dashboard"},
			} {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				file := c.action + suffix
				var cmd *exec.Cmd
				if runtime.GOOS == "windows" {
					cmd = exec.CommandContext(ctx, "cmd.exe", "/D", "/C", `.\`+file)
				} else {
					cmd = exec.CommandContext(ctx, filepath.Join(folder, file))
				}
				cmd.Dir = folder
				cmd.Env = append(os.Environ(), "FLEET_TEST_LAUNCHER=1", "FLEET_TERMINAL=1")
				out, err := cmd.CombinedOutput()
				cancel()
				want := c.program + ext + " " + c.args
				if err != nil || !bytes.Contains(out, []byte(want)) {
					t.Fatalf("%s: expected %q, got %q (%v)", file, want, out, err)
				}
			}
		})
	}
}
