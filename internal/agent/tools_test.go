package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/sandbox"
)

type rejector struct{}

func (rejector) Approve(context.Context, Request) error {
	return errors.New("denied by test")
}

func testExec(t *testing.T, root string) *Executor {
	t.Helper()
	return &Executor{
		Policy: sandbox.Policy{Roots: []string{root}}.WithDefaults(),
		Jobs:   NewJobs(),
	}
}

func TestExecutorSandboxAndEdit(t *testing.T) {
	root := t.TempDir()
	e := testExec(t, root)
	ctx := context.Background()
	if _, err := e.Exec(ctx, "write_file", map[string]any{
		"path":    "note.txt",
		"content": "alpha beta",
	}); err != nil {
		t.Fatal(err)
	}
	got, err := e.Exec(ctx, "read_file", map[string]any{"path": "note.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "alpha beta") {
		t.Fatalf("read %q", got)
	}
	if _, err := e.Exec(ctx, "edit_file", map[string]any{
		"path":       "note.txt",
		"old_string": "beta",
		"new_string": "gamma",
	}); err != nil {
		t.Fatal(err)
	}
	got, err = e.Exec(ctx, "read_file", map[string]any{"path": "note.txt"})
	if err != nil || !strings.Contains(got, "alpha gamma") {
		t.Fatalf("after edit %q %v", got, err)
	}
	if _, err := e.Exec(ctx, "read_file", map[string]any{"path": filepath.Join(root, "..", "outside.txt")}); err == nil {
		t.Fatal("traversal was accepted")
	}
	if _, err := e.Exec(ctx, "write_file", map[string]any{
		"path":    filepath.Join(".ssh", "id_rsa"),
		"content": "nope",
	}); err == nil {
		t.Fatal("denylist was bypassed")
	}
}

func TestApprovalBlocksWrite(t *testing.T) {
	root := t.TempDir()
	e := testExec(t, root)
	e.RequireApproval = true
	e.Approver = rejector{}
	if _, err := e.Exec(context.Background(), "write_file", map[string]any{
		"path":    "a.txt",
		"content": "x",
	}); err == nil {
		t.Fatal("write was not gated")
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file exists after denied write: %v", err)
	}
}

func TestSearchDoesNotUseAShell(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := testExec(t, root)
	// This pattern is a valid regular expression and would create a file if it
	// were interpolated into a shell command.
	pattern := "hello; touch poked"
	out, err := e.Exec(context.Background(), "search_files", map[string]any{
		"path":    root,
		"pattern": pattern,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "no matches") && !strings.Contains(out, "(no matches)") {
		// rg and the walker both report no matches. Either wording is fine
		// as long as the shell did not run.
		if _, statErr := os.Stat(filepath.Join(root, "poked")); statErr == nil {
			t.Fatal("search invoked a shell")
		}
	}
	if _, err := os.Stat(filepath.Join(root, "poked")); err == nil {
		t.Fatal("search invoked a shell")
	}
	found, err := e.Exec(context.Background(), "search_files", map[string]any{
		"path":    root,
		"pattern": "hello",
		"glob":    "*.txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(found, "hello") {
		t.Fatalf("search missed the file: %q", found)
	}
}

func TestRunCommand(t *testing.T) {
	root := t.TempDir()
	e := testExec(t, root)
	out, err := e.Exec(context.Background(), "run_command", map[string]any{
		"command": "echo fleet-cmd-marker",
		"cwd":     root,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "fleet-cmd-marker") {
		t.Fatalf("output %q", out)
	}
	if _, err := e.Exec(context.Background(), "run_command", map[string]any{
		"command": "echo nope",
		"cwd":     filepath.Join(root, ".."),
	}); err == nil {
		t.Fatal("command cwd escaped the root")
	}
}
