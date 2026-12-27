package relay

import (
	"bytes"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

var terminalNetworks = []netip.Prefix{
	netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("100.64.0.0/10"), // private overlays such as Tailscale
}

func privateNetwork(p netip.Prefix) bool {
	for _, n := range terminalNetworks {
		if p.Bits() >= n.Bits() && n.Contains(p.Addr()) {
			return true
		}
	}
	return false
}

// Require a direct TLS connection on private addresses at both ends, with a
// private-only allow list. A forwarded header is never proof of private access.
// The ordinary dashboard and passkeys still work behind HTTPS proxies.
func (s *Server) privateTerminal(r *http.Request) bool {
	origin := s.passkeyOrigin()
	if r.TLS == nil || origin == "" || "https://"+r.Host != origin || s.Allow == nil || len(s.Allow.nets) == 0 {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || !strings.EqualFold(r.TLS.ServerName, u.Hostname()) {
		return false
	}
	for name := range r.Header {
		name = strings.ToLower(name)
		if name == "forwarded" || name == "via" || name == "x-real-ip" || strings.HasPrefix(name, "x-forwarded-") {
			return false
		}
	}
	for _, network := range s.Allow.nets {
		prefix, err := netip.ParsePrefix(network.String())
		if err != nil || !privateNetwork(prefix) {
			return false
		}
	}
	addr, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if !ok || addr == nil {
		return false
	}
	local := addr.AddrPort().Addr().Unmap()
	remote := net.ParseIP(clientIP(r))
	return local.IsValid() && privateNetwork(netip.PrefixFrom(local, local.BitLen())) && s.Allow.Allows(remote)
}

// This record belongs to one authenticated socket. Never persist the opt-in
// or look up a replacement by name after a user has chosen a specific device.
type terminalAgent struct {
	caller            Caller
	hash              []byte
	readOnly, enabled bool
}

type terminalTarget struct {
	id, name string
	agent    *terminalAgent
}

func (h *Hub) terminalHello(id string, hash []byte, c Caller, hello protocol.Hello) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.hasCallerLocked(c) || len(hash) == 0 {
		return false
	}
	agent := &terminalAgent{caller: c, hash: bytes.Clone(hash), readOnly: hello.ReadOnly, enabled: hello.DashboardTerminal && !hello.ReadOnly}
	h.terminals[id] = agent
	return agent.enabled
}

func (h *Hub) terminalAgent(id, name string) *terminalAgent {
	h.mu.Lock()
	defer h.mu.Unlock()
	agent := h.terminals[id]
	if agent == nil || h.conns[name] != agent.caller {
		return nil
	}
	return agent
}

func (s *Server) terminalTarget(id string) (terminalTarget, bool) {
	m, err := s.Store.GetMachineByID(id)
	if err != nil || m.RevokedAt != nil || m.PausedAt != nil {
		return terminalTarget{}, false
	}
	a := s.Hub.terminalAgent(id, m.Name)
	if a == nil || !a.enabled || a.readOnly {
		return terminalTarget{}, false
	}
	active, err := s.Store.MachineActiveWithCredential(id, a.hash)
	if err != nil || !active || s.Hub.terminalAgent(id, m.Name) != a {
		return terminalTarget{}, false
	}
	return terminalTarget{id: id, name: m.Name, agent: a}, true
}

func (s *Server) targetCurrent(t terminalTarget) bool {
	current, ok := s.terminalTarget(t.id)
	return ok && current == t
}
