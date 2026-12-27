package relay

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

var errTerminal = errors.New("terminal unavailable")
var errTerminalBusy = errors.New("terminal busy")

// A challenge pins a particular device connection before the owner prompt.
// The client cannot switch targets when finishing that prompt.
type terminalChallenge struct {
	target     terminalTarget
	cols, rows int
}

type terminalRegistry struct {
	mu   sync.Mutex
	live map[string]*terminalLease // indexed by hash of the tab's random ticket
}

type terminalLease struct {
	owner, origin, key, id string
	target                 terminalTarget
	done                   chan struct{}
	expires                time.Time
	// The registry lock protects the fields below, never held during network I/O.
	lastSeen, lastInput time.Time
	seq                 uint64
	polling             bool
}

func (s *Server) terminalAudit(target terminalTarget, event string, ok bool) error {
	return s.Store.AddAudit(store.AuditEvent{TokenName: "Dashboard owner", Machine: target.name, Tool: "terminal_" + event, Args: "{}", OK: ok})
}

func (s *Server) openTerminal(ctx context.Context, owner store.AdminSession, challenge terminalChallenge) (string, error) {
	target, origin := challenge.target, s.passkeyOrigin()
	if ctx.Err() != nil || origin == "" || !s.Store.PasskeyOwner(origin, owner.ID) || !s.targetCurrent(target) {
		return "", errTerminal
	}
	ticket, hash, err := auth.NewSecret("tab_")
	if err != nil {
		return "", errTerminal
	}
	now := time.Now()
	lease := &terminalLease{owner: owner.ID, origin: origin, key: string(hash), id: store.NewID("pty_"), target: target, done: make(chan struct{}), lastSeen: now, lastInput: now, expires: now.Add(limits.TerminalLifetime)}
	if owner.ExpiresAt.Before(lease.expires) {
		lease.expires = owner.ExpiresAt
	}
	q := protocol.TerminalRequest{Op: "open", ID: lease.id, Cols: challenge.cols, Rows: challenge.rows}
	if !q.Valid() {
		return "", errTerminal
	}
	reg := &s.terminals
	reg.mu.Lock()
	if reg.live == nil {
		reg.live = make(map[string]*terminalLease)
	}
	for _, existing := range reg.live {
		if existing.target.id == target.id {
			reg.mu.Unlock()
			return "", errTerminalBusy
		}
	}
	reg.live[lease.key] = lease
	reg.mu.Unlock()

	out, err := lease.call(ctx, q)
	if err != nil || out.Status != "running" || ctx.Err() != nil || !s.terminalCurrent(lease) {
		s.endTerminal(lease, "rejected")
		return "", errTerminal
	}
	if s.terminalAudit(target, "open", true) != nil {
		s.endTerminal(lease, "rejected")
		return "", errTerminal
	}
	go s.watchTerminal(lease)
	return ticket, nil
}

func (t *terminalLease) call(parent context.Context, q protocol.TerminalRequest) (protocol.TerminalReply, error) {
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	// Never re-route a shell by name. A replacement machine may have that name.
	msg, err := t.target.agent.caller.Request(ctx, protocol.TypeOwnerTerminal, q)
	var out protocol.TerminalReply
	if err != nil || msg.Type != protocol.TypeOwnerTerminal+"_result" || protocol.Decode(msg.Payload, &out) != nil || !out.OK {
		return protocol.TerminalReply{}, errTerminal
	}
	// Never relay raw agent error text or unexpected state to a browser.
	out.Error = ""
	return out, nil
}

func (t *terminalLease) expired(now time.Time) bool {
	return !now.Before(t.expires) || now.Sub(t.lastSeen) >= limits.TerminalDisconnect || now.Sub(t.lastInput) >= limits.TerminalIdle
}

