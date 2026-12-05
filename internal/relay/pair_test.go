package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestPairApproveAndKeepOnlyTheHash(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "fleet.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer(New(st, nil).Handler())
	t.Cleanup(srv.Close)

	code, cred, err := agent.BeginPair(context.Background(), srv.URL, "laptop", nil)
	if err != nil {
		t.Fatal(err)
	}
	rawDB, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawDB), cred) || strings.Contains(string(rawDB), code) {
		t.Fatal("database stored the device token or the pairing code")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := agent.WaitPair(ctx, srv.URL, code, nil)
		done <- err
	}()
	if _, err := st.ApprovePairing(code); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := st.AuthenticateMachine(cred); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApprovePairing(code); err == nil {
		t.Fatal("approved the code twice")
	}

	approval, err := st.CreateApproval(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	code2, cred2, err := agent.BeginPair(context.Background(), srv.URL, "desk", nil)
	if err != nil {
		t.Fatal(err)
	}
	login := pairPost(t, srv.Config.Handler, "/admin/pair/login", "", url.Values{"code": {approval}})
	if login.Code != http.StatusSeeOther {
		t.Fatalf("pair login %d %s", login.Code, login.Body.String())
	}
	cookie := pairCookie(t, login, "fleet_admin")
	page := pairGet(t, srv.Config.Handler, "/admin/pair", cookie)
	if !strings.Contains(page.Body.String(), "desk") {
		t.Fatalf("pending page %s", page.Body.String())
	}
	csrf := pairCSRF(t, page.Body.String())
	approved := pairPost(t, srv.Config.Handler, "/admin/pair/approve", cookie, url.Values{"csrf": {csrf}, "code": {code2}})
	if approved.Code != http.StatusSeeOther {
		t.Fatalf("dashboard approve %d %s", approved.Code, approved.Body.String())
	}
	if _, err := st.AuthenticateMachine(cred2); err != nil {
		t.Fatal(err)
	}
	noCSRF := pairPost(t, srv.Config.Handler, "/admin/pair/approve", cookie, url.Values{"code": {code2}})
	if noCSRF.Code != http.StatusForbidden {
		t.Fatalf("csrf %d", noCSRF.Code)
	}
}

func TestPairExpired(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sum := []byte("0123456789abcdef0123456789abcdef")
	if err := st.CreatePairing("laptop", "ABCD-EFGH-JK", "h", "linux", "amd64", sum, -time.Hour); err != nil {
		t.Fatal(err)
	}
	status, _, err := st.PairingStatus("ABCD-EFGH-JK")
	if err != nil || status != "expired" {
		t.Fatalf("status %s %v", status, err)
	}
	if _, err := st.ApprovePairing("ABCD-EFGH-JK"); err == nil {
		t.Fatal("approved an expired code")
	}
}

func pairPost(t *testing.T, h http.Handler, path, cookie string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://example.com"+path, strings.NewReader(form.Encode()))
	req.Host = "example.com"
	req.RemoteAddr = "127.0.0.1:9"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://example.com")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "fleet_admin", Value: cookie})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func pairGet(t *testing.T, h http.Handler, path, cookie string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://example.com"+path, nil)
	req.Host = "example.com"
	req.RemoteAddr = "127.0.0.1:9"
	req.AddCookie(&http.Cookie{Name: "fleet_admin", Value: cookie})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func pairCookie(t *testing.T, rec *httptest.ResponseRecorder, name string) string {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c.Value
		}
	}
	t.Fatalf("missing cookie %s", name)
	return ""
}

func pairCSRF(t *testing.T, body string) string {
	t.Helper()
	const marker = `name="csrf" value="`
	i := strings.Index(body, marker)
	if i < 0 {
		t.Fatalf("no csrf in %s", body)
	}
	rest := body[i+len(marker):]
	j := strings.IndexByte(rest, '"')
	return rest[:j]
}
