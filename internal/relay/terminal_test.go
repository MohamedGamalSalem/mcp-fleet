package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func terminalHTTP(body any) *http.Request {
	r := httptest.NewRequest("POST", testPasskeyOrigin+"/admin", bytes.NewReader(protocol.Encode(body)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", testPasskeyOrigin)
	r.TLS.ServerName = "relay.example.test"
	r.RemoteAddr = "100.71.1.2:53534"
	return r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("100.71.1.1"), Port: 9443}))
}

func TestTerminalPrivateTransport(t *testing.T) {
	s := New(openAdminStore(t), nil)
	s.PublicURL = testPasskeyOrigin
	r := terminalHTTP(nil)
	for _, bad := range [][]string{nil, {"0.0.0.0/0"}, {"100.0.0.0/8"}, {"100.71.1.2", "192.0.2.5"}, {"::/0"}, {"100.64.0.0/10", "fc00::/6"}} {
		s.Allow, _ = ParseAllowList(bad)
		if s.privateTerminal(r) {
			t.Errorf("accepted unrestricted or public allowance %v", bad)
		}
	}
	s.Allow, _ = ParseAllowList([]string{"127.0.0.1", "::1", "100.64.0.0/10", "192.168.1.0/24", "fd10::/16"})
	if !s.privateTerminal(r) {
		t.Fatal("private HTTPS unavailable")
	}
	for name, edit := range map[string]func(*http.Request){
		"unlisted":      func(r *http.Request) { r.RemoteAddr = "10.0.0.2:12" },
		"public":        func(r *http.Request) { r.RemoteAddr = "203.0.113.10:12" },
		"proxied":       func(r *http.Request) { r.Header.Set("Forwarded", "for=100.71.1.2") },
		"forwarded":     func(r *http.Request) { r.Header.Set("X-Forwarded-For", "100.71.1.2") },
		"anonymous TLS": func(r *http.Request) { r.TLS.ServerName = "wrong.test" },
		"http":          func(r *http.Request) { r.TLS = nil },
		"alias":         func(r *http.Request) { r.Host = "relay.example.test:10443" },
		"public interface": func(r *http.Request) {
			*r = *r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("192.0.2.1")}))
		},
	} {
		r := terminalHTTP(nil)
		edit(r)
		if s.privateTerminal(r) {
			t.Errorf("accepted %s", name)
		}
	}
	s.quickstart = &LocalWorkspace{}
	if s.privateTerminal(terminalHTTP(nil)) {
		t.Fatal("Quickstart accepted")
	}
}

type terminalCaller struct {
	mu      sync.Mutex
	calls   []string
	stopped chan struct{}
	block   chan struct{}
}

func (c *terminalCaller) Close() {}
func (c *terminalCaller) Request(ctx context.Context, typ string, body any) (protocol.Message, error) {
	if typ != protocol.TypeOwnerTerminal {
		panic("routed outside owner scope")
	}
	q := body.(protocol.TerminalRequest)
	c.mu.Lock()
	c.calls = append(c.calls, q.Op)
	c.mu.Unlock()
	out := protocol.TerminalReply{OK: true, Status: "running"}
	if q.Op == "poll" {
		if c.block != nil {
			select {
			case <-ctx.Done():
				return protocol.Message{}, ctx.Err()
			case <-c.block:
			}
		}
		out.Data = []byte("private-output")
		out.Next = q.Offset + len(out.Data)
	}
	if q.Op == "stop" {
		select {
		case c.stopped <- struct{}{}:
		default:
		}
	}
	return protocol.Message{Type: typ + "_result", Payload: protocol.Encode(out)}, nil
}

type terminalFixture struct {
	s           *Server
	m           store.Machine
	caller      *terminalCaller
	code, login string
	owner       store.AdminSession
	key         store.Passkey
	hash        []byte
}

