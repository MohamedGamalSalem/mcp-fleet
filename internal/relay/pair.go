package relay

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.startPair(w, r)
	case http.MethodGet:
		s.pollPair(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) startPair(w http.ResponseWriter, r *http.Request) {
	if !s.limit.allow(clientIP(r)) {
		http.Error(w, "too many pairing attempts", http.StatusTooManyRequests)
		return
	}
	var body struct {
		Name           string `json:"name"`
		Code           string `json:"code"`
		CredentialHash string `json:"credential_hash"`
		Hostname       string `json:"hostname"`
		OS             string `json:"os"`
		Arch           string `json:"arch"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	if err := dec.Decode(&body); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	sum, err := base64.StdEncoding.DecodeString(body.CredentialHash)
	if err != nil || len(sum) != 32 || strings.TrimSpace(body.Code) == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := s.Store.CreatePairing(body.Name, body.Code, body.Hostname, body.OS, body.Arch, sum, store.PairingTTL); err != nil {
		s.Log.Info("pairing rejected", "name", body.Name, "error", err)
		if errors.Is(err, store.ErrExists) {
			http.Error(w, "pairing rejected", http.StatusConflict)
			return
		}
		http.Error(w, "pairing rejected", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "pending", "expires_in": int(store.PairingTTL.Seconds())})
}

func (s *Server) pollPair(w http.ResponseWriter, r *http.Request) {
	status, machineID, err := s.Store.PairingStatus(r.URL.Query().Get("code"))
	if err != nil {
		http.Error(w, "pairing rejected", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	out := map[string]string{"status": status}
	if machineID != "" {
		out["machine_id"] = machineID
	}
	_ = json.NewEncoder(w).Encode(out)
}

var pairPage = template.Must(template.New("pair").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Pair a device · mcp-fleet</title>
  <style>
    body { font: 16px/1.4 ui-sans-serif, system-ui, sans-serif; margin: 2rem auto; max-width: 40rem; }
    form { margin: 1rem 0; }
    input, button { font: inherit; padding: 0.3rem 0.5rem; }
    .muted { color: #555; }
  </style>
</head>
<body>
{{if not .LoggedIn}}
  <h1>Sign in</h1>
  <p class="muted">Type a code from <code>fleet-relay oauth code</code>.</p>
  {{if .Error}}<p>{{.Error}}</p>{{end}}
  <form method="post" action="/admin/pair/login" autocomplete="off">
    <input type="password" name="code" required autofocus>
    <button type="submit">Sign in</button>
  </form>
{{else}}
  <h1>Approve a device</h1>
  <p class="muted">The agent prints a one-time code. Pending requests are listed without that code.</p>
  {{if .Error}}<p>{{.Error}}</p>{{end}}
  <ul>
  {{range .Pending}}<li>{{.Name}} · expires {{.Expires}}</li>{{else}}<li>No pending requests.</li>{{end}}
  </ul>
  <form method="post" action="/admin/pair/approve" autocomplete="off">
    <input type="hidden" name="csrf" value="{{.CSRF}}">
    <input type="text" name="code" required aria-label="Pairing code">
    <button type="submit">Approve</button>
  </form>
{{end}}
</body>
</html>`))

type pairView struct {
	LoggedIn bool
	Error    string
	CSRF     string
	Pending  []pairPending
}

type pairPending struct {
	Name    string
	Expires string
}

func (s *Server) handlePairAdmin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	if r.URL.Path == "/admin/pair/login" && r.Method == http.MethodPost {
		s.pairLogin(w, r)
		return
	}
	sess, ok := s.pairSession(r)
	if r.URL.Path == "/admin/pair/approve" && r.Method == http.MethodPost {
		if !ok || !s.pairPostOK(w, r, sess) {
			if ok {
				return
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if err := s.finishPairApproval(r.FormValue("code")); err != nil {
			s.renderPair(w, sess, pairErr(err))
			return
		}
		http.Redirect(w, r, "/admin/pair", http.StatusSeeOther)
		return
	}
	if r.Method != http.MethodGet || (r.URL.Path != "/admin/pair" && r.URL.Path != "/admin/pair/") {
		http.NotFound(w, r)
		return
	}
	if !ok {
		s.renderPair(w, store.AdminSession{}, "")
		return
	}
	s.renderPair(w, sess, "")
}

func (s *Server) pairLogin(w http.ResponseWriter, r *http.Request) {
	if !s.limit.allow(clientIP(r)) {
		http.Error(w, "too many login attempts", http.StatusTooManyRequests)
		return
	}
	if !s.sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := s.Store.ConsumeApproval(r.FormValue("code")); err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		_ = pairPage.Execute(w, pairView{Error: "login rejected"})
		return
	}
	raw, _, err := s.Store.CreateAdminSession(12 * time.Hour)
	if err != nil {
		http.Error(w, "login failed", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: "fleet_admin", Value: raw, Path: "/admin", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: strings.HasPrefix(s.origin(r), "https://"),
		MaxAge: int((12 * time.Hour).Seconds()),
	})
	http.Redirect(w, r, "/admin/pair", http.StatusSeeOther)
}

func (s *Server) pairSession(r *http.Request) (store.AdminSession, bool) {
	c, err := r.Cookie("fleet_admin")
	if err != nil {
		return store.AdminSession{}, false
	}
	sess, err := s.Store.AdminSessionByToken(c.Value)
	if err != nil {
		return store.AdminSession{}, false
	}
	return sess, true
}

func (s *Server) sameOrigin(r *http.Request) bool {
	want := s.origin(r)
	if got := strings.TrimRight(r.Header.Get("Origin"), "/"); got != "" {
		return got == want
	}
	return false
}

func (s *Server) pairPostOK(w http.ResponseWriter, r *http.Request, sess store.AdminSession) bool {
	if !s.sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return false
	}
	got := r.FormValue("csrf")
	if len(got) != len(sess.CSRF) || subtle.ConstantTimeCompare([]byte(got), []byte(sess.CSRF)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	return true
}

func (s *Server) finishPairApproval(code string) error {
	_, err := s.Store.ApprovePairing(code)
	return err
}

func pairErr(err error) string {
	switch {
	case errors.Is(err, store.ErrUnauthorized):
		return "unknown code"
	case errors.Is(err, store.ErrExpired):
		return "code expired"
	case errors.Is(err, store.ErrUsed):
		return "code already used"
	case errors.Is(err, store.ErrExists):
		return "that device is already enrolled"
	default:
		return "request failed"
	}
}

func (s *Server) renderPair(w http.ResponseWriter, sess store.AdminSession, msg string) {
	view := pairView{LoggedIn: sess.ID != "", CSRF: sess.CSRF, Error: msg}
	if view.LoggedIn {
		rows, err := s.Store.ListPendingPairings()
		if err != nil {
			http.Error(w, "request failed", http.StatusInternalServerError)
			return
		}
		for _, row := range rows {
			view.Pending = append(view.Pending, pairPending{Name: row.Name, Expires: row.ExpiresAt.UTC().Format(time.RFC3339)})
		}
	}
	_ = pairPage.Execute(w, view)
}
