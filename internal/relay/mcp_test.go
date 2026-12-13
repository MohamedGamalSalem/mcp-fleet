package relay

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func newRelayWithMachine(t *testing.T, name string, caller Caller) *Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	code, err := st.CreateEnrollment(name, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Enroll(code, name, name+".local", "darwin", "arm64"); err != nil {
		t.Fatal(err)
	}
	srv := New(st, nil)
	if !srv.Hub.Add(name, caller) {
		t.Fatalf("failed to add %q to hub", name)
	}
	return srv
}

func reqWithGrants(machines []string, capsJSON string) *mcp.CallToolRequest {
	req := &mcp.CallToolRequest{}
	req.Extra = &mcp.RequestExtra{TokenInfo: &auth.TokenInfo{Extra: map[string]any{
		"machines":     machines,
		"capabilities": capsJSON,
	}}}
	return req
}

func TestForwardToolImageContent(t *testing.T) {
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3}
	caller := &fakeCaller{
		resp: protocol.Message{Payload: protocol.Encode(protocol.ToolResult{
			OK:        true,
			Content:   "1280x720",
			Image:     pngBytes,
			ImageMIME: "image/png",
		})},
	}
	srv := newRelayWithMachine(t, "laptop", caller)

	res, _, err := srv.forwardTool(context.Background(), "laptop", "computer_screenshot", map[string]any{}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Content) != 2 {
		t.Fatalf("got %d content items, want 2", len(res.Content))
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok || tc.Text != "1280x720" {
		t.Fatalf("first item = %#v, want TextContent(1280x720)", res.Content[0])
	}
	ic, ok := res.Content[1].(*mcp.ImageContent)
	if !ok {
		t.Fatalf("second item = %T, want *mcp.ImageContent", res.Content[1])
	}
	if ic.MIMEType != "image/png" || !bytes.Equal(ic.Data, pngBytes) {
		t.Fatalf("image mime=%q len=%d, want image/png raw bytes", ic.MIMEType, len(ic.Data))
	}

	// Image without caption omits TextContent.
	caller.resp = protocol.Message{Payload: protocol.Encode(protocol.ToolResult{
		OK:        true,
		Image:     pngBytes,
		ImageMIME: "image/webp",
	})}
	res, _, err = srv.forwardTool(context.Background(), "laptop", "computer_screenshot", map[string]any{}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("got %d content items, want 1", len(res.Content))
	}
	if _, ok := res.Content[0].(*mcp.ImageContent); !ok {
		t.Fatalf("item = %T, want *mcp.ImageContent", res.Content[0])
	}
}

func TestForwardToolRejectsBadImageMIMEAndSize(t *testing.T) {
	caller := &fakeCaller{}
	srv := newRelayWithMachine(t, "laptop", caller)

	for _, mime := range []string{"", "image/svg+xml", "application/octet-stream"} {
		caller.resp = protocol.Message{Payload: protocol.Encode(protocol.ToolResult{
			OK:        true,
			Image:     []byte{1, 2, 3},
			ImageMIME: mime,
		})}
		if _, _, err := srv.forwardTool(context.Background(), "laptop", "browser", map[string]any{}, 5*time.Second); err == nil {
			t.Fatalf("mime %q was accepted", mime)
		}
	}

	caller.resp = protocol.Message{Payload: protocol.Encode(protocol.ToolResult{
		OK:        true,
		Image:     make([]byte, limits.MaxImage+1),
		ImageMIME: "image/jpeg",
	})}
	_, _, err := srv.forwardTool(context.Background(), "laptop", "computer_screenshot", map[string]any{}, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("oversized image err = %v, want exceeds limit", err)
	}
}

func TestBrowserAndComputerCapabilityEnforcement(t *testing.T) {
	caller := &fakeCaller{
		resp: protocol.Message{Payload: protocol.Encode(protocol.ToolResult{
			OK:      true,
			Content: "ok",
		})},
	}
	srv := newRelayWithMachine(t, "laptop", caller)
	ctx := context.Background()

	readOnly := reqWithGrants([]string{"laptop"}, `{"laptop":["read"]}`)
	browserOnly := reqWithGrants([]string{"laptop"}, `{"laptop":["browser"]}`)
	computerOnly := reqWithGrants([]string{"laptop"}, `{"laptop":["computer"]}`)

	if _, _, err := srv.toolBrowser(ctx, readOnly, browserIn{Machine: "laptop", Action: "snapshot"}); err == nil {
		t.Fatal("browser allowed without CapBrowser")
	}
	if _, _, err := srv.toolBrowser(ctx, computerOnly, browserIn{Machine: "laptop", Action: "snapshot"}); err == nil {
		t.Fatal("browser allowed with only CapComputer")
	}
	if _, _, err := srv.toolBrowser(ctx, browserOnly, browserIn{Machine: "laptop", Action: "snapshot"}); err != nil {
		t.Fatalf("browser denied with CapBrowser: %v", err)
	}

	if _, _, err := srv.toolComputerScreenshot(ctx, browserOnly, computerScreenshotIn{Machine: "laptop"}); err == nil {
		t.Fatal("computer_screenshot allowed without CapComputer")
	}
	if _, _, err := srv.toolComputerScreenshot(ctx, computerOnly, computerScreenshotIn{Machine: "laptop"}); err != nil {
		t.Fatalf("computer_screenshot denied with CapComputer: %v", err)
	}

	if _, _, err := srv.toolComputerAction(ctx, browserOnly, computerActionIn{Machine: "laptop", Action: "click", X: 10, Y: 20}); err == nil {
		t.Fatal("computer_action allowed without CapComputer")
	}
	if _, _, err := srv.toolComputerAction(ctx, computerOnly, computerActionIn{Machine: "laptop", Action: "scroll", DY: -3, Modifiers: []string{"shift"}}); err != nil {
		t.Fatalf("computer_action denied with CapComputer: %v", err)
	}
	if caller.last.Name != "computer_action" || caller.last.Arguments["dy"] != float64(-3) {
		t.Fatalf("unexpected forwarded call: %+v", caller.last)
	}
}
