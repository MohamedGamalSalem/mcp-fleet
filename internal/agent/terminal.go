package agent

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

func (cfg Config) terminalPolicy() error {
	switch {
	case !cfg.DashboardTerminal:
		return errors.New("dashboard terminal is off")
	case cfg.ReadOnly:
		return errors.New("a read-only device cannot open a terminal")
	case cfg.DockerSandbox || cfg.RequireApproval:
		return errors.New("dashboard terminal is unavailable with Docker sandboxing or local approval")
	case elevatedAgent():
		return errors.New("run the dashboard terminal as a standard user without administrator or root privileges")
	}
	u, err := url.Parse(cfg.RelayURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || net.ParseIP(u.Hostname()) != nil || strings.TrimRight(cfg.RelayURL, "/") != "https://"+u.Host {
		return errors.New("dashboard terminal requires a private HTTPS relay with a DNS hostname")
	}
	return nil
}

// An owner connection has its own session table. It cannot be addressed by
// session_read, session_write, session_list, session_kill or reconnect snapshots.
type terminalConnection struct {
	allowed atomic.Bool
	mu      sync.Mutex
	active  *activeTerminal
	closed  bool
}

type activeTerminal struct {
	id                          string
	sessions                    *Sessions
	opened, lastSeen, lastInput time.Time
	seq                         uint64
	polling                     bool
	done                        chan struct{}
}

func (t *activeTerminal) expired(now time.Time) bool {
	return now.Sub(t.opened) >= limits.TerminalLifetime || now.Sub(t.lastSeen) >= limits.TerminalDisconnect || now.Sub(t.lastInput) >= limits.TerminalIdle
}

func (a *Agent) dispatch(ctx context.Context, c *terminalConnection, msg protocol.Message) protocol.Message {
	if msg.Type != protocol.TypeOwnerTerminal {
		return a.handle(ctx, msg)
	}
	const reply = protocol.TypeOwnerTerminal + "_result"
	var q protocol.TerminalRequest
	if ctx.Err() != nil || !c.allowed.Load() || a.Config.terminalPolicy() != nil || protocol.Decode(msg.Payload, &q) != nil || !q.Valid() {
		return result(reply, protocol.Ack{Error: "terminal unavailable"})
	}
	var out protocol.TerminalReply
	switch q.Op {
	case "open":
		// Only the configured starting directory is accepted. The OS account,
		// not this directory, determines what commands in a shell can access.
		if cwd, err := a.exec.cwd("."); err == nil {
			out = c.open(cwd, q)
		}
	case "poll":
		out = c.poll(q)
	case "stop":
		out.OK = c.stop(q.ID)
	}
	if !out.OK {
		return result(reply, protocol.Ack{Error: "terminal unavailable"})
	}
	return result(reply, out)
}

func (c *terminalConnection) open(cwd string, q protocol.TerminalRequest) protocol.TerminalReply {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.active != nil {
		return protocol.TerminalReply{}
	}
	s := NewSessions()
	if err := startDashboardShell(s, cwd, q); err != nil {
		return protocol.TerminalReply{}
	}
	now := time.Now()
	t := &activeTerminal{id: q.ID, sessions: s, opened: now, lastInput: now, lastSeen: now, done: make(chan struct{})}
	c.active = t
	go c.watch(t)
	return protocol.TerminalReply{OK: true, Status: "running"}
}

func (c *terminalConnection) watch(t *activeTerminal) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-t.done:
			return
		case <-ticker.C:
			c.mu.Lock()
			if c.active == t && t.expired(time.Now()) {
				c.detach()
				c.mu.Unlock()
				t.sessions.Shutdown(3 * time.Second)
				return
			}
			c.mu.Unlock()
		}
	}
}

// Close and expiry must be able to interrupt a blocked input pipe. Never
// hold the connection lock across a write, resize or wait for process exit.
func (c *terminalConnection) poll(q protocol.TerminalRequest) protocol.TerminalReply {
	c.mu.Lock()
	t := c.active
	now := time.Now()
	if t == nil || t.id != q.ID || t.polling || t.expired(now) ||
		(q.Seq != 0 && q.Seq != t.seq && q.Seq != t.seq+1) {
		c.mu.Unlock()
		return protocol.TerminalReply{}
	}
	t.polling = true
	t.lastSeen = now
	write := q.Seq > t.seq
	if write {
		t.seq = q.Seq
		t.lastInput = now
	}
	c.mu.Unlock()
	defer func() { c.mu.Lock(); t.polling = false; c.mu.Unlock() }()
	s := t.sessions
	if running, err := s.running(t.id); err == nil {
		if q.Cols > 0 {
			if err := running.con.Resize(q.Cols, q.Rows); err != nil {
				return protocol.TerminalReply{}
			}
		}
		if write {
			if n, err := running.con.Write(q.Data); err != nil || n != len(q.Data) {
				c.stop(t.id)
				return protocol.TerminalReply{}
			}
		}
	}
	s.mu.Lock()
	sess := s.all[t.id]
	status, code := sess.status, sess.exit
	s.mu.Unlock()
	data, next := sess.buf.raw(q.Offset, limits.TerminalRead)
	// Drain outstanding pages before reporting exit.
	if len(data) == limits.TerminalRead {
		status, code = "running", nil
	}
	return protocol.TerminalReply{OK: true, Data: data, Next: next, Status: status, ExitCode: code}
}

// detach requires c.mu. The old table becomes unreachable once the pump exits.
func (c *terminalConnection) detach() *activeTerminal {
	t := c.active
	c.active = nil
	if t != nil {
		close(t.done)
	}
	return t
}

func (c *terminalConnection) stop(id string) bool {
	c.mu.Lock()
	if c.active == nil || c.active.id != id {
		c.mu.Unlock()
		return false
	}
	t := c.detach()
	c.mu.Unlock()
	t.sessions.Shutdown(3 * time.Second)
	return true
}

func (c *terminalConnection) close() {
	c.mu.Lock()
	c.closed = true
	t := c.detach()
	c.mu.Unlock()
	if t != nil {
		t.sessions.Shutdown(3 * time.Second)
	}
}

// Start with a short allow-list. In particular, never inherit arbitrary API
// tokens, startup hooks, SSH sockets or credentials from the agent process.
func terminalEnv(names ...string) []string {
	var env []string
	for _, key := range names {
		if v := os.Getenv(key); v != "" {
			env = append(env, key+"="+v)
		}
	}
	return env
}
