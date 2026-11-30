package relay

import (
	"context"
	"errors"
	"testing"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

type fakeCaller struct {
	name    string
	lastTyp string
	last    protocol.ToolCall
	resp    protocol.Message
	err     error
	closed  bool
}

func (f *fakeCaller) Request(_ context.Context, typ string, payload any) (protocol.Message, error) {
	f.lastTyp = typ
	b := protocol.Encode(payload)
	_ = protocol.Decode(b, &f.last)
	if f.err != nil {
		return protocol.Message{}, f.err
	}
	return f.resp, nil
}

func (f *fakeCaller) Close() { f.closed = true }

func TestHubRoutesToNamedMachine(t *testing.T) {
	h := NewHub()
	a := &fakeCaller{resp: protocol.Message{Payload: protocol.Encode(protocol.ToolResult{OK: true, Content: "from-a"})}}
	b := &fakeCaller{resp: protocol.Message{Payload: protocol.Encode(protocol.ToolResult{OK: true, Content: "from-b"})}}
	if !h.Add("a", a) || !h.Add("b", b) {
		t.Fatal("Add rejected an idle name")
	}

	var got protocol.ToolResult
	if err := h.Call(context.Background(), "b", protocol.TypeToolCall, protocol.ToolCall{
		Name:      "read_file",
		Arguments: map[string]any{"path": "x"},
	}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Content != "from-b" {
		t.Fatalf("content %q", got.Content)
	}
	if b.last.Name != "read_file" || a.last.Name != "" {
		t.Fatalf("routed to the wrong machine: a=%q b=%q", a.last.Name, b.last.Name)
	}
	if !h.Online("a") || h.Online("missing") {
		t.Fatal("online set is wrong")
	}
}

func TestHubOfflineAndReplace(t *testing.T) {
	h := NewHub()
	if err := h.Call(context.Background(), "gone", protocol.TypeToolCall, protocol.ToolCall{}, nil); err == nil {
		t.Fatal("expected offline error")
	}
	first := &fakeCaller{resp: protocol.Message{Payload: protocol.Encode(protocol.Ack{OK: true})}}
	second := &fakeCaller{resp: protocol.Message{Payload: protocol.Encode(protocol.Ack{OK: true})}}
	if !h.Add("box", first) {
		t.Fatal("first Add failed")
	}
	if h.Add("box", second) {
		t.Fatal("second connection replaced the first")
	}
	if first.closed {
		t.Fatal("the existing connection was closed")
	}
	h.Remove("box", second)
	if !h.Online("box") {
		t.Fatal("removing the rejected connection dropped the live one")
	}
	h.Remove("box", first)
	if h.Online("box") {
		t.Fatal("connection still online after remove")
	}
}

func TestHubRemoteError(t *testing.T) {
	h := NewHub()
	f := &fakeCaller{resp: protocol.Message{Payload: protocol.Encode(protocol.Ack{OK: false, Error: "denied"})}}
	if !h.Add("box", f) {
		t.Fatal("Add failed")
	}
	err := h.Call(context.Background(), "box", protocol.TypeToolCall, protocol.ToolCall{Name: "write_file"}, nil)
	if err == nil || !errors.Is(err, err) || err.Error() != "denied" {
		t.Fatalf("got %v", err)
	}
}
