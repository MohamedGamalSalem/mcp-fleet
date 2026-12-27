//go:build darwin || linux || windows

package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fixture(t *testing.T) (string, layout) {
	t.Helper()
	base := t.TempDir()
	source := filepath.Join(base, "Unpacked Fleet")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	target := layout{apps: filepath.Join(base, "My apps", "MCP Fleet"), menu: filepath.Join(base, "App menu")}
	if runtime.GOOS == "darwin" {
		target.menu = target.apps
	}
	for _, name := range []string{"fleet-relay", "fleet-agent"} {
		if err := os.WriteFile(filepath.Join(source, name+ext), []byte("v1 "+name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return source, target
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDesktopInstallAndUpdate(t *testing.T) {
	source, target := fixture(t)
	if err := install(source, target); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"fleet-agent", "fleet-relay"} {
		if got := read(t, filepath.Join(target.apps, name+ext)); got != "v1 "+name {
			t.Fatal(got)
		}
	}
	for _, name := range shortcutNames {
		if len(read(t, filepath.Join(target.menu, name))) == 0 {
			t.Fatalf("empty shortcut %s", name)
		}
	}
	note := filepath.Join(target.apps, "keep.txt")
	if err := os.WriteFile(note, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "fleet-agent"+ext), []byte("new agent"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := install(source, target); err != nil {
		t.Fatal(err)
	}
	if read(t, note) != "private" || read(t, filepath.Join(target.apps, "fleet-agent"+ext)) != "new agent" {
		t.Fatal("unexpected files after update")
	}
}

func TestDesktopPartialUpdateKeepsOldPrograms(t *testing.T) {
	source, target := fixture(t)
	if err := install(source, target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "fleet-relay"+ext), []byte("v2 relay"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(source, "fleet-agent"+ext)); err != nil {
		t.Fatal(err)
	}
	if err := install(source, target); err == nil {
		t.Fatal("accepted missing agent")
	}
	if got := read(t, filepath.Join(target.apps, "fleet-relay"+ext)); got != "v1 fleet-relay" {
		t.Fatal(got)
	}
}

func TestDesktopRejectsCollisions(t *testing.T) {
	for _, test := range []string{"unmanaged", "shortcut", "symlink", "concurrent"} {
		t.Run(test, func(t *testing.T) {
			source, target := fixture(t)
			path := filepath.Join(target.apps, "fleet-relay"+ext)
			if test == "shortcut" {
				path = filepath.Join(target.menu, shortcutNames[0])
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if test == "symlink" {
				if err := os.Symlink(filepath.Join(source, "fleet-agent"+ext), path); err != nil {
					t.Skip(err)
				}
			} else if test == "concurrent" {
				if err := os.Mkdir(filepath.Join(target.apps, lockName), 0700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := install(source, target); err == nil {
				t.Fatal("unexpected replacement")
			}
			if test == "symlink" {
				if got := read(t, path); got != "v1 fleet-agent" {
					t.Fatal(got)
				}
			} else if test != "concurrent" && read(t, path) != "existing" {
				t.Fatal("overwrote unrelated file")
			}
		})
	}
}

func TestDesktopRollback(t *testing.T) {
	dir := t.TempDir()
	items := []change{}
	for _, name := range []string{"relay", "agent", "shortcut"} {
		dst := filepath.Join(dir, name)
		if err := os.WriteFile(dst, []byte("v1"), 0600); err != nil {
			t.Fatal(err)
		}
		src := dst + ".staged"
		if name != "shortcut" {
			if err := os.WriteFile(src, []byte("v2"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		items = append(items, change{src: src, dst: dst})
	}
	if err := publish(items); err == nil {
		t.Fatal("accepted an incomplete update")
	}
	for _, c := range items {
		if got := read(t, c.dst); got != "v1" {
			t.Fatalf("failed to restore %s", c.dst)
		}
	}
}

func TestVerifyReleasePairRejectsInvalidFiles(t *testing.T) {
	source, _ := fixture(t)
	if err := verifyPair(source); err == nil || !strings.Contains(err.Error(), "fleet-relay") {
		t.Fatalf("unexpected result: %v", err)
	}
}

// Build and run the real native programs in temporary folders on each
// platform. No user menu or personal settings are involved.
func TestDesktopNativePair(t *testing.T) {
	if testing.Short() {
		t.Skip("builds both Fleet commands")
	}
	_, target := fixture(t)
	source := t.TempDir()
	build := exec.Command("go", "build", "-o", source, "-ldflags=-s -w -X github.com/MohamedGamalSalem/mcp-fleet/internal/version.Version=desktop-test", "./cmd/fleet-relay", "./cmd/fleet-agent")
	build.Dir = filepath.Join("..", "..")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build pair: %v %s", err, out)
	}
	if err := verifyPair(source); err != nil {
		t.Fatal(err)
	}
	if err := install(source, target); err != nil {
		t.Fatal(err)
	}
	if err := verifyPair(target.apps); err != nil {
		t.Fatal(err)
	}
	for _, name := range programs {
		p := filepath.Join(target.apps, name+ext)
		if out, err := exec.Command(p, "--version").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "desktop-test" {
			t.Fatalf("installed %s: %v %s", name, err, out)
		}
	}
	if err := os.Remove(filepath.Join(source, "fleet-agent"+ext)); err != nil {
		t.Fatal(err)
	}
	if err := verifyPair(source); err == nil {
		t.Fatal("accepted an incomplete native pair")
	}
}
