package relay

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	fleetoauth "github.com/MohamedGamalSalem/mcp-fleet/internal/oauth"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func newConsentRequest(t *testing.T, st *store.Store, h http.Handler, endpoint, cookie string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	const redirect = "http://127.0.0.1:9999/cb"
	client, err := st.CreateOAuthClient("Test app", []string{redirect}, nil)
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values{
		"client_id": {client.ID}, "redirect_uri": {redirect}, "response_type": {"code"},
		"code_challenge":        {fleetoauth.S256Challenge(strings.Repeat("v", 43))},
		"code_challenge_method": {"S256"}, "resource": {"http://example.com/mcp"}, "scope": {fleetoauth.Scope},
	}
	page := getAdmin(t, h, endpoint+"?"+q.Encode(), cookie)
	_, after, ok := strings.Cut(page.Body.String(), `name="request" value="`)
	if !ok || page.Code != http.StatusOK {
		t.Fatalf("missing consent form (HTTP %d)", page.Code)
	}
	id, _, _ := strings.Cut(after, `"`)
	return page, id
}

func TestQuickstartConsent(t *testing.T) {
	st := openAdminStore(t)
	adminDashboardEnroll(t, st, "local")
	s, err := NewQuickstart(st, nil, LocalWorkspace{Root: "/my/project"})
	if err != nil {
		t.Fatal(err)
	}
	s.PublicURL = "http://example.com"
	h := s.Handler()
	meta := getAdmin(t, h, "/.well-known/oauth-authorization-server", "")
	if !strings.Contains(meta.Body.String(), "http://example.com/admin/connect") {
		t.Fatal("local approval endpoint missing from discovery")
	}
	cookie, sess, err := st.CreateAdminSession(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	const endpoint = "/admin/connect"
	page, id := newConsentRequest(t, st, h, endpoint, cookie)
	body := page.Body.String()
	if !strings.Contains(body, "/my/project") || !strings.Contains(body, sess.CSRF) ||
		strings.Contains(body, `name="code"`) || strings.Count(body, `name="grant"`) != 1 {
		t.Fatal("signed-in owner should see the folder, CSRF form and a single permission")
	}
	form := url.Values{"request": {id}, "grant": {"local:read"}}
	if rec := postForm(t, h, endpoint, "", form); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing session status %d", rec.Code)
	}
	if rec := postForm(t, h, endpoint, cookie, form); rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status %d", rec.Code)
	}
	form.Set("csrf", sess.CSRF)
	for _, grant := range []string{"*:read", "local:read,write", "local:shell", "other:read"} {
		form["grant"] = []string{"local:read", grant}
		if rec := postForm(t, h, endpoint, cookie, form); rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid grant %s status %d", grant, rec.Code)
		}
	}
	form.Set("grant", "local:read")
	if rec := postForm(t, h, endpoint, cookie, form); rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "http://127.0.0.1:9999/cb?") {
		t.Fatalf("valid consent status %d", rec.Code)
	}
	if rec := postForm(t, h, endpoint, cookie, form); rec.Code != http.StatusBadRequest {
		t.Fatal("pending approval was reusable")
	}

	// A different browser can enter a code, but receives no folder path,
	// owner session or expanded access through the original OAuth route.
	page, id = newConsentRequest(t, st, h, endpoint, "")
	if strings.Contains(page.Body.String(), "/my/project") || !strings.Contains(page.Body.String(), `name="code"`) {
		t.Fatal("expected a private, code-based fallback")
	}
	code, err := st.CreateApproval(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	form = url.Values{"request": {id}, "grant": {"*:read"}, "code": {code}}
	if rec := postForm(t, h, "/authorize", "", form); rec.Code != http.StatusBadRequest {
		t.Fatal("wildcard grant accepted")
	}
	form.Set("grant", "local:read")
	if rec := postForm(t, h, "/authorize", "", form); rec.Code != http.StatusFound {
		t.Fatalf("valid fallback code status %d", rec.Code)
	}
}

