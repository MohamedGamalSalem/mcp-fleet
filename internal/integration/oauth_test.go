package integration

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/oauth"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/relay"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestOAuthFlowLoopbackRefreshAndRevoke(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	code, err := st.CreateEnrollment("laptop", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Enroll(code, "laptop", "host", "linux", "amd64"); err != nil {
		t.Fatal(err)
	}
	approval, err := st.CreateApproval(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	static, _, err := st.CreateToken("cursor", []string{"laptop"})
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(relay.New(st, nil).Handler())
	t.Cleanup(srv.Close)
	resource := srv.URL + "/mcp"
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}

	unauth, err := http.Post(srv.URL+"/mcp", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token status %d", unauth.StatusCode)
	}
	www := unauth.Header.Get("WWW-Authenticate")
	if !strings.Contains(www, `resource_metadata=`) || !strings.Contains(www, "/.well-known/oauth-protected-resource/mcp") {
		t.Fatalf("WWW-Authenticate %q", www)
	}

	metaRes, err := http.Get(srv.URL + "/.well-known/oauth-authorization-server")
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.NewDecoder(metaRes.Body).Decode(&meta); err != nil {
		t.Fatal(err)
	}
	metaRes.Body.Close()
	if meta["issuer"] != srv.URL {
		t.Fatalf("issuer %v", meta["issuer"])
	}
	methods, _ := meta["code_challenge_methods_supported"].([]any)
	if len(methods) != 1 || methods[0] != "S256" {
		t.Fatalf("pkce methods %v", methods)
	}

	badReg, err := http.Post(srv.URL+"/register", "application/json", strings.NewReader(`{"redirect_uris":["http://example.com/cb"]}`))
	if err != nil {
		t.Fatal(err)
	}
	badReg.Body.Close()
	if badReg.StatusCode != http.StatusBadRequest {
		t.Fatalf("public http registration status %d", badReg.StatusCode)
	}

	regBody := `{"client_name":"loopback-client","redirect_uris":["http://127.0.0.1:1111/callback"],"token_endpoint_auth_method":"none","grant_types":["authorization_code","refresh_token"],"response_types":["code"]}`
	regRes, err := http.Post(srv.URL+"/register", "application/json", strings.NewReader(regBody))
	if err != nil {
		t.Fatal(err)
	}
	var reg map[string]any
	if err := json.NewDecoder(regRes.Body).Decode(&reg); err != nil {
		t.Fatal(err)
	}
	regRes.Body.Close()
	if regRes.StatusCode != http.StatusCreated {
		t.Fatalf("register %d %v", regRes.StatusCode, reg)
	}
	clientID, _ := reg["client_id"].(string)
	if clientID == "" {
		t.Fatal("missing client_id")
	}
	if _, ok := reg["client_secret"]; ok {
		t.Fatal("public client was given a secret")
	}

	verifier := pkceVerifier(t)
	challenge := oauth.S256Challenge(verifier)
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {"http://127.0.0.1:2222/callback"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {resource},
		"scope":                 {"fleet"},
		"state":                 {"xyz"},
	}
	page, err := http.Get(srv.URL + "/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	html, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("authorize page %d %s", page.StatusCode, html)
	}
	const key = `name="request" value="`
	i := strings.Index(string(html), key)
	if i < 0 {
		t.Fatalf("no pending request in %s", html)
	}
	rest := string(html)[i+len(key):]
	requestID := rest[:strings.Index(rest, `"`)]

	form := url.Values{
		"request": {requestID},
		"code":    {approval},
		"grant":   {"laptop:read", "laptop:git"},
	}
	consent, err := noRedirect.PostForm(srv.URL+"/authorize", form)
	if err != nil {
		t.Fatal(err)
	}
	consent.Body.Close()
	if consent.StatusCode != http.StatusFound {
		t.Fatalf("consent status %d", consent.StatusCode)
	}
	loc, err := url.Parse(consent.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if loc.Hostname() != "127.0.0.1" || loc.Port() != "2222" || loc.Query().Get("state") != "xyz" {
		t.Fatalf("redirect %s", loc)
	}
	if loc.Query().Get("iss") != srv.URL {
		t.Fatalf("iss %s", loc.Query().Get("iss"))
	}
	authCode := loc.Query().Get("code")
	if authCode == "" {
		t.Fatal("missing code")
	}

	tokenForm := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {authCode},
		"redirect_uri":  {"http://127.0.0.1:2222/callback"},
		"client_id":     {clientID},
		"code_verifier": {verifier},
		"resource":      {resource},
	}
	tokRes, err := http.PostForm(srv.URL+"/token", tokenForm)
	if err != nil {
		t.Fatal(err)
	}
	var tok map[string]any
	if err := json.NewDecoder(tokRes.Body).Decode(&tok); err != nil {
		t.Fatal(err)
	}
	tokRes.Body.Close()
	access, _ := tok["access_token"].(string)
	refresh, _ := tok["refresh_token"].(string)
	if access == "" || refresh == "" || tok["token_type"] != "Bearer" {
		t.Fatalf("token response %v", tok)
	}

	session := connectMCP(t, srv.URL, access)
	listed := callOK(t, session, "list_machines", map[string]any{})
	if !strings.Contains(listed, "laptop") {
		t.Fatalf("list %s", listed)
	}
	if _, err := callErr(t, session, "run_command", map[string]any{
		"machine": "laptop", "command": "echo no", "cwd": t.TempDir(),
	}); err == nil || !strings.Contains(err.Error(), "shell") {
		t.Fatalf("shell grant: %v", err)
	}
	session.Close()

	staticSession := connectMCP(t, srv.URL, static)
	if got := callOK(t, staticSession, "list_machines", map[string]any{}); !strings.Contains(got, "laptop") {
		t.Fatalf("static token %s", got)
	}
	staticSession.Close()

	refreshForm := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
		"client_id":     {clientID},
		"resource":      {resource},
	}
	refRes, err := http.PostForm(srv.URL+"/token", refreshForm)
	if err != nil {
		t.Fatal(err)
	}
	var rotated map[string]any
	if err := json.NewDecoder(refRes.Body).Decode(&rotated); err != nil {
		t.Fatal(err)
	}
	refRes.Body.Close()
	access2, _ := rotated["access_token"].(string)
	refresh2, _ := rotated["refresh_token"].(string)
	if access2 == "" || refresh2 == "" || refresh2 == refresh {
		t.Fatalf("rotation %v", rotated)
	}

	reuse, err := http.PostForm(srv.URL+"/token", refreshForm)
	if err != nil {
		t.Fatal(err)
	}
	reuseBody, _ := io.ReadAll(reuse.Body)
	reuse.Body.Close()
	if reuse.StatusCode != http.StatusBadRequest || !strings.Contains(string(reuseBody), "invalid_grant") {
		t.Fatalf("reuse %d %s", reuse.StatusCode, reuseBody)
	}
	if got := bearerStatus(t, srv.URL, access2); got != http.StatusUnauthorized {
		t.Fatalf("reused refresh family status %d", got)
	}

	// A fresh grant can be revoked at the revocation endpoint.
	approval2, err := st.CreateApproval(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	verifier2 := pkceVerifier(t)
	q.Set("code_challenge", oauth.S256Challenge(verifier2))
	page, err = http.Get(srv.URL + "/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	html, _ = io.ReadAll(page.Body)
	page.Body.Close()
	rest = string(html)[strings.Index(string(html), key)+len(key):]
	requestID = rest[:strings.Index(rest, `"`)]
	form.Set("request", requestID)
	form.Set("code", approval2)
	consent, err = noRedirect.PostForm(srv.URL+"/authorize", form)
	if err != nil {
		t.Fatal(err)
	}
	consent.Body.Close()
	loc, _ = url.Parse(consent.Header.Get("Location"))
	tokenForm.Set("code", loc.Query().Get("code"))
	tokenForm.Set("code_verifier", verifier2)
	tokRes, err = http.PostForm(srv.URL+"/token", tokenForm)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(tokRes.Body).Decode(&tok); err != nil {
		t.Fatal(err)
	}
	tokRes.Body.Close()
	revokeForm := url.Values{
		"token":     {tok["refresh_token"].(string)},
		"client_id": {clientID},
	}
	rev, err := http.PostForm(srv.URL+"/revoke", revokeForm)
	if err != nil {
		t.Fatal(err)
	}
	rev.Body.Close()
	if rev.StatusCode != http.StatusOK {
		t.Fatalf("revoke %d", rev.StatusCode)
	}
	if got := bearerStatus(t, srv.URL, tok["access_token"].(string)); got != http.StatusUnauthorized {
		t.Fatalf("revoked access token status %d", got)
	}
}

func bearerStatus(t *testing.T, base, token string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/mcp", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func pkceVerifier(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}
