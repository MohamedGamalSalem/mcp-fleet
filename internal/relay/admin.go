package relay

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

//go:embed adminui/*
var adminUI embed.FS

const adminCookie = "fleet_admin"

const systemStatsStaleAfter = 45 * time.Second

var adminTemplates = template.Must(template.ParseFS(adminUI, "adminui/*.html"))

func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("Cache-Control", "no-store")

	if r.URL.Path == "/admin/static/admin.css" {
		s.serveAdminAsset(w, r, "admin.css", "text/css")
		return
	}
	if r.URL.Path == "/admin/static/copy.js" && (s.quickstart != nil || s.passkeyOrigin() != "") {
		s.serveAdminAsset(w, r, "copy.js", "text/javascript")
		return
	}
	if s.quickstart != nil && r.URL.Path == "/admin/static/workspace.js" {
		s.serveAdminAsset(w, r, "workspace.js", "text/javascript")
		return
	}
	if r.URL.Path == "/admin/static/passkeys.js" && s.passkeyOrigin() != "" {
		s.serveAdminAsset(w, r, "passkeys.js", "text/javascript")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/admin/passkeys/") && r.URL.Path != "/admin/passkeys/remove" {
		s.passkeyAPI(w, r)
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
		if r.URL.Path == "/admin" && r.Header.Get("X-Fleet-Terminal") != "" {
			s.terminalPost(w, r, sess)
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
	if s.terminalAsset(w, r, sess) {
		return
	}
	if s.quickstart != nil && r.URL.Path == "/admin/workspace/status" {
		approved, err := s.Store.ApprovedClients()
		if err != nil {
			http.Error(w, "cannot check app access", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"approved": len(approved), "online": s.Hub.Online("local")})
		return
	}
	switch r.URL.Path {
	case "/admin", "/admin/":
		if r.URL.Query().Get("view") == "terminal" {
			s.renderTerminal(w, r, sess)
			return
		}
		s.renderDevices(w, r, sess, "")
	case "/admin/passkeys":
		s.renderPasskeys(w, r, sess)
	case "/admin/clients":
		s.renderClients(w, sess, "")
	case "/admin/audit":
		s.renderAudit(w, r, sess, "")
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) serveAdminAsset(w http.ResponseWriter, r *http.Request, name, mime string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	f, err := adminUI.Open("adminui/" + name)
	if err != nil {
		http.Error(w, "missing asset", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		http.Error(w, "missing asset", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", mime+"; charset=utf-8")
	http.ServeContent(w, r, name, time.Time{}, rs)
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
		s.renderAdmin(w, "login", adminView{Error: "That code was invalid, expired, or already used. Try a fresh code."})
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
		case "/admin/clients/revoke", "/admin/grants/revoke", "/admin/tokens/revoke":
			s.renderClients(w, sess, msg)
		default:
			s.renderDevices(w, r, sess, msg)
		}
	}
	switch r.URL.Path {
	case "/admin/workspace/open":
		if s.quickstart == nil || s.quickstart.OpenFolder == nil {
			http.NotFound(w, r)
			return
		}
		if err := s.quickstart.OpenFolder(); err != nil {
			fail("Could not open the folder. Copy the folder path below into your file manager.")
			return
		}
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	case "/admin/workspace/stop":
		if s.quickstart == nil || s.quickstart.Stop == nil {
			http.NotFound(w, r)
			return
		}
		s.renderAdmin(w, "stopped", adminView{})
		s.quickstart.Stop()
	case "/admin/passkeys/remove":
		s.removePasskey(w, r, sess)
	case "/admin/logout":
		_ = s.Store.DeleteAdminSession(sess.ID)
		s.closeTerminals(sess.ID, "")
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
		s.closeTerminals("", oldName)
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	case "/admin/devices/pause":
		if err := s.Store.SetMachinePaused(r.FormValue("name"), true); err != nil {
			fail(adminErr(err))
			return
		}
		s.closeTerminals("", r.FormValue("name"))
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
		s.closeTerminals("", name)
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
	case "/admin/tokens/revoke":
		if err := s.Store.RevokeStaticTokenByID(r.PostForm.Get("token_id")); err != nil {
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
	Terminal       terminalView
	Passkeys       bool
	HasPasskey     bool
	Fresh          bool
	AtKeyLimit     bool
	Keys           []passkeyView
	Quickstart     *LocalWorkspace
	ApprovedApps   int
	Title          string
	Kind           string
	CSRF           string
	Error          string
	LoggedIn       bool
	Machines       []adminMachine
	Clients        []adminClient
	Grants         []adminGrant
	Events         []adminEvent
	FilterTool     string
	FilterMachine  string
	Show           string
	MachinesLabel  string
	MachineCount   int
	OnlineCount    int
	OfflineCount   int
	AttentionCount int
	SetupURL       string
	DashboardURL   string
	RefreshedAt    string
	Pending        []pairPending
}

type adminMachine struct {
	TerminalID        string
	Name              string
	Hostname          string
	OS                string
	Arch              string
	Version           string
	Platform          string
	Glyph             string
	LastSeen          string
	LastSeenShort     string
	LastSeenTitle     string
	Online            bool
	Paused            bool
	Revoked           bool
	Attention         bool
	AttentionLabel    string
	AttentionDetail   string
	StatsKnown        bool
	StatsStale        bool
	SampleTime        string
	SampleAge         string
	SampleTimeShort   string
	CPUModel          string
	LogicalCPUs       int
	LogicalCPUsLabel  string
	CPUPercent        string
	CPUPercentValue   int
	CPUPercentKnown   bool
	OSVersion         string
	MemoryUsed        string
	MemoryTotal       string
	MemoryUsedPercent int
	MemoryKnown       bool
	Uptime            string
	Disks             []adminDisk
	LowDisk           bool
	LowDiskName       string
	LowDiskFree       string
	TopDiskFree       string
	TopDiskTotal      string
	TopDiskUsed       int
	TopDiskKnown      bool
}

type adminClient struct {
	Approved  bool
	ID        string
	Name      string
	Redirects string
	Revoked   bool
}

type adminGrant struct {
	ID                  string
	TokenName           string
	DisplayName         string
	Kind                string
	Machines            string
	Scopes              []adminScope
	AllCapabilities     bool
	CapabilitiesUnknown bool
	Expires             string
	LastUsed            string
	Status              string
	Revoked             bool
	OAuth               bool
}

type adminScope struct {
	Machine      string
	Capabilities string
}

type adminDisk struct {
	Name        string
	Free        string
	Total       string
	Warning     string
	FreePercent int
	UsedPercent int
	Known       bool
	Low         bool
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

func (s *Server) renderDevices(w http.ResponseWriter, r *http.Request, sess store.AdminSession, msg string) {
	rows, err := s.Store.ListMachines()
	if err != nil {
		http.Error(w, "request failed", http.StatusInternalServerError)
		return
	}
	show := r.URL.Query().Get("show")
	if s.quickstart != nil || (show != "online" && show != "offline" && show != "attention") {
		show = ""
	}
	now := time.Now()
	view := adminView{
		Title: "Devices", Kind: "devices", CSRF: sess.CSRF, Error: msg, LoggedIn: true,
		Show: show, MachineCount: len(rows), RefreshedAt: adminTimestamp(now),
		SetupURL: s.setupURL(),
	}
	if s.quickstart != nil {
		view.Title = "Local workspace"
		approved, err := s.Store.ApprovedClients()
		view.ApprovedApps = len(approved)
		if err != nil {
			http.Error(w, "cannot check app access", http.StatusInternalServerError)
			return
		}
	}
	private := s.privateTerminal(r)
	for _, m := range rows {
		machine := s.adminMachine(m, now)
		if private && machine.Online && !machine.Paused && !machine.Revoked {
			if a := s.Hub.terminalAgent(m.ID, m.Name); a != nil && a.enabled {
				machine.TerminalID = m.ID
			}
		}
		if machine.Online {
			view.OnlineCount++
		} else {
			view.OfflineCount++
		}
		if machine.Attention {
			view.AttentionCount++
		}
		switch {
		case show == "online" && !machine.Online:
			continue
		case show == "offline" && machine.Online:
			continue
		case show == "attention" && !machine.Attention:
			continue
		}
		view.Machines = append(view.Machines, machine)
	}
	view.MachinesLabel = adminCountLabel(view.MachineCount, "machine")
	s.renderAdmin(w, "layout", view)
}

func (s *Server) renderClients(w http.ResponseWriter, sess store.AdminSession, msg string) {
	clients, err := s.Store.ListOAuthClients()
	if err != nil {
		http.Error(w, "request failed", http.StatusInternalServerError)
		return
	}
	view := adminView{
		Title: "Clients", Kind: "clients", CSRF: sess.CSRF, Error: msg, LoggedIn: true,
		SetupURL: s.setupURL(),
	}
	var approved map[string]bool
	if s.quickstart != nil {
		approved, err = s.Store.ApprovedClients()
		if err != nil {
			http.Error(w, "cannot check app access", http.StatusInternalServerError)
			return
		}
		view.Title = "App access"
	}
	clientNames := make(map[string]string, len(clients))
	for _, c := range clients {
		clientNames[c.ID] = c.Name
		view.Clients = append(view.Clients, adminClient{
			ID: c.ID, Name: c.Name, Redirects: strings.Join(c.Redirects, ", "), Revoked: c.RevokedAt != nil, Approved: approved[c.ID],
		})
	}
	if s.quickstart != nil {
		s.renderAdmin(w, "layout", view)
		return
	}
	tokens, err := s.Store.ListTokens()
	if err != nil {
		http.Error(w, "request failed", http.StatusInternalServerError)
		return
	}
	now := time.Now()
	for _, tok := range tokens {
		exp := ""
		if tok.ExpiresAt != nil {
			exp = adminTimestamp(*tok.ExpiresAt)
		} else {
			exp = "No expiry"
		}
		used := "Never"
		if tok.LastUsed != nil {
			used = adminTimestamp(*tok.LastUsed)
		}
		displayName := tok.Name
		kind := "Static token"
		if tok.ClientID != "" {
			kind = "OAuth"
			displayName = clientNames[tok.ClientID]
			if displayName == "" {
				displayName = "Unknown OAuth client"
			}
		}
		scopes, allCaps, validCaps := adminGrantScopes(tok.Capabilities)
		view.Grants = append(view.Grants, adminGrant{
			ID: tok.ID, TokenName: tok.Name, DisplayName: displayName, Kind: kind,
			Machines: adminMachines(tok.Machines), Scopes: scopes,
			AllCapabilities: allCaps, CapabilitiesUnknown: !validCaps,
			Expires: exp, LastUsed: used, Status: adminGrantStatus(tok, now),
			Revoked: tok.RevokedAt != nil, OAuth: tok.ClientID != "",
		})
	}
	s.renderAdmin(w, "layout", view)
}

func (s *Server) adminMachine(m store.Machine, now time.Time) adminMachine {
	seen := "Never"
	if m.LastSeen != nil {
		seen = adminTimestamp(*m.LastSeen)
	}
	machine := adminMachine{
		Name: m.Name, Hostname: m.Hostname, OS: adminKnown(m.OS), Arch: adminKnown(m.Arch),
		Version: adminKnown(m.AgentVersion), Platform: adminPlatform(m.OS), Glyph: adminGlyph(m.OS),
		LastSeen: seen, LastSeenShort: seen, LastSeenTitle: seen, Online: s.Hub.Online(m.Name),
		Paused: m.PausedAt != nil, Revoked: m.RevokedAt != nil,
		CPUModel: "Not reported", OSVersion: "Not reported", CPUPercent: "Unknown",
		MemoryUsed: "Unknown", MemoryTotal: "Unknown", Uptime: "Unknown",
		SampleTime: "No sample", SampleAge: "Unknown",
	}
	if m.LastSeen != nil {
		age := now.Sub(*m.LastSeen)
		if age < 0 {
			age = 0
		}
		machine.LastSeenShort = formatAdminAge(age)
	}
	stats, sampledAt := s.Hub.SystemStats(m.ID)
	if stats != nil {
		machine.StatsKnown = true
		machine.CPUModel = adminReported(stats.CPUModel)
		machine.LogicalCPUs = stats.LogicalCPUs
		machine.OSVersion = adminReported(stats.OSVersion)
		if stats.CPUPercent != nil {
			percent := *stats.CPUPercent
			machine.CPUPercent = fmt.Sprintf("%.1f%%", percent)
			machine.CPUPercentValue = adminPercentValue(percent)
			machine.CPUPercentKnown = true
		}
		if stats.MemoryTotal > 0 {
			available := stats.MemoryAvailable
			if available > stats.MemoryTotal {
				available = stats.MemoryTotal
			}
			used := stats.MemoryTotal - available
			machine.MemoryKnown = true
			machine.MemoryUsed = formatAdminBytes(used)
			machine.MemoryTotal = formatAdminBytes(stats.MemoryTotal)
			machine.MemoryUsedPercent = adminPercentValue(float64(used) * 100 / float64(stats.MemoryTotal))
		}
		if stats.UptimeSeconds > 0 {
			machine.Uptime = formatAdminUptime(stats.UptimeSeconds)
		}
		if !sampledAt.IsZero() {
			age := now.Sub(sampledAt)
			if age < 0 {
				age = 0
			}
			machine.SampleTime = sampledAt.UTC().Format(time.RFC3339)
			machine.SampleAge = formatAdminAge(age)
			machine.SampleTimeShort = adminTimestamp(sampledAt)
			machine.StatsStale = age > systemStatsStaleAfter
		} else {
			machine.StatsStale = true
		}
		for _, disk := range stats.Disks {
			row := adminDisk{Name: adminReported(strings.TrimSpace(disk.Name))}
			if disk.Total == 0 {
				row.Free = "Unknown"
				row.Total = "Unknown"
			} else {
				free := disk.Free
				if free > disk.Total {
					free = disk.Total
				}
				row.Known = true
				row.Free = formatAdminBytes(free)
				row.Total = formatAdminBytes(disk.Total)
				row.FreePercent = adminPercentValue(float64(free) * 100 / float64(disk.Total))
				row.UsedPercent = 100 - row.FreePercent
				row.Low = float64(free) < float64(disk.Total)*0.15
				if row.Low {
					row.Warning = fmt.Sprintf("Low disk space: %s %s free (%d%%)", row.Name, row.Free, row.FreePercent)
				}
			}
			machine.Disks = append(machine.Disks, row)
		}
		sort.Slice(machine.Disks, func(i, j int) bool {
			return machine.Disks[i].Name < machine.Disks[j].Name
		})
		if len(machine.Disks) > 0 {
			first := machine.Disks[0]
			for _, disk := range machine.Disks {
				if disk.Low {
					first = disk
					machine.LowDisk = true
					machine.LowDiskName, machine.LowDiskFree = disk.Name, disk.Free
					break
				}
			}
			machine.TopDiskFree, machine.TopDiskTotal = first.Free, first.Total
			machine.TopDiskUsed, machine.TopDiskKnown = first.UsedPercent, first.Known
		}
		machine.LogicalCPUsLabel = adminCountLabel(machine.LogicalCPUs, "logical CPU")
	}
	metricsExpected := s.quickstart == nil || s.quickstart.ReportSystem
	machine.Attention = machine.Revoked || machine.Paused || !machine.Online ||
		machine.StatsStale || machine.LowDisk || (metricsExpected && !machine.StatsKnown)
	machine.AttentionLabel, machine.AttentionDetail = adminAttention(machine)
	return machine
}

func adminAttention(m adminMachine) (label, detail string) {
	switch {
	case m.Revoked:
		return "Revoked", "This device was revoked. Pair it again to restore access."
	case m.Paused:
		return "Paused", "Metrics are hidden while this device is paused."
	case !m.Online:
		return "Disconnected", "The agent is offline. Current system data is unavailable."
	case !m.StatsKnown:
		return "Metrics not reported", "This agent may be older or not opted in. Other fleet tools remain available."
	case m.StatsStale:
		return "Reporting delayed", "System reporting is stale."
	case m.LowDisk:
		return "Low disk space", m.LowDiskName + " has " + m.LowDiskFree + " free."
	default:
		return "Healthy", "Agent connected and system reporting is current."
	}
}

func (s *Server) setupURL() string {
	base := strings.TrimRight(strings.TrimSpace(s.PublicURL), "/")
	if base == "" {
		return ""
	}
	return base + "/mcp"
}

func adminKnown(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "Unknown"
	}
	return value
}

func adminCountLabel(count int, noun string) string {
	if count != 1 {
		return noun + "s"
	}
	return noun
}

func adminPlatform(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "darwin", "macos", "mac", "osx":
		return "macOS"
	case "windows", "win32":
		return "Windows"
	case "linux":
		return "Linux"
	default:
		return adminKnown(name)
	}
}

func adminGlyph(name string) string {
	switch adminPlatform(name) {
	case "macOS":
		return "mac"
	case "Windows":
		return "windows"
	case "Linux":
		return "linux"
	default:
		return "device"
	}
}

func adminTimestamp(value time.Time) string {
	return value.UTC().Format("2006-01-02 15:04 UTC")
}

func adminReported(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "Not reported"
	}
	return value
}

func adminPercentValue(percent float64) int {
	switch {
	case percent <= 0:
		return 0
	case percent >= 100:
		return 100
	default:
		return int(percent + 0.5)
	}
}

func formatAdminBytes(value uint64) string {
	const unit = uint64(1024)
	if value < unit {
		return fmt.Sprintf("%d B", value)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	scaled := float64(value)
	index := -1
	for scaled >= float64(unit) && index < len(units)-1 {
		scaled /= float64(unit)
		index++
	}
	return fmt.Sprintf("%.1f %s", scaled, units[index])
}

func formatAdminUptime(seconds uint64) string {
	days := seconds / (24 * 60 * 60)
	seconds %= 24 * 60 * 60
	hours := seconds / (60 * 60)
	seconds %= 60 * 60
	minutes := seconds / 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("%dm", minutes)
	default:
		return fmt.Sprintf("%ds", seconds)
	}
}

func formatAdminAge(age time.Duration) string {
	if age < 5*time.Second {
		return "just now"
	}
	if age < time.Minute {
		return fmt.Sprintf("%ds ago", int(age/time.Second))
	}
	if age < time.Hour {
		return fmt.Sprintf("%dm ago", int(age/time.Minute))
	}
	if age < 24*time.Hour {
		return fmt.Sprintf("%dh ago", int(age/time.Hour))
	}
	return fmt.Sprintf("%dd ago", int(age/(24*time.Hour)))
}

func adminGrantScopes(raw string) (scopes []adminScope, all, valid bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, true, true
	}
	var grants map[string][]string
	if err := json.Unmarshal([]byte(raw), &grants); err != nil {
		return nil, false, false
	}
	names := make([]string, 0, len(grants))
	for name := range grants {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		caps := append([]string(nil), grants[name]...)
		sort.Strings(caps)
		if len(caps) == 0 {
			caps = []string{"All capabilities"}
		}
		scopes = append(scopes, adminScope{
			Machine:      adminScopeMachine(name),
			Capabilities: strings.Join(caps, ", "),
		})
	}
	return scopes, false, true
}

func adminScopeMachine(name string) string {
	if name == "*" {
		return "All current and future machines"
	}
	if strings.TrimSpace(name) == "" {
		return "Unknown machine"
	}
	return name
}

func adminMachines(machines []string) string {
	if len(machines) == 0 {
		return "None"
	}
	for _, name := range machines {
		if name == "*" {
			return "All current and future machines"
		}
	}
	return strings.Join(machines, ", ")
}

func adminGrantStatus(tok store.Token, now time.Time) string {
	if tok.RevokedAt != nil {
		return "Revoked"
	}
	if tok.ExpiresAt != nil && now.After(*tok.ExpiresAt) {
		if tok.ClientID != "" {
			return "Access expired"
		}
		return "Expired"
	}
	return "Active"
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
	view.Quickstart = s.quickstart
	if origin := s.passkeyOrigin(); origin != "" {
		view.Passkeys = true
		if name == "login" || view.Kind == "devices" || (view.Kind == "pair" && !view.LoggedIn) {
			view.HasPasskey, _ = s.Store.HasPasskey(origin)
		}
		if view.Kind == "pair" && !view.LoggedIn && view.HasPasskey {
			name = "login"
		}
	}
	if (s.quickstart != nil && view.LoggedIn && view.Kind == "devices") ||
		(view.Passkeys && (name == "login" || view.Kind == "passkeys")) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if (name == "login" || (view.Kind == "pair" && !view.LoggedIn)) && view.Error != "" {
		w.WriteHeader(http.StatusUnauthorized)
	}
	if err := adminTemplates.ExecuteTemplate(w, name, view); err != nil {
		s.Log.Error("admin template", "error", err)
	}
}
