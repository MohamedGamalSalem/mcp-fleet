package relay

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/peer"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestIPLimitEvictsExpired(t *testing.T) {
	var lim ipLimit
	lim.hits = make(map[string][]time.Time, 300)
	expired := time.Now().Add(-2 * time.Minute)
	active := time.Now().Add(-10 * time.Second)
	for i := range 260 {
		lim.hits[fmt.Sprintf("198.51.100.%d", i)] = []time.Time{expired}
	}
	lim.hits["203.0.113.1"] = []time.Time{expired, active}

	if !lim.allow("203.0.113.2") {
		t.Fatal("allow rejected first hit")
	}
	if len(lim.hits) != 2 {
		t.Fatalf("expected 2 entries after sweep, got %d", len(lim.hits))
	}
	if got := lim.hits["203.0.113.1"]; len(got) != 1 || !got[0].Equal(active) {
		t.Fatalf("active entry %+v", got)
	}
	for i := 1; i < 30; i++ {
		if !lim.allow("203.0.113.2") {
			t.Fatalf("rejected hit %d", i+1)
		}
	}
	if lim.allow("203.0.113.2") {
		t.Fatal("31st hit was allowed")
	}
}

func TestOAuthFormBodyLimit(t *testing.T) {
	st := openAdminStore(t)
	h := New(st, nil).Handler()
	oversized := "x=" + strings.Repeat("a", (1<<16)+100)

	for _, path := range []string{"/authorize", "/token", "/revoke"} {
		req := httptest.NewRequest(http.MethodPost, "http://example.com"+path, strings.NewReader(oversized))
		req.Host = "example.com"
		req.RemoteAddr = "127.0.0.1:9"
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s oversized body status %d, want 400 (%s)", path, rec.Code, rec.Body.String())
		}
	}
}

func TestRenamedMachineHeartbeatAndRevoke(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	code, err := st.CreateEnrollment("box", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(st, nil)
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)

	_, cred, err := agent.EnrollRemote(context.Background(), httpSrv.URL, code, "box")
	if err != nil {
		t.Fatal(err)
	}
	wsURL, err := agent.WSURL(httpSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := peer.Dial(ctx, wsURL, http.Header{
		"Authorization": []string{"Bearer " + cred},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	go func() { _ = sess.Serve(ctx) }()

	resp, err := sess.Request(ctx, protocol.TypeHello, protocol.Hello{Name: "box"})
	if err != nil {
		t.Fatal(err)
	}
	var welcome protocol.Welcome
	if err := protocol.Decode(resp.Payload, &welcome); err != nil || !welcome.OK {
		t.Fatalf("welcome %+v err=%v", welcome, err)
	}
	if !srv.Hub.Online("box") {
		t.Fatal("box not online after hello")
	}

	if err := st.RenameMachine("box", "desk"); err != nil {
		t.Fatal(err)
	}
	if !srv.Hub.Rename("box", "desk") {
		t.Fatal("hub rename failed")
	}
	before, err := st.GetMachine("desk")
	if err != nil || before.LastSeen == nil {
		t.Fatalf("before heartbeat: %+v %v", before, err)
	}

	time.Sleep(15 * time.Millisecond)
	if err := sess.Notify(ctx, protocol.TypeHeartbeat, protocol.Heartbeat{Unix: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		cur, err := st.GetMachine("desk")
		if err == nil && cur.LastSeen != nil && cur.LastSeen.After(*before.LastSeen) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("heartbeat did not update LastSeen after rename: before=%v cur=%+v", before.LastSeen, cur)
		}
		time.Sleep(15 * time.Millisecond)
	}

	if err := st.RevokeMachine("desk"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sess.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("revoking renamed machine did not drop live socket")
	}
	deadline = time.Now().Add(2 * time.Second)
	for srv.Hub.Online("desk") || srv.Hub.Online("box") {
		if time.Now().After(deadline) {
			t.Fatalf("hub still reports machine online: desk=%v box=%v", srv.Hub.Online("desk"), srv.Hub.Online("box"))
		}
		time.Sleep(15 * time.Millisecond)
	}
}