func setupTerminal(t *testing.T) *terminalFixture {
	t.Helper()
	st := openAdminStore(t)
	s := New(st, nil)
	s.PublicURL = testPasskeyOrigin
	s.Allow, _ = ParseAllowList([]string{"100.71.1.2"})
	code, err := st.CreateEnrollment("workshop", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	id, raw, err := st.Enroll(code, "workshop", "desk", "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	m, err := st.GetMachineByID(id)
	if err != nil {
		t.Fatal(err)
	}
	host := &terminalCaller{stopped: make(chan struct{}, 2)}
	if !s.Hub.Add(m.Name, host) {
		t.Fatal("hub add")
	}
	hash := auth.HashSecret(raw)
	s.Hub.terminalHello(id, hash, host, protocol.Hello{DashboardTerminal: true})
	loginCode, sess, err := st.CreateAdminSession(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	key := store.Passkey{Name: "Personal device", Handle: []byte("handle"), CredentialID: []byte("id"), Data: []byte("key")}
	if err = st.AddPasskey(testPasskeyOrigin, sess.ID, key); err != nil {
		t.Fatal(err)
	}
	keys, err := st.Passkeys(testPasskeyOrigin)
	if err != nil {
		t.Fatal(err)
	}
	login, err := st.PasskeySession(testPasskeyOrigin, keys[0], keys[0].Data)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := st.AdminSessionByToken(login)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.closeTerminals("", "") })
	return &terminalFixture{s: s, m: m, caller: host, code: loginCode, login: login, owner: owner, key: keys[0], hash: hash}
}

func (f *terminalFixture) request(op string, body any, login string) *http.Request {
	r := terminalHTTP(body)
	r.Header.Set("X-Fleet-Terminal", op)
	if login != "" {
		sess, _ := f.s.Store.AdminSessionByToken(login)
		r.Header.Set("X-Fleet-CSRF", sess.CSRF)
		r.AddCookie(&http.Cookie{Name: adminCookie, Value: login})
	}
	return r
}
func (f *terminalFixture) send(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, r)
	return w
}

