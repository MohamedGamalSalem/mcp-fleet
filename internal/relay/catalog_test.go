package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestREADMEToolsCurrent(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	body := strings.ReplaceAll(string(raw), "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	if !strings.Contains(body, strings.TrimRight(ToolsSection(), "\n")) {
		t.Fatal("README tool table is stale; run go run ./tools/gendocs")
	}
}

func TestListedToolsMatchCatalog(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	raw, _, err := st.CreateToken("docs", []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := httptest.NewServer(New(st, nil).Handler())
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
	got := map[string]string{}
	for _, tool := range listed.Tools {
		got[tool.Name] = tool.Description
	}
	if len(got) != len(Catalog()) {
		t.Fatalf("listed %d tools, catalog has %d", len(got), len(Catalog()))
	}
	for _, doc := range Catalog() {
		desc, ok := got[doc.Name]
		if !ok {
			t.Fatalf("catalog tool %s is not registered", doc.Name)
		}
		if desc != doc.Description {
			t.Fatalf("%s description mismatch\nlisted:  %s\ncatalog: %s", doc.Name, desc, doc.Description)
		}
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestJSONType(t *testing.T) {
	if got := jsonType(reflect.TypeOf(float64(0))); got != "number" {
		t.Fatalf("float64 -> %q, want number", got)
	}
	if got := jsonType(reflect.TypeOf(float32(0))); got != "number" {
		t.Fatalf("float32 -> %q, want number", got)
	}
	if got := jsonType(reflect.TypeOf([]string{})); got != "array" {
		t.Fatalf("[]string -> %q, want array", got)
	}
	if got := jsonType(reflect.TypeOf([2]int{})); got != "array" {
		t.Fatalf("[2]int -> %q, want array", got)
	}
}
