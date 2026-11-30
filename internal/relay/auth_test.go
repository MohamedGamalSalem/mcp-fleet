package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestAuthorizeScopes(t *testing.T) {
	s := &Server{}
	req := &mcp.CallToolRequest{}
	req.Extra = &mcp.RequestExtra{TokenInfo: &auth.TokenInfo{Extra: map[string]any{
		"machines": []string{"mac-mini"},
	}}}
	if err := s.authorize(context.Background(), req, "mac-mini", CapRead); err != nil {
		t.Fatal(err)
	}
	if err := s.authorize(context.Background(), req, "pc", CapRead); err == nil {
		t.Fatal("expected scope rejection")
	}
	bare := &mcp.CallToolRequest{}
	if err := s.authorize(context.Background(), bare, "mac-mini", CapRead); err == nil {
		t.Fatal("expected unauthenticated rejection")
	}
}

func TestTokenRevocationOnHTTP(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	raw, _, err := st.CreateToken("cursor", []string{"laptop"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(st, nil).Handler())
	t.Cleanup(srv.Close)

	status := func() int {
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+raw)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if got := status(); got == http.StatusUnauthorized {
		t.Fatalf("fresh token was rejected: %d", got)
	}
	if err := st.RevokeToken("cursor"); err != nil {
		t.Fatal(err)
	}
	if got := status(); got != http.StatusUnauthorized {
		t.Fatalf("revoked token status %d, want 401", got)
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(`{}`))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token status %d", res.StatusCode)
	}
}