func TestTerminalActivationBoundary(t *testing.T) {
	f := setupTerminal(t)
	body := map[string]any{"machine": f.m.ID, "cols": 80, "rows": 24}
	for name, edit := range map[string]func(*http.Request){
		"no origin":         func(r *http.Request) { r.Header.Del("Origin"); r.Header.Set("Referer", testPasskeyOrigin+"/admin") },
		"wrong origin":      func(r *http.Request) { r.Header.Set("Origin", "https://other.test") },
		"csrf":              func(r *http.Request) { r.Header.Del("X-Fleet-CSRF") },
		"app bearer":        func(r *http.Request) { r.Header.Set("Authorization", "Bearer untrusted") },
		"untrusted context": func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"query":             func(r *http.Request) { r.URL.RawQuery = "machine=other" },
		"not JSON":          func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
		"no cookie":         func(r *http.Request) { r.Header.Del("Cookie") },
		"proxy":             func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") },
	} {
		req := f.request("begin", body, f.login)
		edit(req)
		if w := f.send(req); w.Code < 400 {
			t.Errorf("%s allowed", name)
		}
	}
	if w := f.send(f.request("begin", body, f.code)); w.Code != 403 {
		t.Fatalf("code-only owner: %d", w.Code)
	}
	if w := f.send(f.request("finish", struct{}{}, f.login)); w.Code < 400 {
		t.Fatal("missing step-up allowed")
	}
	if w := f.send(f.request("begin", map[string]any{"machine": f.m.ID, "cols": 80, "rows": 24, "command": "forbidden"}, f.login)); w.Code < 400 {
		t.Fatal("unexpected field")
	}
	w := f.send(f.request("begin", body, f.login))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"userVerification":"required"`) || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("begin HTTP %d", w.Code)
	}
	cookie := cookieValue(t, w, passkeyCookie)
	for i := 0; i < 2; i++ {
		r := f.request("finish", struct{}{}, f.login)
		r.AddCookie(&http.Cookie{Name: passkeyCookie, Value: cookie})
		if w = f.send(r); w.Code < 400 {
			t.Fatal("invalid assertion or replay accepted")
		}
	}
	if len(f.caller.calls) > 0 {
		t.Fatal("contacted agent without verification")
	}
}

func TestTerminalDeviceEligibility(t *testing.T) {
	f := setupTerminal(t)
	for _, hello := range []protocol.Hello{{}, {ReadOnly: true, DashboardTerminal: true}, {ReadOnly: true}} {
		f.s.Hub.terminalHello(f.m.ID, f.hash, f.caller, hello)
		if _, ok := f.s.terminalTarget(f.m.ID); ok {
			t.Fatal("old, read-only or disabled agent allowed")
		}
	}
	f.s.Hub.terminalHello(f.m.ID, f.hash, f.caller, protocol.Hello{DashboardTerminal: true})
	target, ok := f.s.terminalTarget(f.m.ID)
	if !ok {
		t.Fatal("opt-in ignored")
	}
	if err := f.s.Store.SetMachinePaused(f.m.Name, true); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.s.terminalTarget(f.m.ID); ok {
		t.Fatal("paused agent")
	}
	if err := f.s.Store.SetMachinePaused(f.m.Name, false); err != nil {
		t.Fatal(err)
	}
	f.s.Hub.Remove(f.m.Name, f.caller)
	other := &terminalCaller{}
	f.s.Hub.Add(f.m.Name, other)
	if _, ok := f.s.terminalTarget(f.m.ID); ok {
		t.Fatal("opt-in followed reconnect")
	}
	f.s.Hub.terminalHello(f.m.ID, f.hash, other, protocol.Hello{DashboardTerminal: true})
	if f.s.targetCurrent(target) {
		t.Fatal("challenge followed reconnect")
	}
	f.s.Hub.terminalHello(f.m.ID, auth.HashSecret("bad"), other, protocol.Hello{DashboardTerminal: true})
	if _, ok := f.s.terminalTarget(f.m.ID); ok {
		t.Fatal("wrong credential allowed")
	}
}

func (f *terminalFixture) open(t *testing.T) string {
	t.Helper()
	target, ok := f.s.terminalTarget(f.m.ID)
	if !ok {
		t.Fatal("device ineligible")
	}
	raw, err := f.s.openTerminal(t.Context(), f.owner, terminalChallenge{target: target, cols: 80, rows: 24})
	if err != nil || raw == "" {
		t.Fatal("open")
	}
	return raw
}
func TestTerminalLeaseIsolationAndAudit(t *testing.T) {
	f := setupTerminal(t)
	ticket := f.open(t)
	body := map[string]any{"ticket": ticket, "data": []byte("private-input"), "seq": 1}
	other, err := f.s.Store.PasskeySession(testPasskeyOrigin, f.key, f.key.Data)
	if err != nil {
		t.Fatal(err)
	}
	for _, login := range []string{"", other, f.code} {
		if w := f.send(f.request("poll", body, login)); w.Code < 400 || strings.Contains(w.Body.String(), "private-output") {
			t.Fatal("another session read or wrote")
		}
		if w := f.send(f.request("stop", map[string]any{"ticket": ticket}, login)); w.Code < 400 {
			t.Fatal("another session stopped shell")
		}
	}
	w := f.send(f.request("poll", body, f.login))
	var out protocol.TerminalReply
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || string(out.Data) != "private-output" {
		t.Fatalf("poll %d", w.Code)
	}
	if w := f.send(f.request("stop", map[string]any{"ticket": ticket}, f.login)); w.Code != 204 {
		t.Fatalf("stop %d", w.Code)
	}
	if w := f.send(f.request("poll", body, f.login)); w.Code < 400 {
		t.Fatal("reused ended ticket")
	}
	if got := strings.Join(f.caller.calls, ","); got != "open,poll,stop" {
		t.Fatalf("unexpected calls %q", got)
	}
	events, err := f.s.Store.ListAudit(store.AuditFilter{})
	if err != nil || len(events) != 2 {
		t.Fatal("expected open and stop audit")
	}
	data, _ := json.Marshal(events)
	for _, bad := range []string{ticket, f.owner.CSRF, f.login, "private-input", "private-output", f.owner.ID} {
		if bytes.Contains(data, []byte(bad)) {
			t.Fatal("audit included sensitive data")
		}
	}
	if sessions, err := f.s.Store.ListSessions(""); err != nil || len(sessions) != 0 {
		t.Fatal("appeared in MCP session metadata")
	}
}

func TestTerminalRevocationWithoutBrowserTraffic(t *testing.T) {
	for _, change := range []string{"logout", "key", "pause", "revoke", "socket", "idle", "lifetime", "disconnect"} {
		t.Run(change, func(t *testing.T) {
			f := setupTerminal(t)
			ticket := f.open(t)
			var err error
			switch change {
			case "logout":
				err = f.s.Store.DeleteAdminSession(f.owner.ID)
			case "key":
				err = f.s.Store.RemovePasskey(testPasskeyOrigin, f.owner.ID, f.key.ID)
			case "pause":
				err = f.s.Store.SetMachinePaused(f.m.Name, true)
			case "revoke":
				err = f.s.Store.RevokeMachine(f.m.Name)
			case "socket":
				f.s.Hub.Remove(f.m.Name, f.caller)
			default:
				reg := &f.s.terminals
				reg.mu.Lock()
				lease := reg.live[string(auth.HashSecret(ticket))]
				switch change {
				case "idle":
					lease.lastInput = time.Now().Add(-limits.TerminalIdle)
				case "disconnect":
					lease.lastSeen = time.Now().Add(-limits.TerminalDisconnect)
				case "lifetime":
					lease.expires = time.Now()
				}
				reg.mu.Unlock()
			}
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-f.caller.stopped:
			case <-time.After(3 * time.Second):
				t.Fatal("orphan terminal")
			}
			if w := f.send(f.request("poll", map[string]string{"ticket": ticket}, f.login)); w.Code < 400 {
				t.Fatal("revoked lease revived")
			}
		})
	}
}

func TestTerminalPageAndAssetsArePrivate(t *testing.T) {
	f := setupTerminal(t)
	page := func(path, login string, proxy bool) *httptest.ResponseRecorder {
		r := terminalHTTP(nil)
		r.Method = "GET"
		r.URL.Path, r.URL.RawQuery, _ = strings.Cut(path, "?")
		r.Header.Del("Origin")
		if login != "" {
			r.AddCookie(&http.Cookie{Name: adminCookie, Value: login})
		}
		if proxy {
			r.Header.Set("Via", "proxy")
		}
		return f.send(r)
	}
	const view = "/admin?view=terminal"
	for _, path := range []string{"/admin/static/terminal.js", "/admin/static/xterm.mjs", "/admin/static/addon-fit.mjs", "/admin/static/xterm.css"} {
		for _, cred := range []string{"", f.code} {
			if w := page(path, cred, false); w.Code == 200 {
				t.Fatalf("exposed %s", path)
			}
		}
		if w := page(path, f.login, true); w.Code == 200 {
			t.Fatalf("proxied %s", path)
		}
		if w := page(path, f.login, false); w.Code != 200 || w.Body.Len() == 0 {
			t.Fatalf("missing asset %s HTTP %d", path, w.Code)
		}
	}
	for _, test := range []struct {
		login string
		proxy bool
		want  string
	}{
		{f.code, false, "Sign in with a passkey"},
		{f.login, true, "direct HTTPS"},
		{f.login, false, "Open terminal"},
	} {
		w := page(view, test.login, test.proxy)
		if w.Code != 200 || !strings.Contains(w.Body.String(), test.want) {
			t.Errorf("expected %q in HTTP %d", test.want, w.Code)
		}
		if test.proxy || test.login == f.code {
			if strings.Contains(w.Body.String(), "terminal.js") {
				t.Error("script in a disabled view")
			}
			continue
		}
		csp := w.Header().Get("Content-Security-Policy")
		if strings.Contains(csp, "unsafe-") || !strings.Contains(csp, "'nonce-") || !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Error("terminal CSP")
		}
		if !strings.Contains(w.Body.String(), f.m.Name) || !strings.Contains(w.Body.String(), f.owner.CSRF) {
			t.Error("missing verified device or session")
		}
	}
	if w := page("/admin", f.login, false); !strings.Contains(w.Body.String(), "view=terminal") || !strings.Contains(w.Body.String(), "machine="+f.m.ID) {
		t.Error("missing dashboard shortcut")
	}
	f.s.Hub.terminalHello(f.m.ID, f.hash, f.caller, protocol.Hello{ReadOnly: true})
	if w := page(view, f.login, false); !strings.Contains(w.Body.String(), "Read-only") || strings.Contains(w.Body.String(), "terminal.js") {
		t.Error("read-only view")
	}
	f.s.quickstart = &LocalWorkspace{}
	if w := page(view, f.login, false); strings.Contains(w.Body.String(), "Open terminal") {
		t.Fatal("Quickstart terminal")
	}
}

func TestRevocationDuringTerminalPollDiscardsReply(t *testing.T) {
	f := setupTerminal(t)
	f.caller.block = make(chan struct{})
	ticket := f.open(t)
	w := make(chan *httptest.ResponseRecorder, 1)
	r := f.request("poll", map[string]string{"ticket": ticket}, f.login)
	go func() { w <- f.send(r) }()
	deadline := time.Now().Add(time.Second * 2)
	for {
		f.caller.mu.Lock()
		ready := len(f.caller.calls) == 2
		f.caller.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no poll")
		}
		time.Sleep(time.Millisecond)
	}
	if err := f.s.Store.DeleteAdminSession(f.owner.ID); err != nil {
		t.Fatal(err)
	}
	close(f.caller.block)
	resp := <-w
	if resp.Code < 400 || bytes.Contains(resp.Body.Bytes(), []byte("private-output")) {
		t.Fatal("revoked session received response")
	}
}

func TestMissingTerminalTargetNeverFallsBack(t *testing.T) {
	f := setupTerminal(t)
	request := func(id string) string {
		r := terminalHTTP(nil)
		r.Method = "GET"
		r.URL.RawQuery = "view=terminal&machine=" + id
		r.AddCookie(&http.Cookie{Name: adminCookie, Value: f.login})
		return f.send(r).Body.String()
	}
	if view := request("not-available"); !strings.Contains(view, "Choose a device") || !strings.Contains(view, `value="" selected`) {
		t.Fatal("stale deep link silently selected a replacement")
	}
	if view := request(f.m.ID); !strings.Contains(view, `data-name="workshop" selected`) {
		t.Fatal("device shortcut failed to preselect exact target")
	}
}
