package relay

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

const testPasskeyOrigin = "https://relay.example.test:9443"

func keyPost(h http.Handler, path, origin, admin, csrf, challenge string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, testPasskeyOrigin+"/admin/passkeys/"+path, strings.NewReader(`{"name":"Phone"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", origin)
	if admin != "" {
		r.AddCookie(&http.Cookie{Name: adminCookie, Value: admin})
	}
	if csrf != "" {
		r.Header.Set("X-Fleet-CSRF", csrf)
	}
	if challenge != "" {
		r.AddCookie(&http.Cookie{Name: passkeyCookie, Value: challenge})
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestPasskeysRequirePinnedHTTPS(t *testing.T) {
	st := openAdminStore(t)
	s := New(st, nil)
	for _, u := range []string{"", "http://relay.test", "https://127.0.0.1:8787", "https://[::1]", "https://one@two.test", "https://service.test/mcp", "https://relay.test?other"} {
		s.PublicURL = u
		if s.passkeyOrigin() != "" {
			t.Errorf("unexpected origin %q", u)
		}
		w := keyPost(s.Handler(), "login/begin", testPasskeyOrigin, "", "", "")
		if w.Code != http.StatusNotFound {
			t.Errorf("origin %q HTTP %d", u, w.Code)
		}
	}
	s.PublicURL = testPasskeyOrigin + "/"
	if s.passkeyOrigin() != testPasskeyOrigin {
		t.Fatal("trailing slash")
	}
	r := httptest.NewRequest("GET", testPasskeyOrigin+"/", nil)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/admin" {
		t.Fatalf("root did not open dashboard: %d", w.Code)
	}
	s.Allow, _ = ParseAllowList([]string{"192.0.2.56"})
	if w := keyPost(s.Handler(), "login/begin", testPasskeyOrigin, "", "", ""); w.Code != 403 {
		t.Fatal("passkeys bypassed the TCP allowlist")
	}
	s.quickstart = &LocalWorkspace{}
	if s.passkeyOrigin() != "" {
		t.Fatal("unexpected local passkeys")
	}
}

func TestPasskeyRegistrationNeedsOwnerAndCSRF(t *testing.T) {
	st := openAdminStore(t)
	raw, sess, err := st.CreateAdminSession(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil)
	s.PublicURL = testPasskeyOrigin
	h := s.Handler()
	for _, tt := range []struct{ origin, owner, csrf string }{
		{"", raw, sess.CSRF}, {"https://another.test", raw, sess.CSRF},
		{testPasskeyOrigin, "", sess.CSRF}, {testPasskeyOrigin, raw, ""}, {testPasskeyOrigin, raw, "different"},
	} {
		if w := keyPost(h, "register/begin", tt.origin, tt.owner, tt.csrf, ""); w.Code != 403 || len(w.Result().Cookies()) != 0 {
			t.Errorf("expected status 403, got %d", w.Code)
		}
	}
	valid := keyPost(h, "register/begin", testPasskeyOrigin, raw, sess.CSRF, "")
	if valid.Code != 200 {
		t.Fatalf("begin register: %d %s", valid.Code, valid.Body.String())
	}
	var creation struct {
		PublicKey struct {
			RP                     struct{ ID string }
			User                   struct{ ID string }
			AuthenticatorSelection struct{ ResidentKey, UserVerification string }
			Challenge              string
		}
	}
	if err = json.Unmarshal(valid.Body.Bytes(), &creation); err != nil {
		t.Fatal(err)
	}
	opts := creation.PublicKey
	if opts.RP.ID != "relay.example.test" || opts.User.ID == "" || opts.Challenge == "" || opts.AuthenticatorSelection.ResidentKey != "required" || opts.AuthenticatorSelection.UserVerification != "required" {
		t.Fatal("incomplete registration policy")
	}
	c := valid.Result().Cookies()[0]
	if c.Name != passkeyCookie || c.Domain != "" || c.Path != "/" || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.MaxAge != 120 || valid.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("incorrect challenge cookie or caching")
	}
	other, otherSession, err := st.CreateAdminSession(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if w := keyPost(h, "register/finish", testPasskeyOrigin, other, otherSession.CSRF, c.Value); w.Code != 401 {
		t.Errorf("changed owner session: %d", w.Code)
	}
	if w := keyPost(h, "register/finish", testPasskeyOrigin, raw, sess.CSRF, c.Value); w.Code != 401 {
		t.Errorf("request reused: %d", w.Code)
	}
	if keys, err := st.Passkeys(testPasskeyOrigin); err != nil || len(keys) > 0 {
		t.Fatal("unverified passkey saved", err)
	}
}

func TestPasskeyLoginRequests(t *testing.T) {
	s := New(openAdminStore(t), nil)
	s.PublicURL = testPasskeyOrigin
	h := s.Handler()
	if w := keyPost(h, "login/begin", "https://relay.example.test", "", "", ""); w.Code != 403 {
		t.Fatal("origin port ignored")
	}
	begin := keyPost(h, "login/begin", testPasskeyOrigin, "", "", "")
	if begin.Code != 200 {
		t.Fatal("could not start passkey sign-in")
	}
	var options struct {
		PublicKey struct {
			UserVerification, Challenge, RPID string
			AllowCredentials                  []any
		}
	}
	if err := json.Unmarshal(begin.Body.Bytes(), &options); err != nil {
		t.Fatal(err)
	}
	pk := options.PublicKey
	if pk.UserVerification != "required" || pk.Challenge == "" || pk.RPID != "relay.example.test" || len(pk.AllowCredentials) != 0 {
		t.Fatal("login must require verification without disclosing credentials")
	}
	token := cookieValue(t, begin, passkeyCookie)
	for _, challenge := range []string{"", token, token} {
		response := keyPost(h, "login/finish", testPasskeyOrigin, "", "", challenge)
		if response.Code != 401 {
			t.Fatalf("incomplete response: %d", response.Code)
		}
		for _, c := range response.Result().Cookies() {
			if c.Name == adminCookie {
				t.Fatal("unexpected session")
			}
		}
	}
	if len(s.passkeys.pending) != 0 {
		t.Fatal("login request not consumed")
	}
	for range 30 {
		keyPost(h, "login/begin", testPasskeyOrigin, "", "", "")
	}
	if w := keyPost(h, "login/begin", testPasskeyOrigin, "", "", ""); w.Code != 429 {
		t.Fatal("sign-in not rate limited")
	}
}

func TestPasskeyRequestExpiryAndBinding(t *testing.T) {
	var p passkeyRequests
	for _, test := range []struct {
		origin, action string
		ttl            time.Duration
		want           bool
	}{
		{testPasskeyOrigin, "login", time.Minute, true},
		{testPasskeyOrigin, "login", -time.Minute, false},
		{testPasskeyOrigin, "register", time.Minute, false},
		{"https://other.test", "login", time.Minute, false},
	} {
		w := httptest.NewRecorder()
		if !p.start(w, passkeyRequest{origin: testPasskeyOrigin, action: "login", data: &webauthn.SessionData{Expires: time.Now().Add(test.ttl)}}) {
			t.Fatal("start failed")
		}
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.AddCookie(w.Result().Cookies()[0])
		if _, ok := p.take(w, r, test.origin, test.action, ""); ok != test.want {
			t.Fatalf("unexpected request result %v", ok)
		}
		if _, ok := p.take(w, r, test.origin, test.action, ""); ok {
			t.Fatal("reused request")
		}
	}
}
