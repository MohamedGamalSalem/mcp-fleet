// Command gendocs writes the MCP tool table in README.md from the relay catalog.
//
//	go run ./tools/gendocs
//	go run ./tools/gendocs -check
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/relay"
)

func main() {
	check := flag.Bool("check", false, "exit 1 if README.md is stale")
	path := flag.String("readme", "README.md", "README path")
	flag.Parse()
	if err := run(*path, *check); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path string, check bool) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Git on Windows checks the file out with CRLF. Compare logical lines.
	body := normalizeNewlines(string(raw))
	next, err := splice(body, relay.ToolsSection())
	if err != nil {
		return err
	}
	if next == body {
		return nil
	}
	if check {
		return fmt.Errorf("%s tool table is stale; run: go run ./tools/gendocs", path)
	}
	return os.WriteFile(path, []byte(next), 0o644)
}

func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func splice(doc, section string) (string, error) {
	start := strings.Index(doc, relay.ToolsBegin)
	end := strings.Index(doc, relay.ToolsEnd)
	if start < 0 || end < 0 || end < start {
		return "", fmt.Errorf("README is missing %s / %s", relay.ToolsBegin, relay.ToolsEnd)
	}
	end += len(relay.ToolsEnd)
	if end < len(doc) && doc[end] == '\n' {
		end++
	}
	if !strings.HasSuffix(section, "\n") {
		section += "\n"
	}
	return doc[:start] + section + doc[end:], nil
}
