package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/modelcontextprotocol/go-sdk/oauthex"

	fleetauth "github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/peer"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/version"
)

// Server is the relay HTTP handler: MCP for AI clients, enrollment, and
// the agent WebSocket.
type Server struct {
	Store *store.Store
	Hub   *Hub
	Log   *slog.Logger
	// PublicURL is the origin clients use, such as https://fleet.example.com.
	// Empty means the origin is taken from the request, and from
	// X-Forwarded-Proto / X-Forwarded-Host when the peer is loopback.
	PublicURL string
	// Allow is the TCP sources that may connect. Nil allows every source.
	// The check uses the connection address, not X-Forwarded-For.
	Allow *AllowList

	mcp        *mcp.Server
	limit      ipLimit
	oauthLimit ipLimit
	passkeys   passkeyRequests
	terminals  terminalRegistry
	tools      CatalogPolicy
	quickstart *LocalWorkspace
}

// LocalWorkspace describes one private, read-only workspace. Both desktop
// actions are optional and fixed by the launcher, never by a browser request.
type LocalWorkspace struct {
	Root         string
	Sample       bool
	ReportSystem bool
	OpenFolder   func() error
	Stop         func()
}

// NewQuickstart exposes only the read-only tools used by a single local agent.
// Allow-list them so a new tool cannot expand quickstart access by default.
func NewQuickstart(st *store.Store, log *slog.Logger, workspace LocalWorkspace) (*Server, error) {
	var file CatalogFile
	for _, tool := range Catalog() {
		switch tool.Name {
		case "list_machines", "search_tools", "read_file", "list_dir", "search_files":
		default:
			file.Hide = append(file.Hide, tool.Name)
		}
	}
	s, err := NewWithCatalog(st, log, file)
	if err != nil {
		return nil, err
	}
	s.quickstart = &workspace
	return s, nil
}

// New builds a relay server and its MCP tool surface.
func New(st *store.Store, log *slog.Logger) *Server {
	s, err := NewWithCatalog(st, log, CatalogFile{})
	if err != nil {
		panic(err)
	}
	return s
}

// NewWithCatalog builds a relay whose clients see the catalog file's
// hidden tools and aliases. An empty file shows every catalog tool.
func NewWithCatalog(st *store.Store, log *slog.Logger, file CatalogFile) (*Server, error) {
	policy, err := file.Policy()
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	hub := NewHub()
	hub.valid = func(machineID string, credHash []byte) bool {
		m, err := st.GetMachineByID(machineID)
		if err != nil || m.PausedAt != nil || m.RevokedAt != nil {
			return false
		}
		// Re-enrollment preserves the machine ID but replaces its credential.
		active, err := st.MachineActiveWithCredential(machineID, credHash)
		return err == nil && active
	}
	s := &Server{Store: st, Hub: hub, Log: log, tools: policy}
	s.mcp = mcp.NewServer(&mcp.Implementation{
		Name:    "mcp-fleet",
		Version: version.Version,
	}, nil)
	s.registerTools()
	s.mcp.AddReceivingMiddleware(s.auditMiddleware)
	return s, nil
}

// Handler is the public HTTP mux.
// MCP is mounted at /mcp. Agent sockets are at /agent/ws.
// Enrollment is POST /api/v1/enroll.
func (s *Server) Handler() http.Handler {
	// Stateless matches the current MCP streamable HTTP protocol (2026-07-28),
	// which the official Go SDK serves only when Stateless is set. Each POST
	// is authenticated on its own, so a revoked bearer token fails on the
	// next call instead of living for the rest of a session.
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return s.mcp
	}, &mcp.StreamableHTTPOptions{Stateless: true})

	mux := http.NewServeMux()
	mux.Handle("/mcp", s.protectMCP(mcpHandler))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.Handle("GET /{$}", http.RedirectHandler("/admin", http.StatusSeeOther))
	if s.quickstart != nil {
		mux.HandleFunc("/admin/connect", s.handleAuthorize)
		mux.HandleFunc("/admin/devices/", http.NotFound)
		mux.HandleFunc("/admin/pair", http.NotFound)
		mux.HandleFunc("/admin/pair/", http.NotFound)
	} else {
		mux.HandleFunc("/api/v1/enroll", s.handleEnroll)
		mux.HandleFunc("/api/v1/pair", s.handlePair)
		mux.HandleFunc("/admin/pair", s.handlePairAdmin)
		mux.HandleFunc("/admin/pair/", s.handlePairAdmin)
	}
	mux.HandleFunc("/agent/ws", s.handleAgentWS)
	mux.HandleFunc("/.well-known/oauth-protected-resource", s.handleProtectedResource)
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", s.handleProtectedResource)
	mux.HandleFunc("/.well-known/oauth-authorization-server", s.handleAuthServerMeta)
	mux.HandleFunc("/authorize", s.handleAuthorize)
	mux.HandleFunc("/token", s.handleToken)
	mux.HandleFunc("/register", s.handleRegister)
	mux.HandleFunc("/revoke", s.handleRevoke)
	mux.HandleFunc("/admin", s.handleAdmin)
	mux.HandleFunc("/admin/", s.handleAdmin)
	if s.quickstart != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Refuse alternate Host names even if they resolve to loopback.
			if !loopbackPeer(r) || "http://"+r.Host != s.PublicURL {
				http.Error(w, "use the local address shown by Fleet", http.StatusForbidden)
				return
			}
			mux.ServeHTTP(w, r)
		})
	}
	return s.allowSources(mux)
}

