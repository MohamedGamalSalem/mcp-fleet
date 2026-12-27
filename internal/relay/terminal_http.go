package relay

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

// One existing authenticated /admin POST surface. No command, session
// capability or input belongs in a URL, referrer or request log.
func (s *Server) terminalPost(w http.ResponseWriter, r *http.Request, owner store.AdminSession) {
	if !s.privateTerminal(r) {
		http.NotFound(w, r)
		return
	}
	origin := s.passkeyOrigin()
	site := r.Header.Get("Sec-Fetch-Site")
	content, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if content != "application/json" || r.URL.RawQuery != "" || r.Header.Get("Origin") != origin ||
		(site != "" && site != "same-origin") || r.Header.Get("Authorization") != "" ||
		subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Fleet-CSRF")), []byte(owner.CSRF)) != 1 ||
		!s.Store.PasskeyOwner(origin, owner.ID) {
		http.Error(w, "passkey sign-in required", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	action := r.Header.Get("X-Fleet-Terminal")
	switch action {
	case "begin", "finish":
		s.verifyTerminal(w, r, owner, origin, action)
	case "poll", "stop":
		s.terminalIO(w, r, owner, action)
	default:
		http.Error(w, "bad request", http.StatusBadRequest)
	}
}

func terminalJSON(r *http.Request, body any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(body) == nil && dec.Decode(new(any)) == io.EOF
}

func (s *Server) verifyTerminal(w http.ResponseWriter, r *http.Request, owner store.AdminSession, origin, action string) {
	if !s.passkeys.limit.allow(clientIP(r)) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "try again later", http.StatusTooManyRequests)
		return
	}
	provider, err := passkeyProvider(origin)
	if err != nil {
		http.Error(w, "passkeys unavailable", http.StatusServiceUnavailable)
		return
	}
	if action == "begin" {
		var in struct {
			Machine string `json:"machine"`
			Cols    int    `json:"cols"`
			Rows    int    `json:"rows"`
		}
		if !terminalJSON(r, &in) || in.Machine == "" || in.Cols < 1 || in.Rows < 1 || in.Cols > 500 || in.Rows > 200 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		target, ok := s.terminalTarget(in.Machine)
		if !ok {
			http.Error(w, "device unavailable", http.StatusForbidden)
			return
		}
		s.beginPasskey(w, r, provider, passkeyRequest{origin: origin, action: "terminal", sessionID: owner.ID, terminal: &terminalChallenge{target: target, cols: in.Cols, rows: in.Rows}})
		return
	}
	req, ok := s.passkeys.take(w, r, origin, "terminal", owner.ID)
	if !ok || req.terminal == nil || !s.targetCurrent(req.terminal.target) {
		http.Error(w, "verification expired", http.StatusUnauthorized)
		return
	}
	if _, err := s.finishPasskeyLogin(r, provider, req); err != nil {
		_ = s.terminalAudit(req.terminal.target, "rejected", false)
		http.Error(w, "verification rejected", http.StatusUnauthorized)
		return
	}
	ticket, err := s.openTerminal(r.Context(), owner, *req.terminal)
	if errors.Is(err, errTerminalBusy) {
		http.Error(w, "terminal already open", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "terminal unavailable", http.StatusForbidden)
		return
	}
	remaining := min(limits.TerminalLifetime, time.Until(owner.ExpiresAt))
	writeJSON(w, http.StatusOK, map[string]any{"ticket": ticket, "lifetime": int(remaining.Seconds()), "idle": int(limits.TerminalIdle.Seconds()), "disconnect": int(limits.TerminalDisconnect.Seconds())})
}

func (s *Server) terminalIO(w http.ResponseWriter, r *http.Request, owner store.AdminSession, op string) {
	var in struct {
		Ticket string `json:"ticket"`
		Offset int    `json:"offset"`
		Seq    uint64 `json:"seq"`
		Data   []byte `json:"data"`
		Cols   int    `json:"cols"`
		Rows   int    `json:"rows"`
	}
	if !terminalJSON(r, &in) || in.Ticket == "" || len(in.Ticket) > 80 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	t := s.terminalFor(in.Ticket, owner.ID)
	if t == nil {
		http.Error(w, "session ended", http.StatusGone)
		return
	}
	q := protocol.TerminalRequest{ID: t.id, Op: op, Offset: in.Offset, Seq: in.Seq, Data: in.Data, Cols: in.Cols, Rows: in.Rows}
	if !q.Valid() {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if op == "stop" {
		s.endTerminal(t, "stop")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	out, err := s.pollTerminal(r.Context(), t, q)
	if errors.Is(err, errTerminalBusy) {
		http.Error(w, "retry", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "session ended", http.StatusGone)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
