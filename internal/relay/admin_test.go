package relay

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestAdminDashboard(t *testing.T) {
	st := openAdminStore(t)
	code, err := st.CreateEnrollment("laptop", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Enroll(code, "laptop", "host", "linux", "amd64"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateMachineInfo("laptop", "host", "linux", "amd64", "v0.3.0"); err != nil {
		t.Fatal(err)
	}
	if err := st.AddAudit(store.AuditEvent{TokenName: "cursor", Machine: "laptop", Tool: "run_command", Args: `{"command":"echo"}`, OK: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateOAuthClient("claude", []string{"http://127.0.0.1:9/callback"}, nil); err != nil {
		t.Fatal(err)
	}
	approval, err := st.CreateApproval(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(st, nil)
	caller := &closeCaller{}
	if !srv.Hub.Add("laptop", caller) {
		t.Fatal("hub add")
	}
	srv.Allow, err = ParseAllowList([]string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	denied := httptest.NewRequest(http.MethodGet, "/admin", nil)
	denied.RemoteAddr = "203.0.113.8:9"
	denied.Header.Set("X-Forwarded-For", "127.0.0.1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, denied)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("allow status %d", rec.Code)
	}
	srv.Allow = nil
	h = srv.Handler()

	login := postForm(t, h, "/admin/login", "", url.Values{"code": {approval}})
	if login.Code != http.StatusSeeOther {
		t.Fatalf("login %d %s", login.Code, login.Body.String())
	}
	rawCookie := cookieValue(t, login, "fleet_admin")
	if !strings.HasPrefix(rawCookie, "adm_") {
		t.Fatalf("cookie %q", rawCookie)
	}
	if login.Result().Cookies()[0].HttpOnly != true {
		t.Fatal("cookie is readable from script")
	}

	page := getAdmin(t, h, "/admin", rawCookie)
	body := page.Body.String()
	for _, want := range []string{"laptop", "online", "linux", "amd64", "v0.3.0"} {
		if !strings.Contains(body, want) {
			t.Fatalf("devices page missing %q\n%s", want, body)
		}
	}
	csrf := csrfToken(t, body)

	noCSRF := postForm(t, h, "/admin/devices/pause", rawCookie, url.Values{"name": {"laptop"}})
	if noCSRF.Code != http.StatusForbidden {
		t.Fatalf("missing csrf %d", noCSRF.Code)
	}
	paused := postForm(t, h, "/admin/devices/pause", rawCookie, url.Values{"csrf": {csrf}, "name": {"laptop"}})
	if paused.Code != http.StatusSeeOther {
		t.Fatalf("pause %d %s", paused.Code, paused.Body.String())
	}
	if err := srv.ensureActive("laptop"); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("ensureActive: %v", err)
	}
	resumed := postForm(t, h, "/admin/devices/resume", rawCookie, url.Values{"csrf": {csrf}, "name": {"laptop"}})
	if resumed.Code != http.StatusSeeOther {
		t.Fatalf("resume %d", resumed.Code)
	}
	if err := srv.ensureActive("laptop"); err != nil {
		t.Fatal(err)
	}

	renamed := postForm(t, h, "/admin/devices/rename", rawCookie, url.Values{"csrf": {csrf}, "name": {"laptop"}, "new_name": {"desk"}})
	if renamed.Code != http.StatusSeeOther {
		t.Fatalf("rename %d %s", renamed.Code, renamed.Body.String())
	}
	if !srv.Hub.Online("desk") || srv.Hub.Online("laptop") {
		t.Fatal("hub did not follow the rename")
	}
	m, err := st.GetMachine("desk")
	if err != nil || m.Name != "desk" {
		t.Fatalf("renamed machine %+v %v", m, err)
	}

	clients := getAdmin(t, h, "/admin/clients", rawCookie)
	if !strings.Contains(clients.Body.String(), "claude") {
		t.Fatalf("clients page %s", clients.Body.String())
	}
	audit := getAdmin(t, h, "/admin/audit?tool=run_command&machine=desk", rawCookie)
	if !strings.Contains(audit.Body.String(), "run_command") || strings.Contains(audit.Body.String(), "read_file") {
		t.Fatalf("audit filter %s", audit.Body.String())
	}

	revoked := postForm(t, h, "/admin/devices/revoke", rawCookie, url.Values{"csrf": {csrf}, "name": {"desk"}})
	if revoked.Code != http.StatusSeeOther {
		t.Fatalf("revoke %d", revoked.Code)
	}
	if !caller.closed {
		t.Fatal("revoke left the socket open")
	}
	if srv.Hub.Online("desk") {
		t.Fatal("revoked machine is still online")
	}

	css := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/static/admin.css", nil)
	req.RemoteAddr = "127.0.0.1:9"
	h.ServeHTTP(css, req)
	if css.Code != http.StatusOK || !strings.Contains(css.Body.String(), "--accent") {
		t.Fatalf("css %d %s", css.Code, css.Body.String())
	}
	if strings.Contains(body, "http://") || strings.Contains(body, "https://cdn") {
		t.Fatal("dashboard referenced an external asset")
	}

	used := postForm(t, h, "/admin/login", "", url.Values{"code": {approval}})
	if used.Code != http.StatusUnauthorized {
		t.Fatalf("reused approval %d", used.Code)
	}
	if ct := used.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("401 login Content-Type %q, want text/html", ct)
	}
	_ = context.Background()
}

type closeCaller struct {
	closed bool
}

func (c *closeCaller) Request(context.Context, string, any) (protocol.Message, error) {
	return protocol.Message{}, nil
}

func (c *closeCaller) Close() { c.closed = true }

func openAdminStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func postForm(t *testing.T, h http.Handler, path, cookie string, form url.Values) *httptest.ResponseRecorder {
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

func getAdmin(t *testing.T, h http.Handler, path, cookie string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://example.com"+path, nil)
	req.Host = "example.com"
	req.RemoteAddr = "127.0.0.1:9"
	req.AddCookie(&http.Cookie{Name: "fleet_admin", Value: cookie})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func cookieValue(t *testing.T, rec *httptest.ResponseRecorder, name string) string {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c.Value
		}
	}
	t.Fatalf("missing cookie %s", name)
	return ""
}

func csrfToken(t *testing.T, body string) string {
	t.Helper()
	const marker = `name="csrf" value="`
	i := strings.Index(body, marker)
	if i < 0 {
		t.Fatalf("no csrf in %s", body)
	}
	rest := body[i+len(marker):]
	j := strings.IndexByte(rest, '"')
	if j < 0 {
		t.Fatal("csrf value")
	}
	return rest[:j]
}

func TestAdminSecureCookie(t *testing.T) {
	st := openAdminStore(t)
	approval, err := st.CreateApproval(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(st, nil)
	srv.PublicURL = "https://fleet.example.com"
	req := httptest.NewRequest(http.MethodPost, "https://fleet.example.com/admin/login", strings.NewReader(url.Values{"code": {approval}}.Encode()))
	req.Host = "fleet.example.com"
	req.RemoteAddr = "127.0.0.1:9"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://fleet.example.com")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		body, _ := io.ReadAll(rec.Body)
		t.Fatalf("login %d %s", rec.Code, body)
	}
	c := rec.Result().Cookies()[0]
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie secure=%v httpOnly=%v sameSite=%v", c.Secure, c.HttpOnly, c.SameSite)
	}

	pageReq := httptest.NewRequest(http.MethodGet, "https://fleet.example.com/admin", nil)
	pageReq.Host = "fleet.example.com"
	pageReq.RemoteAddr = "127.0.0.1:9"
	pageReq.AddCookie(&http.Cookie{Name: "fleet_admin", Value: c.Value})
	pageRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(pageRec, pageReq)
	csrf := csrfToken(t, pageRec.Body.String())

	logoutReq := httptest.NewRequest(http.MethodPost, "https://fleet.example.com/admin/logout", strings.NewReader(url.Values{"csrf": {csrf}}.Encode()))
	logoutReq.Host = "fleet.example.com"
	logoutReq.RemoteAddr = "127.0.0.1:9"
	logoutReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	logoutReq.Header.Set("Origin", "https://fleet.example.com")
	logoutReq.AddCookie(&http.Cookie{Name: "fleet_admin", Value: c.Value})
	logoutRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusSeeOther {
		t.Fatalf("logout %d %s", logoutRec.Code, logoutRec.Body.String())
	}
	lc := logoutRec.Result().Cookies()[0]
	if lc.Name != "fleet_admin" || lc.MaxAge >= 0 || !lc.Secure || !lc.HttpOnly || lc.SameSite != http.SameSiteStrictMode {
		t.Fatalf("logout cookie name=%q maxAge=%d secure=%v httpOnly=%v sameSite=%v", lc.Name, lc.MaxAge, lc.Secure, lc.HttpOnly, lc.SameSite)
	}
}
