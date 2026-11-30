package relay

import (
	"context"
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

func TestSecondAgentDoesNotReplaceTheFirst(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	code, err := st.CreateEnrollment("box", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := httptest.NewServer(New(st, nil).Handler())
	t.Cleanup(httpSrv.Close)
	_, cred, err := agent.EnrollRemote(context.Background(), httpSrv.URL, code, "box")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	ag, err := agent.New(agent.Config{
		RelayURL:     httpSrv.URL,
		Name:         "box",
		Credential:   cred,
		AllowedRoots: []string{root},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = ag.Run(ctx) }()
	select {
	case <-ag.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("first agent did not connect")
	}

	wsURL, err := agent.WSURL(httpSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	dialCtx, dialCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer dialCancel()
	sess, err := peer.Dial(dialCtx, wsURL, http.Header{
		"Authorization": []string{"Bearer " + cred},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	serveErr := make(chan error, 1)
	go func() { serveErr <- sess.Serve(dialCtx) }()
	resp, err := sess.Request(dialCtx, protocol.TypeHello, protocol.Hello{Name: "box"})
	if err != nil {
		t.Fatal(err)
	}
	var welcome protocol.Welcome
	if err := protocol.Decode(resp.Payload, &welcome); err != nil {
		t.Fatal(err)
	}
	if welcome.OK || !strings.Contains(welcome.Error, "already connected") {
		t.Fatalf("welcome %+v", welcome)
	}
	select {
	case <-ag.Ready():
	default:
		t.Fatal("first agent is no longer ready")
	}
	_ = serveErr
}
