package relay

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

const (
	passkeyCookie      = "__Host-fleet_challenge"
	passkeyLifetime    = 2 * time.Minute
	maxPendingPasskeys = 512
)

// A single pinned origin is required. Never derive an RP from a Host header,
// an agent, a forwarded host, or a browser-supplied value.
func (s *Server) passkeyOrigin() string {
	if s.quickstart != nil || s.PublicURL == "" {
		return ""
	}
	origin := strings.TrimRight(s.PublicURL, "/")
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || net.ParseIP(u.Hostname()) != nil ||
		origin != "https://"+u.Host || protocol.ValidateRPID(u.Hostname()) != nil {
		return ""
	}
	return origin
}

func passkeyProvider(origin string) (*webauthn.WebAuthn, error) {
	u, err := url.Parse(origin)
	if err != nil {
		return nil, err
	}
	timeout := webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyLifetime}
	return webauthn.New(&webauthn.Config{
		RPID: u.Hostname(), RPDisplayName: "MCP Fleet", RPOrigins: []string{origin},
		AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired},
		AttestationPreference:  protocol.PreferNoAttestation,
		Timeouts:               webauthn.TimeoutsConfig{Login: timeout, Registration: timeout},
	})
}

type passkeyOwner struct {
	handle      []byte
	credentials webauthn.Credentials
}

func (u passkeyOwner) WebAuthnID() []byte                         { return u.handle }
func (u passkeyOwner) WebAuthnName() string                       { return "Fleet owner" }
func (u passkeyOwner) WebAuthnDisplayName() string                { return "Fleet owner" }
func (u passkeyOwner) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

// The browser only holds an opaque, Secure, host-only transaction cookie.
// Restarts cancel unfinished requests, never saved passkeys.
type passkeyRequest struct {
	origin, action, sessionID, name string
	data                            *webauthn.SessionData
	terminal                        *terminalChallenge
}
type passkeyRequests struct {
	mu      sync.Mutex
	pending map[string]passkeyRequest
	limit   ipLimit
}

func (p *passkeyRequests) start(w http.ResponseWriter, req passkeyRequest) bool {
	raw, hash, err := auth.NewSecret("pk_")
	if err != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending == nil {
		p.pending = make(map[string]passkeyRequest)
	}
	now := time.Now()
	for id, r := range p.pending {
		if !r.data.Expires.After(now) {
			delete(p.pending, id)
		}
	}
	if len(p.pending) >= maxPendingPasskeys {
		return false
	}
	p.pending[string(hash)] = req
	http.SetCookie(w, &http.Cookie{Name: passkeyCookie, Value: raw, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(passkeyLifetime.Seconds())})
	return true
}

