package relay

import (
	"crypto/subtle"
	"embed"
	"errors"
	"html/template"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

//go:embed adminui/*
var adminUI embed.FS

const adminCookie = "fleet_admin"

var adminTemplates = template.Must(template.ParseFS(adminUI, "adminui/admin.html"))

func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("Cache-Control", "no-store")

	if r.URL.Path == "/admin/static/admin.css" {
		s.serveAdminCSS(w, r)
		return
	}
	if r.URL.Path == "/admin/login" && r.Method == http.MethodPost {
		s.adminLogin(w, r)
		return
	}

	sess, ok := s.adminSession(r)
	if r.Method == http.MethodPost {
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if !s.adminPostOK(w, r, sess) {
			return
		}
		s.adminAction(w, r, sess)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !ok {
		if r.URL.Path != "/admin" && r.URL.Path != "/admin/" {
			http.Redirect(w, r, "/admin", http.StatusSeeOther)
			return
		}
		s.renderAdmin(w, "login", adminView{})
		return
	}
	switch r.URL.Path {
	case "/admin", "/admin/":
		s.renderDevices(w, sess, "")
	case "/admin/clients":
		s.renderClients(w, sess, "")
	case "/admin/audit":
		s.renderAudit(w, r, sess, "")
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) serveAdminCSS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	f, err := adminUI.Open("adminui/admin.css")
	if err != nil {
		http.Error(w, "missing stylesheet", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		http.Error(w, "missing stylesheet", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	http.ServeContent(w, r, "admin.css", time.Time{}, rs)
}

func (s *Server) adminLogin(w http.ResponseWriter, r *http.Request) {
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
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		s.renderAdmin(w, "login", adminView{Error: "login rejected"})
		return
	}
	raw, _, err := s.Store.CreateAdminSession(12 * time.Hour)
	if err != nil {
		http.Error(w, "login failed", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, s.adminCookie(r, raw))
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

func (s *Server) adminCookie(r *http.Request, raw string) *http.Cookie {
	return &http.Cookie{
		Name:     adminCookie,
		Value:    raw,
		Path:     "/admin",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   strings.HasPrefix(s.origin(r), "https://"),
		MaxAge:   int((12 * time.Hour).Seconds()),
	}
}

func (s *Server) adminSession(r *http.Request) (store.AdminSession, bool) {
	c, err := r.Cookie(adminCookie)
	if err != nil || c.Value == "" {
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
	ref := r.Referer()
	if ref == "" {
		return false
	}
	if i := strings.Index(ref, "://"); i >= 0 {
		rest := ref[i+3:]
		host := rest
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			host = rest[:slash]
		}
		return ref[:i]+"://"+host == want
	}
	return false
}

func (s *Server) adminPostOK(w http.ResponseWriter, r *http.Request, sess store.AdminSession) bool {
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

func (s *Server) adminAction(w http.ResponseWriter, r *http.Request, sess store.AdminSession) {
	fail := func(msg string) {
		switch r.URL.Path {
		case "/admin/clients/revoke", "/admin/grants/revoke":
			s.renderClients(w, sess, msg)
		default:
			s.renderDevices(w, sess, msg)
		}
	}
	switch r.URL.Path {
	case "/admin/logout":
		_ = s.Store.DeleteAdminSession(sess.ID)
		c := s.adminCookie(r, "")
		c.MaxAge = -1
		http.SetCookie(w, c)
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	case "/admin/devices/rename":
		oldName := r.FormValue("name")
		newName := strings.TrimSpace(r.FormValue("new_name"))
		if err := s.Store.RenameMachine(oldName, newName); err != nil {
			fail(adminErr(err))
			return
		}
		s.Hub.Rename(oldName, newName)
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	case "/admin/devices/pause":
		if err := s.Store.SetMachinePaused(r.FormValue("name"), true); err != nil {
			fail(adminErr(err))
			return
		}
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	case "/admin/devices/resume":
		if err := s.Store.SetMachinePaused(r.FormValue("name"), false); err != nil {
			fail(adminErr(err))
			return
		}
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	case "/admin/devices/revoke":
		name := r.FormValue("name")
		if err := s.Store.RevokeMachine(name); err != nil {
			fail(adminErr(err))
			return
		}
		s.Hub.Close(name)
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	case "/admin/clients/revoke":
		if err := s.Store.RevokeOAuthClient(r.FormValue("id")); err != nil {
			fail(adminErr(err))
			return
		}
		http.Redirect(w, r, "/admin/clients", http.StatusSeeOther)
	case "/admin/grants/revoke":
		if err := s.Store.RevokeGrant(r.FormValue("id")); err != nil {
			fail(adminErr(err))
			return
		}
		http.Redirect(w, r, "/admin/clients", http.StatusSeeOther)
	default:
		http.NotFound(w, r)
	}
}

func adminErr(err error) string {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "not found"
	case errors.Is(err, store.ErrExists):
		return "that name is already in use"
	case errors.Is(err, store.ErrBadName):
		return "invalid name"
	default:
		return "request failed"
	}
}

type adminView struct {
	Title         string
	Kind          string
	CSRF          string
	Error         string
	LoggedIn      bool
	Machines      []adminMachine
	Clients       []adminClient
	Grants        []adminGrant
	Events        []adminEvent
	FilterTool    string
	FilterMachine string
}

type adminMachine struct {
	Name     string
	Hostname string
	OS       string
	Arch     string
	Version  string
	LastSeen string
	Online   bool
	Paused   bool
	Revoked  bool
}

type adminClient struct {
	ID        string
	Name      string
	Redirects string
	Revoked   bool
}

type adminGrant struct {
	ID       string
	ClientID string
	Machines string
	Expires  string
	Revoked  bool
}

type adminEvent struct {
	When    string
	Tool    string
	Machine string
	Token   string
	Args    string
	Error   string
	OK      bool
}

func (s *Server) renderDevices(w http.ResponseWriter, sess store.AdminSession, msg string) {
	rows, err := s.Store.ListMachines()
	if err != nil {
		http.Error(w, "request failed", http.StatusInternalServerError)
		return
	}
	view := adminView{Title: "Devices", Kind: "devices", CSRF: sess.CSRF, Error: msg, LoggedIn: true}
	for _, m := range rows {
		seen := ""
		if m.LastSeen != nil {
			seen = m.LastSeen.UTC().Format(time.RFC3339)
		}
		view.Machines = append(view.Machines, adminMachine{
			Name: m.Name, Hostname: m.Hostname, OS: m.OS, Arch: m.Arch,
			Version: m.AgentVersion, LastSeen: seen, Online: s.Hub.Online(m.Name),
			Paused: m.PausedAt != nil, Revoked: m.RevokedAt != nil,
		})
	}
	s.renderAdmin(w, "layout", view)
}

func (s *Server) renderClients(w http.ResponseWriter, sess store.AdminSession, msg string) {
	clients, err := s.Store.ListOAuthClients()
	if err != nil {
		http.Error(w, "request failed", http.StatusInternalServerError)
		return
	}
	grants, err := s.Store.ListGrants()
	if err != nil {
		http.Error(w, "request failed", http.StatusInternalServerError)
		return
	}
	view := adminView{Title: "Clients", Kind: "clients", CSRF: sess.CSRF, Error: msg, LoggedIn: true}
	for _, c := range clients {
		view.Clients = append(view.Clients, adminClient{
			ID: c.ID, Name: c.Name, Redirects: strings.Join(c.Redirects, ", "), Revoked: c.RevokedAt != nil,
		})
	}
	for _, g := range grants {
		exp := ""
		if g.ExpiresAt != nil {
			exp = g.ExpiresAt.UTC().Format(time.RFC3339)
		}
		view.Grants = append(view.Grants, adminGrant{
			ID: g.ID, ClientID: g.ClientID, Machines: strings.Join(g.Machines, ", "),
			Expires: exp, Revoked: g.RevokedAt != nil,
		})
	}
	s.renderAdmin(w, "layout", view)
}

func (s *Server) renderAudit(w http.ResponseWriter, r *http.Request, sess store.AdminSession, msg string) {
	filter := store.AuditFilter{
		Tool:    strings.TrimSpace(r.URL.Query().Get("tool")),
		Machine: strings.TrimSpace(r.URL.Query().Get("machine")),
		Limit:   100,
	}
	rows, err := s.Store.ListAudit(filter)
	if err != nil {
		http.Error(w, "request failed", http.StatusInternalServerError)
		return
	}
	view := adminView{
		Title: "Audit", Kind: "audit", CSRF: sess.CSRF, Error: msg, LoggedIn: true,
		FilterTool: filter.Tool, FilterMachine: filter.Machine,
	}
	for _, ev := range rows {
		view.Events = append(view.Events, adminEvent{
			When: ev.CreatedAt.UTC().Format(time.RFC3339), Tool: ev.Tool, Machine: ev.Machine,
			Token: ev.TokenName, Args: ev.Args, Error: ev.Error, OK: ev.OK,
		})
	}
	s.renderAdmin(w, "layout", view)
}

func (s *Server) renderAdmin(w http.ResponseWriter, name string, view adminView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := adminTemplates.ExecuteTemplate(w, name, view); err != nil {
		s.Log.Error("admin template", "error", err)
	}
}