func (s *Server) allowSources(next http.Handler) http.Handler {
	if s.Allow == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := net.ParseIP(clientIP(r))
		if !s.Allow.Allows(ip) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) protectMCP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		meta := s.origin(r) + "/.well-known/oauth-protected-resource/mcp"
		auth.RequireBearerToken(s.verifyClientToken, &auth.RequireBearerTokenOptions{
			AllowMissingExpiration: true,
			ResourceMetadataURL:    meta,
		})(next).ServeHTTP(w, r)
	})
}

func (s *Server) verifyClientToken(ctx context.Context, raw string, r *http.Request) (*auth.TokenInfo, error) {
	tok, err := s.Store.AuthenticateToken(raw)
	if err != nil {
		return nil, auth.ErrInvalidToken
	}
	if tok.Resource != "" && !oauthex.MatchesResource([]string{tok.Resource}, s.resource(r)) {
		return nil, auth.ErrInvalidToken
	}
	info := &auth.TokenInfo{
		UserID: tok.ID,
		Scopes: []string{"fleet"},
		Extra: map[string]any{
			"name":         tok.Name,
			"machines":     tok.Machines,
			"capabilities": tok.Capabilities,
		},
	}
	if tok.ExpiresAt != nil {
		info.Expiration = *tok.ExpiresAt
	}
	return info, nil
}

