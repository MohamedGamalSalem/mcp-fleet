package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/relay"
)

func TestRunCheckAcceptsCRLF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "README.md")
	section := strings.ReplaceAll(relay.ToolsSection(), "\n", "\r\n")
	doc := "intro\r\n" + section + "tail\r\n"
	if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(path, true); err != nil {
		t.Fatal(err)
	}
}
