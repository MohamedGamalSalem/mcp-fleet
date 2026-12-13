package relay

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	fleetauth "github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
	fleetoauth "github.com/MohamedGamalSalem/mcp-fleet/internal/oauth"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestAdminDashboardSystemStatsAndFilters(t *testing.T) {
	st := openAdminStore(t)
	machines := make(map[string]store.Machine)
	credentials := make(map[string][]byte)
	for _, name := range []string{"empty", "live-good", "live-low", "offline", "stale"} {
		machines[name], credentials[name] = adminDashboardEnroll(t, st, name)
	}

	srv := New(st, nil)
	liveGoodCaller := &closeCaller{}
	liveLowCaller := &closeCaller{}
	staleCaller := &closeCaller{}
	emptyCaller := &closeCaller{}
	for name, caller := range map[string]Caller{
		"live-good": liveGoodCaller,
		"live-low":  liveLowCaller,
		"stale":     staleCaller,
		"empty":     emptyCaller,
	} {
		if !srv.Hub.Add(name, caller) {
			t.Fatalf("register %s", name)
		}
	}

	zeroCPU := 0.0
	if !srv.Hub.cacheSystemStats(machines["live-good"].ID, liveGoodCaller, credentials["live-good"], &protocol.SystemStats{
		CPUModel:        "Example CPU",
		LogicalCPUs:     8,
		OSVersion:       "Test OS 1",
		CPUPercent:      &zeroCPU,
		MemoryTotal:     1000,
		MemoryAvailable: 400,
		UptimeSeconds:   2 * 60 * 60,
		Disks: []protocol.DiskStats{
			{Name: "/", Total: 100, Free: 15},
		},
	}) {
		t.Fatal("cache live-good stats")
	}

	liveCPU := 12.5
	if !srv.Hub.cacheSystemStats(machines["live-low"].ID, liveLowCaller, credentials["live-low"], &protocol.SystemStats{
		CPUModel:   "Low Disk CPU",
		CPUPercent: &liveCPU,
		Disks: []protocol.DiskStats{
			{Name: "C:", Total: 100, Free: 14},
		},
	}) {
		t.Fatal("cache live-low stats")
	}

	staleCPU := 5.0
	if !srv.Hub.cacheSystemStats(machines["stale"].ID, staleCaller, credentials["stale"], &protocol.SystemStats{
		CPUModel:   "Stale CPU",
		CPUPercent: &staleCPU,
	}) {
		t.Fatal("cache stale stats")
	}
	srv.Hub.mu.Lock()
	sample := srv.Hub.systems[machines["stale"].ID]
	sample.received = time.Now().Add(-systemStatsStaleAfter - time.Second)
	srv.Hub.systems[machines["stale"].ID] = sample
	srv.Hub.mu.Unlock()

	h := srv.Handler()
	cookie, _ := adminDashboardLogin(t, h, st)
	page := getAdmin(t, h, "/admin", cookie)
	if page.Code != http.StatusOK {
		t.Fatalf("devices status %d: %s", page.Code, page.Body.String())
	}
	body := page.Body.String()

	liveGood := adminDashboardMachine(body, "live-good")
	for _, want := range []string{
		"Example CPU",
		"8 logical CPUs",
		"Test OS 1",
		"0.0%",
		"600 B / 1000 B",
		"15 B free / 100 B",
		"2h 0m",
	} {
		if !strings.Contains(liveGood, want) {
			t.Fatalf("live-good missing %q:\n%s", want, liveGood)
		}
	}
	if strings.Contains(liveGood, "Low disk space") {
		t.Fatalf("exactly 15%% free must not be low disk:\n%s", liveGood)
	}

	liveLow := adminDashboardMachine(body, "live-low")
	for _, want := range []string{
		"14 B free / 100 B",
		"Low disk space: C: 14 B free (14%)",
		"Low disk",
		"Low space",
	} {
		if !strings.Contains(liveLow, want) {
			t.Fatalf("live-low missing %q:\n%s", want, liveLow)
		}
	}

	stale := adminDashboardMachine(body, "stale")
	if !strings.Contains(stale, "System reporting is stale.") || !strings.Contains(stale, "Stale CPU") {
		t.Fatalf("stale machine did not retain its sample and warning:\n%s", stale)
	}

	empty := adminDashboardMachine(body, "empty")
	if !strings.Contains(empty, "No system sample has been received.") ||
		!strings.Contains(empty, "may be older or may not have opted in") {
		t.Fatalf("empty telemetry state missing:\n%s", empty)
	}

	offline := adminDashboardMachine(body, "offline")
	if !strings.Contains(offline, "The agent is offline, so current system data is unavailable.") {
		t.Fatalf("offline state missing:\n%s", offline)
	}

	online := getAdmin(t, h, "/admin?show=online", cookie).Body.String()
	for _, name := range []string{"empty", "live-good", "live-low", "stale"} {
		if adminDashboardMachine(online, name) == "" {
			t.Fatalf("online filter missing %s", name)
		}
	}
	if adminDashboardMachine(online, "offline") != "" {
		t.Fatal("online filter included offline machine")
	}

	offlinePage := getAdmin(t, h, "/admin?show=offline", cookie).Body.String()
	if adminDashboardMachine(offlinePage, "offline") == "" {
		t.Fatal("offline filter missing offline machine")
	}
	for _, name := range []string{"empty", "live-good", "live-low", "stale"} {
		if adminDashboardMachine(offlinePage, name) != "" {
			t.Fatalf("offline filter included %s", name)
		}
	}

	attention := getAdmin(t, h, "/admin?show=attention", cookie).Body.String()
	for _, name := range []string{"empty", "live-low", "offline", "stale"} {
		if adminDashboardMachine(attention, name) == "" {
			t.Fatalf("attention filter missing %s", name)
		}
	}
	if adminDashboardMachine(attention, "live-good") != "" {
		t.Fatal("attention filter included the healthy machine")
	}

	if err := st.SetMachinePaused("live-good", true); err != nil {
		t.Fatal(err)
	}
	paused := adminDashboardMachine(getAdmin(t, h, "/admin?show=attention", cookie).Body.String(), "live-good")
	if !strings.Contains(paused, "System metrics are hidden while paused.") || strings.Contains(paused, "Example CPU") {
		t.Fatalf("paused machine must show a warning and hide its sample:\n%s", paused)
	}
}

