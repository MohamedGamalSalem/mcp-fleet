package integration

import (
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/relay"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestCancelReportsJobBeforeExit(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	code, err := st.CreateEnrollment("box", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := st.CreateToken("cursor", []string{"box"})
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := httptest.NewServer(relay.New(st, nil).Handler())
	t.Cleanup(httpSrv.Close)

	root := t.TempDir()
	_, cred, err := agent.EnrollRemote(context.Background(), httpSrv.URL, code, "box")
	if err != nil {
		t.Fatal(err)
	}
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
	errc := make(chan error, 1)
	go func() { errc <- ag.Run(ctx) }()
	select {
	case <-ag.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("agent did not connect")
	}

	session := connectMCP(t, httpSrv.URL, raw)
	defer session.Close()
	command := "sleep 30"
	if runtime.GOOS == "windows" {
		command = "ping -n 30 127.0.0.1"
	}
	started := callOK(t, session, "start_job", map[string]any{
		"machine": "box",
		"command": command,
		"cwd":     root,
	})
	id := jobID(t, started)
	time.Sleep(200 * time.Millisecond)
	cancel()

	select {
	case err := <-errc:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("agent did not return after cancel")
	}

	deadline := time.Now().Add(3 * time.Second)
	var job store.Job
	for {
		job, err = st.GetJob(id)
		if err == nil && job.Status == "cancelled" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("job status after shutdown: %+v (%v)", job, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSessionExitUpdatesStore(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	code, err := st.CreateEnrollment("box", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := st.CreateToken("cursor", []string{"box"})
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := httptest.NewServer(relay.New(st, nil).Handler())
	t.Cleanup(httpSrv.Close)

	root := t.TempDir()
	_, cred, err := agent.EnrollRemote(context.Background(), httpSrv.URL, code, "box")
	if err != nil {
		t.Fatal(err)
	}
	startAgent(t, httpSrv.URL, "box", cred, root)

	client := connectMCP(t, httpSrv.URL, raw)
	defer client.Close()

	started := callOK(t, client, "start_session", map[string]any{
		"machine": "box",
		"command": "echo fleet-session-done",
		"cwd":     root,
	})
	id := sessionID(t, started)

	deadline := time.Now().Add(5 * time.Second)
	var rec store.Session
	for {
		rec, err = st.GetSession(id)
		if err == nil && rec.Status == "exited" && rec.FinishedAt != nil {
			if rec.ExitCode == nil || *rec.ExitCode != 0 {
				t.Fatalf("exit code %+v", rec)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("session record after exit: %+v (%v)", rec, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
