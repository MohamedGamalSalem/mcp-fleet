package relay

import (
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestParseAllowList(t *testing.T) {
	list, err := ParseAllowList([]string{"10.0.0.0/8", "192.0.2.5", "2001:db8::/32"})
	if err != nil {
		t.Fatal(err)
	}
	if !list.Allows(net.ParseIP("10.1.2.3")) || !list.Allows(net.ParseIP("192.0.2.5")) {
		t.Fatal("listed addresses were rejected")
	}
	if list.Allows(net.ParseIP("11.0.0.1")) || list.Allows(net.ParseIP("192.0.2.6")) {
		t.Fatal("unlisted addresses were accepted")
	}
	if !list.Allows(net.ParseIP("2001:db8::1")) {
		t.Fatal("ipv6 network was rejected")
	}
	if _, err := ParseAllowList([]string{"not-an-ip"}); err == nil {
		t.Fatal("accepted a bad entry")
	}
	if list, err := ParseAllowList(nil); err != nil || list != nil {
		t.Fatalf("empty list %+v %v", list, err)
	}
}

func TestAllowListBlocksHandler(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := New(st, nil)
	list, err := ParseAllowList([]string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	srv.Allow = list
	h := srv.Handler()

	ok := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	ok.RemoteAddr = "127.0.0.1:9"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, ok)
	if rec.Code != http.StatusOK {
		t.Fatalf("loopback status %d", rec.Code)
	}

	denied := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	denied.RemoteAddr = "203.0.113.8:9"
	denied.Header.Set("X-Forwarded-For", "127.0.0.1")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, denied)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("remote status %d", rec.Code)
	}
}
