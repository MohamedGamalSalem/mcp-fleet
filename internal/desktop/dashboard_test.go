package desktop

import (
	"strings"
	"testing"
)

func TestDashboardURL(t *testing.T) {
	for _, s := range []string{"", "/admin", "/admin/", "/admin/pair", "/mcp", "/mcp/", "/admin/passkeys"} {
		got, err := DashboardURL("https://host.example:9443" + s)
		if err != nil || got != "https://host.example:9443/admin" {
			t.Fatalf("%q -> %q: %v", s, got, err)
		}
	}
	for _, bad := range []string{"https://user:secret@relay.example", "https://example.org/admin?secret", "https://relay/#secret", "https://relay/path", "https://relay/%61dmin", "https://relay/agent/ws", "http://lan.example", "javascript:alert(1)", "file:///etc/passwd", "https://:9443", "https://relay:65537", "https://host:", "https://host:0", "https://host/?", "https://example.org#", "--help", ""} {
		if _, err := DashboardURL(bad); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("unsafe URL accepted or reflected")
		}
	}
	if got, err := DashboardURL("http://[::1]:8787"); err != nil || got != "http://[::1]:8787/admin" {
		t.Fatal("loopback relay", err)
	}
}