func (s *Server) handleEnroll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		host = h
	}
	if !s.limit.allow(host) {
		http.Error(w, "too many enrollment attempts", http.StatusTooManyRequests)
		return
	}
	var body struct {
		Code     string `json:"code"`
		Name     string `json:"name"`
		Hostname string `json:"hostname"`
		OS       string `json:"os"`
		Arch     string `json:"arch"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	if err := dec.Decode(&body); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	id, cred, err := s.Store.Enroll(body.Code, body.Name, body.Hostname, body.OS, body.Arch)
	if err != nil {
		// One response for bad, used, and expired codes so this endpoint is
		// not a convenient oracle beyond what possession of the code implies.
		s.Log.Info("enrollment rejected", "name", body.Name, "error", err)
		http.Error(w, "enrollment rejected", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"machine_id": id,
		"credential": cred,
		"name":       body.Name,
	})
}

func (s *Server) handleAgentWS(w http.ResponseWriter, r *http.Request) {
	raw := bearerToken(r)
	m, err := s.Store.AuthenticateMachine(raw)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	credHash := fleetauth.HashSecret(raw)
	var sess *peer.Session
	private := s.privateTerminal(r)
	sess, err = peer.Accept(w, r, func(ctx context.Context, msg protocol.Message) protocol.Message {
		response := s.onAgentRequest(m.ID, credHash, sess, msg)
		if private && msg.Type == protocol.TypeHello {
			var hello protocol.Hello
			var welcome protocol.Welcome
			if protocol.Decode(response.Payload, &welcome) == nil && welcome.OK && protocol.Decode(msg.Payload, &hello) == nil {
				welcome.DashboardTerminal = s.Hub.terminalHello(m.ID, credHash, sess, hello)
				response.Payload = protocol.Encode(welcome)
			}
		}
		return response
	})
	if err != nil {
		s.Log.Warn("agent upgrade failed", "machine", m.Name, "error", err)
		return
	}
	defer s.Hub.Remove(m.Name, sess)
	sess.Log = s.Log
	sess.OnNote = func(msg protocol.Message) { s.onAgentNote(m.ID, credHash, sess, msg) }
	if err := s.Store.Touch(m.ID); err != nil {
		s.Log.Warn("touch machine", "machine_id", m.ID, "error", err)
	}
	go s.pumpHeartbeat(sess)
	go s.watchRevoke(m.ID, credHash, sess)
	if err := sess.Serve(r.Context()); err != nil && !errors.Is(err, context.Canceled) {
		name := m.Name
		if cur, gerr := s.Store.GetMachineByID(m.ID); gerr == nil && cur.Name != "" {
			name = cur.Name
		}
		s.Log.Info("agent disconnected", "machine", name, "machine_id", m.ID, "error", err.Error())
	}
}

// watchRevoke closes the live socket soon after the machine is revoked,
// including when the revoke was written by another process.
func (s *Server) watchRevoke(machineID string, credHash []byte, sess *peer.Session) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-sess.Done():
			return
		case <-t.C:
			if cur, err := s.Store.GetMachineByID(machineID); err != nil || cur.PausedAt != nil || cur.RevokedAt != nil {
				s.Hub.clearSystemStats(machineID, sess)
			}
			active, err := s.Store.MachineActiveWithCredential(machineID, credHash)
			if err == nil && !active {
				s.Hub.Remove("", sess)
				sess.Close()
				return
			}
			if err != nil {
				s.Hub.clearSystemStats(machineID, sess)
			}
		}
	}
}

func (s *Server) pumpHeartbeat(sess *peer.Session) {
	t := time.NewTicker(limits.HeartbeatInterval)
	defer t.Stop()
	for {
		select {
		case <-sess.Done():
			return
		case <-t.C:
			_ = sess.Notify(context.Background(), protocol.TypeHeartbeat, protocol.Heartbeat{Unix: time.Now().Unix()})
		}
	}
}

func (s *Server) onAgentRequest(machineID string, credHash []byte, sess *peer.Session, msg protocol.Message) protocol.Message {
	switch msg.Type {
	case protocol.TypeHello:
		var hello protocol.Hello
		if err := protocol.Decode(msg.Payload, &hello); err != nil {
			return protocol.Message{Type: protocol.TypeWelcome, Payload: protocol.Encode(protocol.Welcome{Error: "bad hello"})}
		}
		if sess == nil {
			return protocol.Message{Type: protocol.TypeWelcome, Payload: protocol.Encode(protocol.Welcome{Error: "connection closed"})}
		}
		select {
		case <-sess.Done():
			return protocol.Message{Type: protocol.TypeWelcome, Payload: protocol.Encode(protocol.Welcome{Error: "connection closed"})}
		default:
		}
		active, err := s.Store.MachineActiveWithCredential(machineID, credHash)
		if err != nil || !active {
			sess.Close()
			return protocol.Message{Type: protocol.TypeWelcome, Payload: protocol.Encode(protocol.Welcome{
				Error: "machine revoked",
			})}
		}
		cur, err := s.Store.GetMachineByID(machineID)
		if err != nil || cur.RevokedAt != nil {
			sess.Close()
			return protocol.Message{Type: protocol.TypeWelcome, Payload: protocol.Encode(protocol.Welcome{
				Error: "machine revoked",
			})}
		}
		if !s.Hub.Add(cur.Name, sess) {
			s.Log.Warn("rejected duplicate agent", "machine", cur.Name)
			return protocol.Message{Type: protocol.TypeWelcome, Payload: protocol.Encode(protocol.Welcome{
				Error: "machine already connected",
			})}
		}
		select {
		case <-sess.Done():
			s.Hub.Remove(cur.Name, sess)
			return protocol.Message{Type: protocol.TypeWelcome, Payload: protocol.Encode(protocol.Welcome{
				Error: "connection closed",
			})}
		default:
		}
		if latest, err := s.Store.GetMachineByID(machineID); err == nil && latest.Name != cur.Name {
			s.Hub.Rename(cur.Name, latest.Name)
			cur = latest
		}
		if err := s.Store.UpdateMachineInfoByID(machineID, hello.Hostname, hello.OS, hello.Arch, hello.Version); err != nil {
			s.Log.Warn("update machine info", "machine_id", machineID, "error", err)
		}
		return protocol.Message{Type: protocol.TypeWelcome, Payload: protocol.Encode(protocol.Welcome{
			OK:                true,
			HeartbeatInterval: int(limits.HeartbeatInterval / time.Second),
		})}
	case protocol.TypeJobEvent:
		if !s.Hub.Has(sess) {
			return protocol.Message{Type: protocol.TypeJobEvent + "_result", Payload: protocol.Encode(protocol.Ack{Error: "not registered"})}
		}
		s.recordJobEvent(machineID, msg)
		return protocol.Message{Type: protocol.TypeJobEvent + "_result", Payload: protocol.Encode(protocol.Ack{OK: true})}
	case protocol.TypeSessionEvent:
		if !s.Hub.Has(sess) {
			return protocol.Message{Type: protocol.TypeSessionEvent + "_result", Payload: protocol.Encode(protocol.Ack{Error: "not registered"})}
		}
		s.recordSessionEvent(msg)
		return protocol.Message{Type: protocol.TypeSessionEvent + "_result", Payload: protocol.Encode(protocol.Ack{OK: true})}
	default:
		return protocol.Message{Type: msg.Type + "_result", Payload: protocol.Encode(protocol.Ack{Error: "unknown request"})}
	}
}

func (s *Server) onAgentNote(machineID string, credHash []byte, sess *peer.Session, msg protocol.Message) {
	if !s.Hub.Has(sess) {
		return
	}
	switch msg.Type {
	case protocol.TypeHeartbeat:
		active, err := s.Store.MachineActiveWithCredential(machineID, credHash)
		if err == nil && !active {
			s.Log.Info("closing revoked machine", "machine_id", machineID)
			s.Hub.Remove("", sess)
			sess.Close()
			return
		}
		var heartbeat protocol.Heartbeat
		heartbeatErr := protocol.Decode(msg.Payload, &heartbeat)
		cur, machineErr := s.Store.GetMachineByID(machineID)
		if err != nil || heartbeatErr != nil || machineErr != nil || cur.PausedAt != nil || cur.RevokedAt != nil {
			s.Hub.clearSystemStats(machineID, sess)
		} else if heartbeat.System != nil {
			if stats := validateSystemStats(heartbeat.System); stats != nil {
				s.Hub.cacheSystemStats(machineID, sess, credHash, stats)
			}
		}
		if err := s.Store.Touch(machineID); err != nil {
			s.Log.Warn("heartbeat", "machine_id", machineID, "error", err)
		}
	case protocol.TypeJobEvent:
		s.recordJobEvent(machineID, msg)
	case protocol.TypeSessionEvent:
		s.recordSessionEvent(msg)
	}
}

const (
	maxSystemStatsText  = 256
	maxSystemStatsDisks = 32
)

func validateSystemStats(in *protocol.SystemStats) *protocol.SystemStats {
	if in == nil {
		return nil
	}
	out := &protocol.SystemStats{
		CPUModel:      cleanSystemStatsText(in.CPUModel),
		OSVersion:     cleanSystemStatsText(in.OSVersion),
		UptimeSeconds: in.UptimeSeconds,
	}
	if in.LogicalCPUs > 0 {
		out.LogicalCPUs = in.LogicalCPUs
	}
	if in.CPUPercent != nil {
		percent := *in.CPUPercent
		if !math.IsNaN(percent) && !math.IsInf(percent, 0) && percent >= 0 && percent <= 100 {
			out.CPUPercent = &percent
		}
	}
	if in.MemoryTotal > 0 {
		out.MemoryTotal = in.MemoryTotal
		if in.MemoryAvailable <= in.MemoryTotal {
			out.MemoryAvailable = in.MemoryAvailable
		}
	}
	if len(in.Disks) > maxSystemStatsDisks {
		return nil
	}
	seen := make(map[string]bool, len(in.Disks))
	for _, disk := range in.Disks {
		name, ok := systemDiskName(disk.Name)
		if !ok || seen[name] || disk.Total == 0 || disk.Free > disk.Total {
			continue
		}
		seen[name] = true
		out.Disks = append(out.Disks, protocol.DiskStats{
			Name:  name,
			Total: disk.Total,
			Free:  disk.Free,
		})
	}
	if out.CPUModel == "" && out.LogicalCPUs == 0 && out.OSVersion == "" &&
		out.CPUPercent == nil && out.MemoryTotal == 0 && out.UptimeSeconds == 0 && len(out.Disks) == 0 {
		return nil
	}
	return out
}

func cleanSystemStatsText(s string) string {
	s = strings.TrimSpace(strings.ToValidUTF8(s, ""))
	if len(s) > maxSystemStatsText {
		return ""
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return ""
		}
	}
	return s
}

func systemDiskName(name string) (string, bool) {
	if name == "/" {
		return name, true
	}
	if len(name) != 2 || name[1] != ':' {
		return "", false
	}
	letter := name[0]
	if letter >= 'a' && letter <= 'z' {
		letter -= 'a' - 'A'
	}
	if letter < 'A' || letter > 'Z' {
		return "", false
	}
	return string([]byte{letter, ':'}), true
}

func (s *Server) recordSessionEvent(msg protocol.Message) {
	var ev protocol.SessionEvent
	if err := protocol.Decode(msg.Payload, &ev); err != nil {
		return
	}
	if err := s.Store.UpdateSession(ev.ID, ev.Status, ev.ExitCode, ev.Error); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Log.Warn("session event", "session", ev.ID, "error", err)
	}
}

func (s *Server) recordJobEvent(machineID string, msg protocol.Message) {
	var ev protocol.JobEvent
	if err := protocol.Decode(msg.Payload, &ev); err != nil {
		return
	}
	if err := s.Store.UpdateJob(ev.ID, ev.Status, ev.ExitCode, ev.Error); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Log.Warn("job event", "machine_id", machineID, "job", ev.ID, "error", err)
	}
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) < 7 || !strings.EqualFold(h[:7], "bearer ") {
		return ""
	}
	return strings.TrimSpace(h[7:])
}

// ipLimit is a small fixed-window counter used to slow enrollment guessing.
type ipLimit struct {
	mu        sync.Mutex
	hits      map[string][]time.Time
	lastSweep time.Time
}

func (l *ipLimit) allow(key string) bool {
	const max = 30
	now := time.Now()
	cut := now.Add(-time.Minute)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hits == nil {
		l.hits = map[string][]time.Time{}
	}
	if len(l.hits) > 256 && now.Sub(l.lastSweep) >= time.Minute {
		l.sweepLocked(cut)
		l.lastSweep = now
	}
	prev := l.hits[key]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cut) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= max {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	return true
}

func (l *ipLimit) sweepLocked(cut time.Time) {
	for k, prev := range l.hits {
		kept := prev[:0]
		for _, ts := range prev {
			if ts.After(cut) {
				kept = append(kept, ts)
			}
		}
		if len(kept) == 0 {
			delete(l.hits, k)
		} else {
			l.hits[k] = kept
		}
	}
}

func (s *Server) authorize(ctx context.Context, req *mcp.CallToolRequest, machine, cap string) error {
	info := tokenInfo(ctx, req)
	if info == nil {
		return errors.New("unauthenticated")
	}
	allow, err := machineScope(info)
	if err != nil {
		return err
	}
	if !Allows(allow, machine) {
		return fmt.Errorf("machine %q is not allowed for this token", machine)
	}
	raw, _ := info.Extra["capabilities"].(string)
	if !AllowsCap(raw, machine, cap) {
		return fmt.Errorf("machine %q does not grant %s", machine, cap)
	}
	return nil
}

func tokenInfo(ctx context.Context, req *mcp.CallToolRequest) *auth.TokenInfo {
	if req != nil && req.Extra != nil && req.Extra.TokenInfo != nil {
		return req.Extra.TokenInfo
	}
	return auth.TokenInfoFromContext(ctx)
}

func machineScope(info *auth.TokenInfo) ([]string, error) {
	if info.Extra == nil {
		return nil, errors.New("token has no machine scope")
	}
	switch v := info.Extra["machines"].(type) {
	case []string:
		return v, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, errors.New("invalid machine scope")
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, errors.New("token has no machine scope")
	}
}

func (s *Server) ensureActive(name string) error {
	m, err := s.Store.GetMachine(name)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("unknown machine %q", name)
	}
	if err != nil {
		return err
	}
	if m.RevokedAt != nil {
		s.Hub.Close(name)
		return fmt.Errorf("machine %q is revoked", name)
	}
	if m.PausedAt != nil {
		return fmt.Errorf("machine %q is paused", name)
	}
	return nil
}
