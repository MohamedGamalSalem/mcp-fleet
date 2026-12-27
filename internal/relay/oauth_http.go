package relay

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
	fleetoauth "github.com/MohamedGamalSalem/mcp-fleet/internal/oauth"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func (s *Server) origin(r *http.Request) string {
	if s.PublicURL != "" {
		return strings.TrimRight(s.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if loopbackPeer(r) {
		if p := forwarded(r, "X-Forwarded-Proto"); p == "https" || p == "http" {
			scheme = p
		}
		if h := forwarded(r, "X-Forwarded-Host"); h != "" {
			host = h
		}
	}
	return scheme + "://" + host
}

func (s *Server) resource(r *http.Request) string {
	return s.origin(r) + "/mcp"
}

func forwarded(r *http.Request, name string) string {
	v := r.Header.Get(name)
	if v == "" {
		return ""
	}
	return strings.TrimSpace(strings.Split(v, ",")[0])
}

func loopbackPeer(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) allowOAuth(w http.ResponseWriter, r *http.Request) bool {
	if s.oauthLimit.allow(clientIP(r)) {
		return true
	}
	w.Header().Set("Retry-After", "60")
	http.Error(w, "too many requests", http.StatusTooManyRequests)
	return false
}

func (s *Server) handleProtectedResource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	meta := oauthex.ProtectedResourceMetadata{
		Resource:               s.resource(r),
		AuthorizationServers:   []string{s.origin(r)},
		ScopesSupported:        []string{fleetoauth.Scope},
		BearerMethodsSupported: []string{"header"},
		ResourceName:           "mcp-fleet",
	}
	writeJSON(w, http.StatusOK, meta)
}

func (s *Server) handleAuthServerMeta(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	base := s.origin(r)
	authorize := base + "/authorize"
	if s.quickstart != nil {
		// Keep the owner cookie restricted to /admin. Only the local
		// read-only flow can reuse an existing dashboard session.
		authorize = base + "/admin/connect"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         base,
		"authorization_endpoint":                         authorize,
		"token_endpoint":                                 base + "/token",
		"registration_endpoint":                          base + "/register",
		"revocation_endpoint":                            base + "/revoke",
		"scopes_supported":                               []string{fleetoauth.Scope},
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported":          []string{"none", "client_secret_basic", "client_secret_post"},
		"code_challenge_methods_supported":               []string{"S256"},
		"authorization_response_iss_parameter_supported": true,
	})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowOAuth(w, r) {
		return
	}
	var body struct {
		ClientName              string   `json:"client_name"`
		RedirectURIs            []string `json:"redirect_uris"`
		GrantTypes              []string `json:"grant_types"`
		ResponseTypes           []string `json:"response_types"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	if err := dec.Decode(&body); err != nil {
		oauthErr(w, http.StatusBadRequest, "invalid_client_metadata", "request body is not JSON")
		return
	}
	if len(body.RedirectURIs) == 0 || len(body.RedirectURIs) > 16 {
		oauthErr(w, http.StatusBadRequest, "invalid_redirect_uri", "one to sixteen redirect URIs are required")
		return
	}
	for _, uri := range body.RedirectURIs {
		if err := fleetoauth.ValidateRedirect(uri); err != nil {
			oauthErr(w, http.StatusBadRequest, "invalid_redirect_uri", err.Error())
			return
		}
	}
	for _, g := range body.GrantTypes {
		if g != "authorization_code" && g != "refresh_token" {
			oauthErr(w, http.StatusBadRequest, "invalid_client_metadata", "unsupported grant type")
			return
		}
	}
	for _, rt := range body.ResponseTypes {
		if rt != "code" {
			oauthErr(w, http.StatusBadRequest, "invalid_client_metadata", "only response type code is supported")
			return
		}
	}
	method := body.TokenEndpointAuthMethod
	if method == "" {
		method = "none"
	}
	var secretHash []byte
	var secret string
	switch method {
	case "none":
	case "client_secret_basic", "client_secret_post":
		raw, sum, err := auth.NewSecret("fcs_")
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		secret, secretHash = raw, sum
	default:
		oauthErr(w, http.StatusBadRequest, "invalid_client_metadata", "unsupported token endpoint auth method")
		return
	}
	name := strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, strings.TrimSpace(body.ClientName))
	client, err := s.Store.CreateOAuthClient(name, body.RedirectURIs, secretHash)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	resp := map[string]any{
		"client_id":                  client.ID,
		"client_name":                client.Name,
		"redirect_uris":              client.Redirects,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": method,
		"client_id_issued_at":        client.CreatedAt.Unix(),
	}
	if secret != "" {
		resp["client_secret"] = secret
		resp["client_secret_expires_at"] = 0
	}
	s.Log.Info("oauth client registered", "client", client.ID)
	writeJSON(w, http.StatusCreated, resp)
}

func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	if !s.allowOAuth(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.showAuthorize(w, r)
	case http.MethodPost:
		s.finishAuthorize(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) showAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	client, err := s.Store.GetOAuthClient(q.Get("client_id"))
	if err != nil || client.RevokedAt != nil {
		http.Error(w, "unknown client", http.StatusBadRequest)
		return
	}
	redirect := q.Get("redirect_uri")
	if !fleetoauth.RedirectMatches(client.Redirects, redirect) {
		http.Error(w, "redirect URI is not registered", http.StatusBadRequest)
		return
	}
	if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || !fleetoauth.ValidChallenge(q.Get("code_challenge")) {
		s.redirectOAuthError(w, r, redirect, q.Get("state"), "invalid_request")
		return
	}
	resource := q.Get("resource")
	if !oauthex.MatchesResource([]string{s.resource(r)}, resource) && !oauthex.MatchesResource([]string{resource}, s.resource(r)) {
		s.redirectOAuthError(w, r, redirect, q.Get("state"), "invalid_target")
		return
	}
	if !scopeOK(q.Get("scope")) {
		s.redirectOAuthError(w, r, redirect, q.Get("state"), "invalid_scope")
		return
	}
	pending := store.PendingAuth{
		ID:          store.NewID("pnd_"),
		ClientID:    client.ID,
		RedirectURI: redirect,
		Challenge:   q.Get("code_challenge"),
		Resource:    s.resource(r),
		Scope:       fleetoauth.Scope,
		State:       q.Get("state"),
	}
	if err := s.Store.SavePending(pending, fleetoauth.PendingTTL); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	names, err := s.consentMachines()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.renderConsent(w, r, consentData{
		ClientName: client.Name, RedirectURI: pending.RedirectURI,
		RequestID: pending.ID,
		Machines:  names,
		Caps:      fleetoauth.KnownCaps,
	})
}

func (s *Server) finishAuthorize(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	signedIn := s.quickstart != nil && r.URL.Path == "/admin/connect"
	if signedIn {
		sess, ok := s.adminSession(r)
		if !ok {
			http.Error(w, "Your session expired. Sign in again and restart the connection.", http.StatusUnauthorized)
			return
		}
		if !s.adminPostOK(w, r, sess) {
			return
		}
	} else if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	pending, err := s.Store.GetPending(r.PostForm.Get("request"))
	if err != nil {
		http.Error(w, "this approval request expired", http.StatusBadRequest)
		return
	}
	client, err := s.Store.GetOAuthClient(pending.ClientID)
	if err != nil || client.RevokedAt != nil {
		http.Error(w, "unknown client", http.StatusBadRequest)
		return
	}
	if r.PostForm.Get("deny") == "yes" {
		if err := s.Store.DeletePending(pending.ID); err != nil {
			http.Error(w, "this approval request expired", http.StatusBadRequest)
			return
		}
		s.redirectOAuthError(w, r, pending.RedirectURI, pending.State, "access_denied")
		return
	}
	names, err := s.consentMachines()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// This is a selection preview. The user still reviews the permissions
	// and submits a one-time approval code in a separate form.
	if name := r.PostForm.Get("read_only"); name != "" && s.quickstart == nil {
		if !slices.Contains(names, name) {
			http.Error(w, "unknown machine", http.StatusBadRequest)
			return
		}
		s.renderConsent(w, r, consentData{
			ClientName: client.Name, RedirectURI: pending.RedirectURI, RequestID: pending.ID, Machines: names, Caps: fleetoauth.KnownCaps,
			Selected: map[string][]string{name: {CapRead}},
		})
		return
	}
	grants := map[string][]string{}
	var invalidGrant bool
	for _, item := range r.PostForm["grant"] {
		machine, caps, err := fleetoauth.ParseGrantSpec(strings.ReplaceAll(item, ":", "="))
		if err != nil || (machine != "*" && !slices.Contains(names, machine)) ||
			(s.quickstart != nil && (machine == "*" || len(caps) != 1 || caps[0] != CapRead)) {
			invalidGrant = true
			continue
		}
		grants[machine] = append(grants[machine], caps...)
	}
	var message string
	switch {
	case invalidGrant:
		message = "choose a known machine and capability from the list"
	case len(grants) == 0:
		message = "select at least one capability"
	case !signedIn && s.Store.ConsumeApproval(r.PostForm.Get("code")) != nil:
		message = "approval code was not accepted. Your machine and capability selections are preserved. Enter a current one-time approval code and retry."
	}
	if message != "" {
		s.renderConsent(w, r, consentData{
			ClientName: client.Name, RedirectURI: pending.RedirectURI, RequestID: pending.ID, Machines: names, Caps: fleetoauth.KnownCaps,
			Selected: grants, Error: message,
		})
		return
	}
	var machines []string
	for name := range grants {
		machines = append(machines, name)
	}
	capsJSON, err := fleetoauth.GrantsJSON(grants)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// Claim the pending request once, including simultaneous clicks.
	if err := s.Store.DeletePending(pending.ID); err != nil {
		http.Error(w, "this approval request expired", http.StatusBadRequest)
		return
	}
	raw, err := s.Store.CreateAuthCode(pending.ClientID, pending.RedirectURI, pending.Challenge, pending.Resource, pending.Scope, capsJSON, machines, fleetoauth.CodeTTL)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.redirectCode(w, r, pending.RedirectURI, pending.State, raw)
}

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowOAuth(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if err := r.ParseForm(); err != nil {
		oauthErr(w, http.StatusBadRequest, "invalid_request", "form body is required")
		return
	}
	clientID, secret := clientCredentials(r)
	client, err := s.Store.GetOAuthClient(clientID)
	if err != nil || client.RevokedAt != nil || !clientSecretOK(client, secret) {
		oauthErr(w, http.StatusUnauthorized, "invalid_client", "client authentication failed")
		return
	}
	resource := r.FormValue("resource")
	if !oauthex.MatchesResource([]string{s.resource(r)}, resource) && !oauthex.MatchesResource([]string{resource}, s.resource(r)) {
		oauthErr(w, http.StatusBadRequest, "invalid_target", "resource does not match this relay")
		return
	}
	switch r.FormValue("grant_type") {
	case "authorization_code":
		s.tokenFromCode(w, r, client, s.resource(r))
	case "refresh_token":
		s.tokenFromRefresh(w, r, client, s.resource(r))
	default:
		oauthErr(w, http.StatusBadRequest, "unsupported_grant_type", "use authorization_code or refresh_token")
	}
}

func (s *Server) tokenFromCode(w http.ResponseWriter, r *http.Request, client store.OAuthClient, resource string) {
	redirect := r.FormValue("redirect_uri")
	if !fleetoauth.RedirectMatches(client.Redirects, redirect) {
		oauthErr(w, http.StatusBadRequest, "invalid_grant", "redirect URI does not match")
		return
	}
	machines, scope, caps, err := s.Store.ConsumeAuthCode(r.FormValue("code"), client.ID, redirect, r.FormValue("code_verifier"), resource)
	if err != nil {
		oauthErr(w, http.StatusBadRequest, "invalid_grant", "authorization code was not accepted")
		return
	}
	issued, err := s.Store.IssueGrant(client.ID, machines, resource, scope, caps, "", fleetoauth.AccessTTL, fleetoauth.RefreshTTL)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeToken(w, issued, scope)
}

func (s *Server) tokenFromRefresh(w http.ResponseWriter, r *http.Request, client store.OAuthClient, resource string) {
	issued, err := s.Store.RotateGrant(r.FormValue("refresh_token"), client.ID, resource, fleetoauth.AccessTTL, fleetoauth.RefreshTTL)
	if errors.Is(err, store.ErrReused) {
		s.Log.Info("oauth refresh reuse", "client", client.ID)
		oauthErr(w, http.StatusBadRequest, "invalid_grant", "refresh token was already used")
		return
	}
	if err != nil {
		oauthErr(w, http.StatusBadRequest, "invalid_grant", "refresh token was not accepted")
		return
	}
	writeToken(w, issued, fleetoauth.Scope)
}

func (s *Server) handleRevoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowOAuth(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if err := r.ParseForm(); err != nil {
		oauthErr(w, http.StatusBadRequest, "invalid_request", "form body is required")
		return
	}
	clientID, secret := clientCredentials(r)
	if clientID != "" {
		client, err := s.Store.GetOAuthClient(clientID)
		if err != nil || client.RevokedAt != nil || !clientSecretOK(client, secret) {
			oauthErr(w, http.StatusUnauthorized, "invalid_client", "client authentication failed")
			return
		}
	}
	if err := s.Store.RevokeRawOAuthToken(r.FormValue("token")); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func clientCredentials(r *http.Request) (id, secret string) {
	if user, pass, ok := r.BasicAuth(); ok {
		return user, pass
	}
	return r.FormValue("client_id"), r.FormValue("client_secret")
}

func clientSecretOK(c store.OAuthClient, secret string) bool {
	if len(c.SecretHash) == 0 {
		return secret == ""
	}
	return secret != "" && auth.SecretEqual(auth.HashSecret(secret), c.SecretHash)
}

func scopeOK(scope string) bool {
	if strings.TrimSpace(scope) == "" {
		return true
	}
	for _, part := range strings.Fields(scope) {
		if part == fleetoauth.Scope {
			return true
		}
	}
	return false
}

func (s *Server) redirectCode(w http.ResponseWriter, r *http.Request, redirect, state, code string) {
	u, err := url.Parse(redirect)
	if err != nil {
		http.Error(w, "bad redirect", http.StatusBadRequest)
		return
	}
	q := u.Query()
	q.Set("code", code)
	if state != "" {
		q.Set("state", state)
	}
	q.Set("iss", s.origin(r))
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (s *Server) redirectOAuthError(w http.ResponseWriter, r *http.Request, redirect, state, code string) {
	u, err := url.Parse(redirect)
	if err != nil {
		http.Error(w, code, http.StatusBadRequest)
		return
	}
	q := u.Query()
	q.Set("error", code)
	if state != "" {
		q.Set("state", state)
	}
	q.Set("iss", s.origin(r))
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func writeToken(w http.ResponseWriter, issued store.IssuedGrant, scope string) {
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  issued.Access,
		"token_type":    "Bearer",
		"expires_in":    issued.ExpiresIn,
		"refresh_token": issued.Refresh,
		"scope":         scope,
	})
}

func oauthErr(w http.ResponseWriter, status int, code, desc string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) consentMachines() ([]string, error) {
	machines, err := s.Store.ListMachines()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, m := range machines {
		if m.RevokedAt == nil {
			names = append(names, m.Name)
		}
	}
	return names, nil
}

type consentData struct {
	Quickstart   bool
	ReportSystem bool
	RedirectURI  string
	CSRF         string
	Folder       string
	ClientName   string
	RequestID    string
	Machines     []string
	Caps         []string
	Selected     map[string][]string // nil on GET, possibly empty on POST
	Error        string
}

func (d consentData) Checked(machine, capability string) bool {
	if d.Selected == nil {
		return len(d.Machines) == 1 && machine == d.Machines[0] && machine != "*" && fleetoauth.DefaultCheckedCap(capability)
	}
	return slices.Contains(d.Selected[machine], capability)
}

func (s *Server) renderConsent(w http.ResponseWriter, r *http.Request, data consentData) {
	if s.quickstart != nil {
		data.Quickstart = true
		data.ReportSystem = s.quickstart.ReportSystem
		data.Caps = []string{CapRead}
		if r.URL.Path == "/admin/connect" {
			if sess, ok := s.adminSession(r); ok {
				data.CSRF = sess.CSRF
				data.Folder = s.quickstart.Root
			}
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if data.CSRF != "" {
		// Browsers send an Origin for the same-site approval POST.
		w.Header().Set("Referrer-Policy", "same-origin")
	}
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	if data.Error != "" && data.RequestID != "" {
		w.WriteHeader(http.StatusBadRequest)
	}
	if err := adminTemplates.ExecuteTemplate(w, "consent", data); err != nil {
		s.Log.Error("render consent", "error", err)
	}
}
