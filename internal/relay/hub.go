// Package relay is the MCP server and the router that fans tool calls out
// to connected machine agents.
package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

// Caller is a connected machine. *peer.Session implements it.
type Caller interface {
	Request(ctx context.Context, typ string, payload any) (protocol.Message, error)
	Close()
}

// Hub routes calls to the current socket for a machine name.
type Hub struct {
	mu        sync.Mutex
	conns     map[string]Caller
	systems   map[string]systemSample
	terminals map[string]*terminalAgent
	valid     func(machineID string, credHash []byte) bool
}

type systemSample struct {
	caller   Caller
	credHash []byte
	stats    *protocol.SystemStats
	received time.Time
}

// NewHub returns an empty hub.
func NewHub() *Hub {
	return &Hub{
		conns:     map[string]Caller{},
		systems:   map[string]systemSample{},
		terminals: map[string]*terminalAgent{},
	}
}

// Add registers c as the connection for name.
// If another connection is already registered, Add leaves it in place and
// returns false. Replacing it would make two agents with the same credential
// disconnect each other on every reconnect.
func (h *Hub) Add(name string, c Caller) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if old, ok := h.conns[name]; ok && old != c {
		return false
	}
	h.conns[name] = c
	return true
}

// Remove drops c if it is still a registered connection.
// name is the name used at connect time. A rename moves that socket, so
// Remove also matches the caller itself.
func (h *Hub) Remove(name string, c Caller) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conns[name] == c {
		delete(h.conns, name)
		h.removeCallerStateLocked(c)
		return
	}
	for k, cur := range h.conns {
		if cur == c {
			delete(h.conns, k)
			h.removeCallerStateLocked(c)
			return
		}
	}
}

// Rename moves the live socket from oldName to newName.
// It does nothing when oldName is offline or newName is already connected.
func (h *Hub) Rename(oldName, newName string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.conns[oldName]
	if !ok || oldName == newName {
		return false
	}
	if _, exists := h.conns[newName]; exists {
		return false
	}
	delete(h.conns, oldName)
	h.conns[newName] = c
	return true
}

// Close drops and closes the connection for name.
func (h *Hub) Close(name string) {
	h.mu.Lock()
	c := h.conns[name]
	delete(h.conns, name)
	h.removeCallerStateLocked(c)
	h.mu.Unlock()
	if c != nil {
		c.Close()
	}
}

// Online reports whether name has a live socket.
func (h *Hub) Online(name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.conns[name]
	return ok
}

// Has reports whether c is currently registered under any name.
func (h *Hub) Has(c Caller) bool {
	if c == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hasCallerLocked(c)
}

func (h *Hub) cacheSystemStats(machineID string, c Caller, credHash []byte, stats *protocol.SystemStats) bool {
	if machineID == "" || c == nil || len(credHash) == 0 || stats == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.hasCallerLocked(c) {
		return false
	}
	h.systems[machineID] = systemSample{
		caller:   c,
		credHash: bytes.Clone(credHash),
		stats:    cloneSystemStats(stats),
		received: time.Now(),
	}
	return true
}

func (h *Hub) clearSystemStats(machineID string, c Caller) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if sample, ok := h.systems[machineID]; ok && sample.caller == c {
		delete(h.systems, machineID)
	}
}

// SystemStats returns a copy of the latest live sample for machineID.
func (h *Hub) SystemStats(machineID string) (*protocol.SystemStats, time.Time) {
	h.mu.Lock()
	checked, ok := h.systems[machineID]
	valid := h.valid
	h.mu.Unlock()
	if !ok || checked.stats == nil {
		return nil, time.Time{}
	}
	if valid != nil && !valid(machineID, checked.credHash) {
		return nil, time.Time{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	sample, ok := h.systems[machineID]
	if !ok || sample.stats == nil || !h.hasCallerLocked(sample.caller) {
		return nil, time.Time{}
	}
	// Only the authenticated connection checked outside the lock may refresh the sample.
	if sample.caller != checked.caller || !auth.SecretEqual(sample.credHash, checked.credHash) {
		return nil, time.Time{}
	}
	return cloneSystemStats(sample.stats), sample.received
}

func (h *Hub) hasCallerLocked(c Caller) bool {
	if c == nil {
		return false
	}
	for _, cur := range h.conns {
		if cur == c {
			return true
		}
	}
	return false
}

func (h *Hub) removeCallerStateLocked(c Caller) {
	for id, agent := range h.terminals {
		if agent.caller == c {
			delete(h.terminals, id)
		}
	}
	for id, sample := range h.systems {
		if sample.caller == c {
			delete(h.systems, id)
		}
	}
}

func cloneSystemStats(stats *protocol.SystemStats) *protocol.SystemStats {
	if stats == nil {
		return nil
	}
	out := *stats
	if stats.CPUPercent != nil {
		percent := *stats.CPUPercent
		out.CPUPercent = &percent
	}
	out.Disks = append([]protocol.DiskStats(nil), stats.Disks...)
	return &out
}

// Call sends payload to machine and decodes the reply into out.
// A reply with ok:false is returned as an error.
func (h *Hub) Call(ctx context.Context, machine, typ string, payload any, out any) error {
	h.mu.Lock()
	c := h.conns[machine]
	h.mu.Unlock()
	if c == nil {
		return fmt.Errorf("machine %q is offline", machine)
	}
	msg, err := c.Request(ctx, typ, payload)
	if err != nil {
		return err
	}
	if err := protocol.Failed(msg.Payload); err != nil {
		return err
	}
	if out != nil && len(msg.Payload) > 0 {
		if err := json.Unmarshal(msg.Payload, out); err != nil {
			return err
		}
	}
	return nil
}