func TestAdminClientsAccessEscapingCSRFAndRedaction(t *testing.T) {
	st := openAdminStore(t)
	adminDashboardEnroll(t, st, "box")
	srv := New(st, nil)
	h := srv.Handler()
	cookie, csrf := adminDashboardLogin(t, h, st)

	staticRaw, staticToken, err := st.CreateTokenGrants("static-a", []string{"box"}, 0, `{"box":["read","git"]}`)
	if err != nil {
		t.Fatal(err)
	}
	allCapsRaw, allCapsToken, err := st.CreateTokenGrants("all-caps", []string{"box"}, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	revokedRaw, revokedToken, err := st.CreateTokenGrants("revoked-entry", []string{"box"}, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeStaticTokenByID(revokedToken.ID); err != nil {
		t.Fatal(err)
	}
	expiredRaw, expiredToken, err := st.CreateTokenGrants("expired-entry", []string{"box"}, time.Nanosecond, "")
	if err != nil {
		t.Fatal(err)
	}

	const (
		clientName = `<script>alert("x")</script>`
		secretHash = "sentinel-secret-hash"
	)
	client, err := st.CreateOAuthClient(clientName, []string{"http://127.0.0.1:9999/cb"}, []byte(secretHash))
	if err != nil {
		t.Fatal(err)
	}
	issued, err := st.IssueGrant(
		client.ID,
		[]string{"box"},
		"http://example.com/mcp",
		"fleet",
		`{"box":["read"]}`,
		"",
		time.Hour,
		time.Hour,
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AuthenticateToken(staticRaw); err != nil {
		t.Fatal(err)
	}

	page := getAdmin(t, h, "/admin/clients", cookie)
	if page.Code != http.StatusOK {
		t.Fatalf("clients status %d: %s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	for _, want := range []string{
		"static-a",
		"all-caps",
		"revoked-entry",
		"expired-entry",
		"box: git, read",
		"All capabilities",
		"No expiry",
		"Never",
		"Revoked",
		"Expired",
		"&lt;script&gt;",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("clients page missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "<script>") {
		t.Fatalf("client name was not escaped:\n%s", body)
	}
	for _, secret := range []string{
		staticRaw,
		allCapsRaw,
		revokedRaw,
		expiredRaw,
		issued.Access,
		issued.Refresh,
		secretHash,
	} {
		if strings.Contains(body, secret) {
			t.Fatalf("clients page exposed secret or raw token")
		}
	}
	const revokePath = "/admin/tokens/revoke"
	if strings.Count(body, `action="`+revokePath+`"`) != 2 || strings.Count(body, `name="token_id"`) != 2 {
		t.Fatal("only active static tokens should have static revoke forms")
	}
	for _, tok := range []store.Token{staticToken, allCapsToken} {
		if !strings.Contains(body, `name="token_id" value="`+tok.ID+`"`) {
			t.Fatalf("missing immutable revoke ID for %s", tok.Name)
		}
	}
	if strings.Contains(body, `<input type="hidden" name="token_hash"`) {
		t.Fatal("clients page exposed a token hash field")
	}

	unauthPage := getAdmin(t, h, "/admin/clients", "")
	if unauthPage.Code != http.StatusSeeOther || unauthPage.Header().Get("Location") != "/admin" {
		t.Fatalf("unauthenticated clients page status=%d location=%q", unauthPage.Code, unauthPage.Header().Get("Location"))
	}
	originalForm := url.Values{"csrf": {csrf}, "token_id": {staticToken.ID}}
	unauthPost := postForm(t, h, revokePath, "", originalForm)
	if unauthPost.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated token revoke status %d", unauthPost.Code)
	}

	getMutation := getAdmin(t, h, revokePath+"?token_id="+staticToken.ID, cookie)
	if getMutation.Code != http.StatusNotFound {
		t.Fatalf("GET token revoke status %d", getMutation.Code)
	}
	if _, err := st.AuthenticateToken(staticRaw); err != nil {
		t.Fatalf("GET revoked token: %v", err)
	}

	noCSRF := postForm(t, h, revokePath, cookie, url.Values{"token_id": {staticToken.ID}})
	if noCSRF.Code != http.StatusForbidden {
		t.Fatalf("missing csrf status %d", noCSRF.Code)
	}
	if _, err := st.AuthenticateToken(staticRaw); err != nil {
		t.Fatalf("missing-CSRF request revoked token: %v", err)
	}

	revoked := postForm(t, h, revokePath, cookie, originalForm)
	if revoked.Code != http.StatusSeeOther || revoked.Header().Get("Location") != "/admin/clients" {
		t.Fatalf("original revoke status %d, location %q", revoked.Code, revoked.Header().Get("Location"))
	}
	if _, err := st.AuthenticateToken(staticRaw); !errors.Is(err, store.ErrRevoked) {
		t.Fatalf("original token after revoke: %v", err)
	}

	replacementRaw, replacement, err := st.CreateTokenGrants(staticToken.Name, staticToken.Machines, 0, staticToken.Capabilities)
	if err != nil {
		t.Fatal(err)
	}
	if replacement.ID == staticToken.ID {
		t.Fatal("replacement token reuses the stale token ID")
	}
	for label, form := range map[string]url.Values{
		"stale ID":   originalForm,
		"name only":  {"csrf": {csrf}, "name": {replacement.Name}},
		"OAuth ID":   {"csrf": {csrf}, "token_id": {issued.AccessID}},
		"expired ID": {"csrf": {csrf}, "token_id": {expiredToken.ID}},
	} {
		rejected := postForm(t, h, revokePath, cookie, form)
		if rejected.Code != http.StatusOK || !strings.Contains(rejected.Body.String(), "not found") {
			t.Fatalf("%s should render a not found error, got status %d", label, rejected.Code)
		}
	}
	if _, err := st.AuthenticateToken(replacementRaw); err != nil {
		t.Fatalf("replacement after rejected revokes: %v", err)
	}
	if _, err := st.AuthenticateToken(issued.Access); err != nil {
		t.Fatalf("OAuth access after static revoke attempt: %v", err)
	}
	if _, err := st.AuthenticateToken(expiredRaw); !errors.Is(err, store.ErrTokenExpired) {
		t.Fatalf("expired token after static revoke attempt: %v", err)
	}

	revoked = postForm(t, h, revokePath, cookie, url.Values{"csrf": {csrf}, "token_id": {replacement.ID}})
	if revoked.Code != http.StatusSeeOther || revoked.Header().Get("Location") != "/admin/clients" {
		t.Fatalf("replacement revoke status %d, location %q", revoked.Code, revoked.Header().Get("Location"))
	}
	if _, err := st.AuthenticateToken(replacementRaw); !errors.Is(err, store.ErrRevoked) {
		t.Fatalf("replacement token after revoke: %v", err)
	}
}

func TestAdminExpiredAccessWithLiveRefreshIsRevocable(t *testing.T) {
	st := openAdminStore(t)
	adminDashboardEnroll(t, st, "box")
	h := New(st, nil).Handler()
	cookie, csrf := adminDashboardLogin(t, h, st)

	client, err := st.CreateOAuthClient("renewable-client", []string{"http://127.0.0.1:9999/cb"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	issued, err := st.IssueGrant(
		client.ID,
		[]string{"box"},
		"http://example.com/mcp",
		fleetoauth.Scope,
		`{"box":["read"]}`,
		"",
		time.Nanosecond,
		time.Hour,
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AuthenticateToken(issued.Access); !errors.Is(err, store.ErrTokenExpired) {
		t.Fatalf("access before revoke: got %v, want expired token", err)
	}

	page := getAdmin(t, h, "/admin/clients", cookie)
	if page.Code != http.StatusOK {
		t.Fatalf("clients status %d", page.Code)
	}
	_, rest, found := strings.Cut(page.Body.String(), `<form method="post" action="/admin/grants/revoke">`)
	form, _, closed := strings.Cut(rest, "</form>")
	if !found || !closed || !strings.Contains(form, `name="id" value="`+issued.AccessID+`"`) {
		t.Fatal("missing revoke form for expired access with a live refresh")
	}
	if csrfToken(t, form) != csrf {
		t.Fatal("wrong CSRF token in grant revoke form")
	}

	rec := postForm(t, h, "/admin/grants/revoke", cookie, url.Values{"csrf": {csrf}, "id": {issued.AccessID}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/clients" {
		t.Fatalf("revoke status %d, location %q", rec.Code, rec.Header().Get("Location"))
	}
	if _, err := st.RotateGrant(issued.Refresh, client.ID, "http://example.com/mcp", 0, 0); !errors.Is(err, store.ErrInvalidGrant) {
		t.Fatalf("refresh after revoke: %v", err)
	}
}

func adminDashboardLogin(t *testing.T, h http.Handler, st *store.Store) (cookie, csrf string) {
	t.Helper()
	approval, err := st.CreateApproval(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	login := postForm(t, h, "/admin/login", "", url.Values{"code": {approval}})
	if login.Code != http.StatusSeeOther {
		t.Fatalf("admin login status %d: %s", login.Code, login.Body.String())
	}
	cookie = cookieValue(t, login, adminCookie)
	page := getAdmin(t, h, "/admin", cookie)
	csrf = csrfToken(t, page.Body.String())
	return cookie, csrf
}

func adminDashboardEnroll(t *testing.T, st *store.Store, name string) (store.Machine, []byte) {
	t.Helper()
	code, err := st.CreateEnrollment(name, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	_, credential, err := st.Enroll(code, name, name+".example", "darwin", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateMachineInfo(name, name+".example", "darwin", "arm64", "v-test"); err != nil {
		t.Fatal(err)
	}
	machine, err := st.GetMachine(name)
	if err != nil {
		t.Fatal(err)
	}
	return machine, fleetauth.HashSecret(credential)
}

func adminDashboardMachine(body, name string) string {
	marker := "<strong>" + name + "</strong>"
	at := strings.Index(body, marker)
	if at < 0 {
		return ""
	}
	start := strings.LastIndex(body[:at], "<details")
	end := strings.Index(body[at:], "</details>")
	if start < 0 || end < 0 {
		return ""
	}
	return body[start : at+end+len("</details>")]
}
