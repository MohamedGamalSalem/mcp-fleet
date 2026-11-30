package peer

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

// gateConn blocks a single Write so a test can Close the session while a
// frame is sitting in the writer, then let that Write finish.
type gateConn struct {
	net.Conn
	mu      sync.Mutex
	hold    chan struct{}
	blocked chan struct{}
	once    sync.Once
}

func (c *gateConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	hold := c.hold
	c.mu.Unlock()
	if hold != nil {
		c.once.Do(func() { close(c.blocked) })
		<-hold
		c.mu.Lock()
		c.hold = nil
		c.mu.Unlock()
	}
	return c.Conn.Write(p)
}

func (c *gateConn) arm(hold chan struct{}) {
	c.mu.Lock()
	c.hold = hold
	c.mu.Unlock()
}

func TestNotifyIsWrittenAfterClose(t *testing.T) {
	got := make(chan []byte, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close(websocket.StatusNormalClosure, "")
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		_, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		got <- data
	}))
	defer srv.Close()

	var gate *gateConn
	dialer := &net.Dialer{}
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			raw, err := dialer.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			gate = &gateConn{Conn: raw, blocked: make(chan struct{})}
			return gate, nil
		},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess, err := dial(ctx, srv.URL, nil, nil, client)
	if err != nil {
		t.Fatal(err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- sess.Serve(ctx) }()

	hold := make(chan struct{})
	gate.arm(hold)
	if err := sess.Notify(ctx, protocol.TypeJobEvent, protocol.JobEvent{ID: "job_flush", Status: "cancelled"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gate.blocked:
	case <-time.After(2 * time.Second):
		t.Fatal("write did not block")
	}
	sess.Close()
	close(hold)

	select {
	case data := <-got:
		if !bytes.Contains(data, []byte("job_flush")) || !bytes.Contains(data, []byte("cancelled")) {
			t.Fatalf("frame %s", data)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("relay never saw the frame queued before Close")
	}
	cancel()
	select {
	case <-serveErr:
	case <-time.After(2 * time.Second):
		t.Fatal("serve did not return")
	}
}
