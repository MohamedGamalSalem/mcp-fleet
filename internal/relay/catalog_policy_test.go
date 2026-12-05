package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestCatalogPolicy(t *testing.T) {
	var file CatalogFile
	if err := file.HideTool("nope"); err == nil {
		t.Fatal("hid an unknown tool")
	}
	if err := file.HideTool("git_diff"); err != nil {
		t.Fatal(err)
	}
	if err := file.SetAlias("run_command", "read_file"); err == nil {
		t.Fatal("alias reused a catalog name")
	}
	if err := file.SetAlias("sh", "run_command"); err != nil {
		t.Fatal(err)
	}
	if err := file.SetAlias("Bad-Name", "read_file"); err == nil {
		t.Fatal("accepted a bad alias")
	}
	policy, err := file.Policy()
	if err != nil {
		t.Fatal(err)
	}
	if policy.canonical("sh") != "run_command" {
		t.Fatalf("canonical %q", policy.canonical("sh"))
	}
	hits := policy.search("shell command")
	seen := map[string]ToolHit{}
	for _, hit := range hits {
		seen[hit.Name] = hit
	}
	if _, ok := seen["run_command"]; !ok {
		t.Fatalf("search missed run_command: %+v", hits)
	}
	if seen["sh"].AliasOf != "run_command" {
		t.Fatalf("alias hit %+v", seen["sh"])
	}
	if _, ok := seen["git_diff"]; ok {
		t.Fatal("client search included a hidden tool")
	}
	rows, err := file.SearchRows("git diff")
	if err != nil {
		t.Fatal(err)
	}
	foundHidden := false
	for _, row := range rows {
		if row.Name == "git_diff" && row.State == "hidden" {
			foundHidden = true
		}
	}
	if !foundHidden {
		t.Fatalf("operator search %+v", rows)
	}

	path := filepath.Join(t.TempDir(), "dir", "catalog.json")
	if err := file.Save(path); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("mode %o", info.Mode().Perm())
		}
	}
	loaded, err := LoadCatalogFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := loaded.ShowTool("git_diff"); err != nil {
		t.Fatal(err)
	}
	if err := loaded.ClearAlias("sh"); err != nil {
		t.Fatal(err)
	}
	again, err := loaded.Policy()
	if err != nil {
		t.Fatal(err)
	}
	if again.hidden["git_diff"] || len(again.alias) != 0 {
		t.Fatalf("policy not cleared: %+v", again)
	}
	missing, err := LoadCatalogFile(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil || missing.Active() {
		t.Fatalf("missing file %+v %v", missing, err)
	}
}

func TestCatalogHideAndAlias(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	raw, _, err := st.CreateToken("docs", []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	file := CatalogFile{Hide: []string{"git_diff"}, Alias: map[string]string{"sh": "run_command"}}
	srv, err := NewWithCatalog(st, nil, file)
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "catalog-test", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: httpSrv.URL + "/mcp",
		HTTPClient: &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			r = r.Clone(r.Context())
			r.Header.Set("Authorization", "Bearer "+raw)
			return http.DefaultTransport.RoundTrip(r)
		})},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, tool := range listed.Tools {
		names[tool.Name] = tool.Description
	}
	if _, ok := names["git_diff"]; ok {
		t.Fatal("hidden tool was listed")
	}
	if !strings.HasPrefix(names["sh"], "Alias of run_command.") {
		t.Fatalf("alias description %q", names["sh"])
	}
	if _, ok := names["run_command"]; !ok {
		t.Fatal("run_command missing")
	}
	if names["search_tools"] == "" {
		t.Fatal("search_tools missing")
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "search_tools", Arguments: map[string]any{"query": "shell command"}})
	if err != nil {
		t.Fatal(err)
	}
	body := toolText(t, res)
	var hits []ToolHit
	if err := json.Unmarshal([]byte(body), &hits); err != nil {
		t.Fatalf("search %s: %v", body, err)
	}
	got := map[string]string{}
	for _, hit := range hits {
		got[hit.Name] = hit.AliasOf
	}
	if got["sh"] != "run_command" {
		t.Fatalf("hits %s", body)
	}
	if _, ok := got["git_diff"]; ok {
		t.Fatalf("hidden tool in search %s", body)
	}
	hidden, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "git_diff", Arguments: map[string]any{"machine": "box", "path": "/"}})
	if err == nil && (hidden == nil || !hidden.IsError) {
		t.Fatal("hidden tool was callable")
	}
	alias, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "sh", Arguments: map[string]any{"machine": "box", "command": "echo hi"}})
	text := ""
	if err != nil {
		text = err.Error()
	} else {
		text = toolText(t, alias)
	}
	if !strings.Contains(text, "unknown machine") {
		t.Fatalf("alias call %q", text)
	}
	events, err := st.ListAudit(store.AuditFilter{Tool: "run_command", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Tool != "run_command" {
		t.Fatalf("audit %+v", events)
	}
}

func toolText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if res == nil {
		t.Fatal("nil tool result")
	}
	var b strings.Builder
	for _, c := range res.Content {
		if text, ok := c.(*mcp.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}
