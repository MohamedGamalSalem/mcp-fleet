package relay

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fleetoauth "github.com/MohamedGamalSalem/mcp-fleet/internal/oauth"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestAuthorizeConsentDefaultsBrowserAndComputerUnchecked(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	code, err := st.CreateEnrollment("laptop", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Enroll(code, "laptop", "laptop.local", "darwin", "arm64"); err != nil {
		t.Fatal(err)
	}
	client, err := st.CreateOAuthClient("test-client", []string{"http://127.0.0.1:9999/cb"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	srv := New(st, nil)
	h := srv.Handler()

	verifier := strings.Repeat("a", 43)
	q := url.Values{
		"client_id":             {client.ID},
		"redirect_uri":          {"http://127.0.0.1:9999/cb"},
		"response_type":         {"code"},
		"code_challenge":        {fleetoauth.S256Challenge(verifier)},
		"code_challenge_method": {"S256"},
		"resource":              {"http://example.com/mcp"},
		"scope":                 {fleetoauth.Scope},
	}
	req := httptest.NewRequest(http.MethodGet, "http://example.com/authorize?"+q.Encode(), nil)
	req.Host = "example.com"
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()

	for _, cap := range []string{CapRead, CapWrite, CapShell, CapGit, CapTransfer} {
		want := `value="laptop:` + cap + `" checked>`
		if !strings.Contains(body, want) {
			t.Fatalf("expected %s checked by default, missing %q in:\n%s", cap, want, body)
		}
	}
	for _, cap := range []string{CapBrowser, CapComputer} {
		unchecked := `value="laptop:` + cap + `">`
		checked := `value="laptop:` + cap + `" checked>`
		if !strings.Contains(body, unchecked) {
			t.Fatalf("expected %s rendered unchecked (%q) in:\n%s", cap, unchecked, body)
		}
		if strings.Contains(body, checked) {
			t.Fatalf("%s must not be checked by default", cap)
		}
	}
}