func TestQuickstartRoutes(t *testing.T) {
	st := openAdminStore(t)
	adminDashboardEnroll(t, st, "local")
	opened, stopped := false, false
	s, err := NewQuickstart(st, nil, LocalWorkspace{
		Root: "/my/project", Sample: true,
		OpenFolder: func() error { opened = true; return nil },
		Stop:       func() { stopped = true },
	})
	if err != nil {
		t.Fatal(err)
	}
	s.PublicURL = "http://example.com"
	h := s.Handler()
	cookie, sess, err := st.CreateAdminSession(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/enroll", "/api/v1/pair", "/admin/pair", "/admin/pair/approve", "/admin/devices/revoke"} {
		rec := postForm(t, h, path, cookie, url.Values{"csrf": {sess.CSRF}, "name": {"local"}})
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status %d", path, rec.Code)
		}
	}
	for _, path := range []string{"/admin/workspace/open", "/admin/workspace/stop"} {
		postForm(t, h, path, cookie, url.Values{})
		postForm(t, h, path, "", url.Values{"csrf": {sess.CSRF}})
	}
	if opened || stopped {
		t.Fatal("desktop action ran without session and CSRF")
	}
	for _, path := range []string{"/admin/workspace/open", "/admin/workspace/stop"} {
		postForm(t, h, path, cookie, url.Values{"csrf": {sess.CSRF}})
	}
	if !opened || !stopped {
		t.Fatal("owner desktop actions unavailable")
	}
	for _, req := range []*http.Request{
		httptest.NewRequest("GET", "http://other.example/admin", nil),
		httptest.NewRequest("GET", "http://example.com/admin", nil),
	} {
		if req.Host != "example.com" {
			req.RemoteAddr = "127.0.0.1:1234"
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatal("expected both a loopback peer and a matching host")
		}
	}
}

func TestReadOnlyPresetOnMultipleMachines(t *testing.T) {
	st := openAdminStore(t)
	adminDashboardEnroll(t, st, "first")
	adminDashboardEnroll(t, st, "second")
	h := New(st, nil).Handler()
	page, id := newConsentRequest(t, st, h, "/authorize", "")
	if strings.Contains(page.Body.String(), " checked>") {
		t.Fatal("multiple machines must start with an explicit choice")
	}
	code, err := st.CreateApproval(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"request": {id}, "read_only": {"second"}, "code": {code}}
	rec := postForm(t, h, "/authorize", "", form)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `value="second:read" checked>`) || strings.Count(body, " checked>") != 1 ||
		!strings.Contains(body, `value="second" selected>`) || strings.Contains(body, code) {
		t.Fatal("preset should preview one read permission and retain no secret")
	}
	form.Del("read_only")
	form.Set("grant", "second:read")
	if rec := postForm(t, h, "/authorize", "", form); rec.Code != http.StatusFound {
		t.Fatalf("preview consumed the request or code: %d", rec.Code)
	}
}

func TestDeclineEndsOnlyThisRequest(t *testing.T) {
	st := openAdminStore(t)
	adminDashboardEnroll(t, st, "laptop")
	h := New(st, nil).Handler()
	_, id := newConsentRequest(t, st, h, "/authorize", "")
	code, err := st.CreateApproval(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"request": {id}, "code": {code}, "deny": {"yes"}, "grant": {"laptop:read"}}
	rec := postForm(t, h, "/authorize", "", form)
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || rec.Code != http.StatusFound || loc.Query().Get("error") != "access_denied" || loc.Query().Get("code") != "" {
		t.Fatal("expected an OAuth refusal without a code")
	}
	if _, err := st.GetPending(id); err == nil {
		t.Fatal("declined request still pending")
	}
	if err := st.ConsumeApproval(code); err != nil {
		t.Fatal("decline consumed an owner code")
	}
}

func TestWorkspaceDisplaysAndRevokesRefreshableApp(t *testing.T) {
	st := openAdminStore(t)
	adminDashboardEnroll(t, st, "local")
	s, err := NewQuickstart(st, nil, LocalWorkspace{Root: "/my/project"})
	if err != nil {
		t.Fatal(err)
	}
	s.PublicURL = "http://example.com"
	h := s.Handler()
	cookie, sess, err := st.CreateAdminSession(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	client, err := st.CreateOAuthClient("Reader", []string{"http://127.0.0.1:9999/cb"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	check := func(label, status string) {
		t.Helper()
		page := getAdmin(t, h, "/admin/clients", cookie)
		rec := getAdmin(t, h, "/admin/workspace/status", cookie)
		if !strings.Contains(page.Body.String(), label) || !strings.Contains(rec.Body.String(), status) {
			t.Fatalf("missing app state %s, %s", label, status)
		}
	}
	check(">No access<", `"approved":0`)
	grant, err := st.IssueGrant(client.ID, []string{"local"}, "http://example.com/mcp", fleetoauth.Scope, `{"local":["read"]}`, "", time.Millisecond, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Millisecond)
	check(">Read only<", `"approved":1`)
	form := url.Values{"id": {client.ID}, "csrf": {sess.CSRF}}
	if rec := postForm(t, h, "/admin/clients/revoke", cookie, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("revoke HTTP %d", rec.Code)
	}
	check(">Revoked<", `"approved":0`)
	if _, err := st.RotateGrant(grant.Refresh, client.ID, "http://example.com/mcp", time.Hour, time.Hour); err == nil {
		t.Fatal("revoked client refreshed")
	}
}
