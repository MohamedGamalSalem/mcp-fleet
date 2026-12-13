// Package relay is the MCP server and the router that fans tool calls out
// to connected machine agents.
package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

// Caller is a connected machine. *peer.Session implements it.
type Caller interface {
	Request(ctx context.Context, typ string, payload any) (protocol.Message, error)
	Close()
}

// Hub routes calls to the current socket for a machine name.
type Hub struct {
	mu    sync.Mutex
	conns map[string]Caller
}

// NewHub returns an empty hub.
func NewHub() *Hub {
	return &Hub{conns: map[string]Caller{}}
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
		return
	}
	for k, cur := range h.conns {
		if cur == c {
			delete(h.conns, k)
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
	for _, cur := range h.conns {
		if cur == c {
			return true
		}
	}
	return false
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