func (s *Server) terminalCurrent(t *terminalLease) bool {
	if t.origin != s.passkeyOrigin() || !s.Store.PasskeyOwner(t.origin, t.owner) || !s.targetCurrent(t.target) {
		return false
	}
	reg := &s.terminals
	reg.mu.Lock()
	defer reg.mu.Unlock()
	return reg.live[t.key] == t && !t.expired(time.Now())
}

func (s *Server) watchTerminal(t *terminalLease) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-t.done:
			return
		case <-ticker.C:
			if !s.terminalCurrent(t) {
				s.endTerminal(t, "closed")
				return
			}
		}
	}
}

// End the grant before requesting cancellation. The independent agent watchdog
// also closes the PTY if the connection disappears before stop arrives.
func (s *Server) endTerminal(t *terminalLease, reason string) {
	reg := &s.terminals
	reg.mu.Lock()
	if reg.live[t.key] != t {
		reg.mu.Unlock()
		return
	}
	delete(reg.live, t.key)
	close(t.done)
	reg.mu.Unlock()
	_, err := t.call(context.Background(), protocol.TerminalRequest{Op: "stop", ID: t.id})
	if s.terminalAudit(t.target, reason, err == nil && reason != "rejected") != nil {
		s.Log.Warn("could not record terminal closure", "machine", t.target.name)
	}
}

func (s *Server) closeTerminals(owner, machine string) {
	reg := &s.terminals
	reg.mu.Lock()
	var closing []*terminalLease
	for _, t := range reg.live {
		if (owner == "" || owner == t.owner) && (machine == "" || machine == t.target.name) {
			closing = append(closing, t)
		}
	}
	reg.mu.Unlock()
	for _, t := range closing {
		s.endTerminal(t, "closed")
	}
}

func (s *Server) terminalFor(ticket, owner string) *terminalLease {
	reg := &s.terminals
	reg.mu.Lock()
	defer reg.mu.Unlock()
	t := reg.live[string(auth.HashSecret(ticket))]
	if t == nil || t.owner != owner {
		return nil
	}
	return t
}

// A retry may ask for the same byte offset and input sequence. The agent
// applies each sequence at most once, including after a lost browser reply.
func (s *Server) pollTerminal(ctx context.Context, t *terminalLease, q protocol.TerminalRequest) (protocol.TerminalReply, error) {
	if !s.terminalCurrent(t) {
		s.endTerminal(t, "closed")
		return protocol.TerminalReply{}, errTerminal
	}
	reg := &s.terminals
	reg.mu.Lock()
	now := time.Now()
	if reg.live[t.key] != t || t.expired(now) || ctx.Err() != nil || !q.Valid() || q.ID != t.id || q.Op != "poll" || (q.Seq != 0 && q.Seq != t.seq && q.Seq != t.seq+1) {
		reg.mu.Unlock()
		return protocol.TerminalReply{}, errTerminal
	}
	if t.polling {
		reg.mu.Unlock()
		return protocol.TerminalReply{}, errTerminalBusy
	}
	t.polling = true
	t.lastSeen = now
	if q.Seq > t.seq {
		t.seq = q.Seq
		t.lastInput = now
	}
	reg.mu.Unlock()
	defer func() { reg.mu.Lock(); t.polling = false; reg.mu.Unlock() }()
	// An interrupted HTTP response may already have delivered keystrokes.
	// Finish the bounded RPC so that the browser can safely retry it.
	out, err := t.call(context.WithoutCancel(ctx), q)
	if err != nil || !s.terminalCurrent(t) || out.Next < q.Offset || len(out.Data) > limits.TerminalRead || out.Next-q.Offset < len(out.Data) {
		s.endTerminal(t, "closed")
		return protocol.TerminalReply{}, errTerminal
	}
	switch out.Status {
	case "running":
	case "exited", "failed":
		s.endTerminal(t, "exit")
	default:
		s.endTerminal(t, "closed")
		return protocol.TerminalReply{}, errTerminal
	}
	return out, nil
}
