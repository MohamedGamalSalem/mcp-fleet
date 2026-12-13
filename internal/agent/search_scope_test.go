package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/sandbox"
)

func searchScopeFixture(t *testing.T) (string, sandbox.Policy) {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"Agent.JSON":                     "DENIED_MARKER\n",
		"nested/agent.JSON.Status":       "DENIED_MARKER\n",
		"nested/Dev/mcp-fleet/README.md": "HARMLESS_README\n",
	}
	for rel, body := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, sandbox.Policy{Roots: []string{root}}.WithDefaults()
}

func assertSearchScope(t *testing.T, label, out string) {
	t.Helper()
	if strings.Contains(out, "DENIED_MARKER") || strings.Contains(strings.ToUpper(out), "AGENT.JSON") {
		t.Fatalf("%s returned denied content: %q", label, out)
	}
	if !strings.Contains(out, filepath.Join("Dev", "mcp-fleet", "README.md")+":1:HARMLESS_README") {
		t.Fatalf("%s missed harmless README: %q", label, out)
	}
}

func TestSearchFilesDeniesSensitiveNamesAcrossCase(t *testing.T) {
	root, pol := searchScopeFixture(t)
	e := &Executor{Policy: pol, Jobs: NewJobs()}
	ctx := context.Background()
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg not installed")
	}
	got, err := e.Exec(ctx, "search_files", map[string]any{"path": root, "pattern": "DENIED_MARKER"})
	if err != nil {
		t.Fatalf("search_files: %v", err)
	}
	if got != "(no matches)" {
		t.Fatalf("search_files returned denied content: %q", got)
	}
}

func TestSearchWalkDeniesSensitiveNames(t *testing.T) {
	root, pol := searchScopeFixture(t)
	out, err := searchWalk(context.Background(), pol, root, "(?:MARKER|HARMLESS)", "")
	if err != nil {
		t.Fatalf("searchWalk: %v", err)
	}
	assertSearchScope(t, "searchWalk", out)
}

func TestSearchAllowsNestedRelativeREADME(t *testing.T) {
	root, pol := searchScopeFixture(t)
	out, err := searchWalk(context.Background(), pol, root, "HARMLESS_README", "")
	if err != nil {
		t.Fatalf("searchWalk: %v", err)
	}
	assertSearchScope(t, "searchWalk", out)
}