func (p *passkeyRequests) take(w http.ResponseWriter, r *http.Request, origin, action, sessionID string) (passkeyRequest, bool) {
	c, err := r.Cookie(passkeyCookie)
	if err != nil {
		return passkeyRequest{}, false
	}
	http.SetCookie(w, &http.Cookie{Name: passkeyCookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	key := string(auth.HashSecret(c.Value))
	p.mu.Lock()
	defer p.mu.Unlock()
	req, ok := p.pending[key]
	delete(p.pending, key)
	if !ok || req.origin != origin || req.action != action || req.sessionID != sessionID || !req.data.Expires.After(time.Now()) {
		return passkeyRequest{}, false
	}
	return req, true
}

func (s *Server) passkeyAPI(w http.ResponseWriter, r *http.Request) {
	origin := s.passkeyOrigin()
	if origin == "" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	action, step, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/admin/passkeys/"), "/")
	if (action != "login" && action != "register") || (step != "begin" && step != "finish") {
		http.NotFound(w, r)
		return
	}
	content, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if content != "application/json" || r.Header.Get("Origin") != origin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if !s.passkeys.limit.allow(clientIP(r)) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "try again later", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	sessionID := ""
	if action == "register" {
		sess, ok := s.adminSession(r)
		if !ok || !sess.Fresh() || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Fleet-CSRF")), []byte(sess.CSRF)) != 1 {
			http.Error(w, "sign in again", http.StatusForbidden)
			return
		}
		sessionID = sess.ID
	}
	provider, err := passkeyProvider(origin)
	if err != nil {
		http.Error(w, "passkeys unavailable", http.StatusServiceUnavailable)
		return
	}
	if step == "begin" {
		s.beginPasskey(w, r, provider, passkeyRequest{origin: origin, action: action, sessionID: sessionID})
		return
	}
	req, ok := s.passkeys.take(w, r, origin, action, sessionID)
	if !ok {
		http.Error(w, "request expired", http.StatusUnauthorized)
		return
	}
	if action == "register" {
		user := passkeyOwner{handle: req.data.UserID}
		cred, err := provider.FinishRegistration(user, *req.data, r)
		if err != nil || !cred.Flags.UserVerified || !cred.Flags.UserPresent {
			http.Error(w, "registration rejected", http.StatusBadRequest)
			return
		}
		data, err := json.Marshal(cred)
		if err != nil {
			http.Error(w, "could not save passkey", http.StatusInternalServerError)
			return
		}
		err = s.Store.AddPasskey(origin, sessionID, store.Passkey{Name: req.name, Handle: user.handle, CredentialID: cred.ID, Data: data})
		if err != nil {
			http.Error(w, "could not add passkey", http.StatusConflict)
			return
		}
	} else {
		raw, err := s.finishPasskeyLogin(r, provider, req)
		if err != nil {
			http.Error(w, "sign-in rejected", http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, s.adminCookie(r, raw))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) beginPasskey(w http.ResponseWriter, r *http.Request, provider *webauthn.WebAuthn, req passkeyRequest) {
	var options any
	var err error
	if req.action == "register" {
		var in struct {
			Name string `json:"name"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || !store.ValidPasskeyName(in.Name) {
			http.Error(w, "give your passkey a name", http.StatusBadRequest)
			return
		}
		req.name = strings.TrimSpace(in.Name)
		keys, e := s.Store.Passkeys(req.origin)
		if e != nil {
			http.Error(w, "could not load passkeys", http.StatusInternalServerError)
			return
		}
		if len(keys) >= store.MaxPasskeys {
			http.Error(w, "too many passkeys", http.StatusConflict)
			return
		}
		user := passkeyOwner{handle: make([]byte, 32)}
		if len(keys) == 0 {
			if _, err = rand.Read(user.handle); err != nil {
				http.Error(w, "cannot start registration", http.StatusInternalServerError)
				return
			}
		} else {
			user.handle = keys[0].Handle
		}
		for _, k := range keys {
			var cred webauthn.Credential
			if json.Unmarshal(k.Data, &cred) != nil {
				http.Error(w, "could not load passkeys", http.StatusInternalServerError)
				return
			}
			user.credentials = append(user.credentials, cred)
		}
		options, req.data, err = provider.BeginRegistration(user, webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired), webauthn.WithExclusions(user.credentials.CredentialDescriptors()))
	} else {
		// Discoverable login works with synced passkeys and phones. Do not send
		// a list of the owner's credential IDs to unauthenticated browsers.
		options, req.data, err = provider.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	}
	if err != nil || !s.passkeys.start(w, req) {
		http.Error(w, "please retry later", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, options)
}

func (s *Server) finishPasskeyLogin(r *http.Request, provider *webauthn.WebAuthn, req passkeyRequest) (string, error) {
	var matched store.Passkey
	lookup := func(id, handle []byte) (webauthn.User, error) {
		keys, err := s.Store.Passkeys(req.origin)
		if err != nil {
			return nil, err
		}
		for _, k := range keys {
			if !bytes.Equal(k.CredentialID, id) || !bytes.Equal(k.Handle, handle) {
				continue
			}
			var credential webauthn.Credential
			if err = json.Unmarshal(k.Data, &credential); err != nil {
				return nil, err
			}
			matched = k
			return passkeyOwner{handle: k.Handle, credentials: webauthn.Credentials{credential}}, nil
		}
		return nil, store.ErrUnauthorized
	}
	_, cred, err := provider.FinishPasskeyLogin(lookup, *req.data, r)
	if err != nil || !cred.Flags.UserVerified || !cred.Flags.UserPresent || cred.Authenticator.CloneWarning {
		return "", store.ErrUnauthorized
	}
	updated, err := json.Marshal(cred)
	if err != nil {
		return "", err
	}
	if req.action == "terminal" {
		return "", s.Store.StepUpPasskey(req.origin, req.sessionID, matched, updated)
	}
	return s.Store.PasskeySession(req.origin, matched, updated)
}

type passkeyView struct{ ID, Name, Created, LastUsed string }

func (s *Server) renderPasskeys(w http.ResponseWriter, r *http.Request, sess store.AdminSession) {
	origin := s.passkeyOrigin()
	if origin == "" {
		http.NotFound(w, r)
		return
	}
	keys, err := s.Store.Passkeys(origin)
	if err != nil {
		http.Error(w, "could not load passkeys", http.StatusInternalServerError)
		return
	}
	view := adminView{
		Title: "Passkeys", Kind: "passkeys", CSRF: sess.CSRF, LoggedIn: true,
		Fresh: sess.Fresh(), AtKeyLimit: len(keys) >= store.MaxPasskeys,
		DashboardURL: origin + "/admin",
	}
	for _, k := range keys {
		last := "Not used yet"
		if !k.LastUsed.IsZero() {
			last = adminTimestamp(k.LastUsed)
		}
		view.Keys = append(view.Keys, passkeyView{ID: k.ID, Name: k.Name, Created: adminTimestamp(k.CreatedAt), LastUsed: last})
	}
	s.renderAdmin(w, "layout", view)
}

func (s *Server) removePasskey(w http.ResponseWriter, r *http.Request, sess store.AdminSession) {
	origin := s.passkeyOrigin()
	if origin == "" {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("Origin") != origin || !sess.Fresh() {
		http.Error(w, "sign in again", http.StatusForbidden)
		return
	}
	err := s.Store.RemovePasskey(origin, sess.ID, r.PostForm.Get("id"))
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "could not remove passkey", http.StatusConflict)
		return
	}
	s.closeTerminals("", "")
	c := s.adminCookie(r, "")
	c.MaxAge = -1
	http.SetCookie(w, c)
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}
