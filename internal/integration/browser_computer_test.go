package integration

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/agent"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/relay"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func TestBrowserAndComputerThroughMCP(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	codeBox, err := st.CreateEnrollment("box", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	codeWeb, err := st.CreateEnrollment("webbox", time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	readOnlyTok, _, err := st.CreateTokenGrants("readonly", []string{"box"}, 0, `{"box":["read"]}`)
	if err != nil {
		t.Fatal(err)
	}
	browserOnlyTok, _, err := st.CreateTokenGrants("browser-only", []string{"box"}, 0, `{"box":["browser"]}`)
	if err != nil {
		t.Fatal(err)
	}
	fullTok, _, err := st.CreateTokenGrants(
		"operator",
		[]string{"box", "webbox"},
		0,
		`{"box":["browser","computer"],"webbox":["browser","computer"]}`,
	)
	if err != nil {
		t.Fatal(err)
	}

	srv := relay.New(st, nil)
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)

	// Invalid browser origin fails fast in agent.New.
	if _, err := agent.New(agent.Config{
		RelayURL:       httpSrv.URL,
		Name:           "bad",
		Credential:     "fmc_test",
		AllowedRoots:   []string{t.TempDir()},
		BrowserOrigins: []string{"file:///etc"},
	}, nil); err == nil {
		t.Fatal("agent.New accepted file:// browser origin")
	}

	_, credBox, err := agent.EnrollRemote(context.Background(), httpSrv.URL, codeBox, "box")
	if err != nil {
		t.Fatal(err)
	}
	startAgentConfig(t, agent.Config{
		RelayURL:     httpSrv.URL,
		Name:         "box",
		Credential:   credBox,
		AllowedRoots: []string{t.TempDir()},
	})

	_, credWeb, err := agent.EnrollRemote(context.Background(), httpSrv.URL, codeWeb, "webbox")
	if err != nil {
		t.Fatal(err)
	}
	startAgentConfig(t, agent.Config{
		RelayURL:       httpSrv.URL,
		Name:           "webbox",
		Credential:     credWeb,
		AllowedRoots:   []string{t.TempDir()},
		BrowserOrigins: []string{"http://127.0.0.1:3000"},
		ComputerUse:    true,
	})

	t.Run("capability_enforcement", func(t *testing.T) {
		ro := connectMCP(t, httpSrv.URL, readOnlyTok)
		defer ro.Close()

		for _, tc := range []struct {
			tool string
			args map[string]any
		}{
			{"browser", map[string]any{"machine": "box", "action": "snapshot"}},
			{"computer_screenshot", map[string]any{"machine": "box"}},
			{"computer_action", map[string]any{"machine": "box", "action": "click", "x": 10, "y": 20}},
		} {
			_, err := callErr(t, ro, tc.tool, tc.args)
			if err == nil {
				t.Fatalf("read-only token allowed %s", tc.tool)
			}
			if strings.Contains(err.Error(), "disabled") {
				t.Fatalf("%s reached agent without capability grant: %v", tc.tool, err)
			}
		}

		bo := connectMCP(t, httpSrv.URL, browserOnlyTok)
		defer bo.Close()
		if _, err := callErr(t, bo, "computer_screenshot", map[string]any{"machine": "box"}); err == nil || strings.Contains(err.Error(), "disabled") {
			t.Fatalf("browser-only token computer_screenshot err = %v, want relay capability denial", err)
		}
		if _, err := callErr(t, bo, "computer_action", map[string]any{"machine": "box", "action": "click", "x": 1, "y": 1}); err == nil || strings.Contains(err.Error(), "disabled") {
			t.Fatalf("browser-only token computer_action err = %v, want relay capability denial", err)
		}
	})

	sess := connectMCP(t, httpSrv.URL, fullTok)
	defer sess.Close()

	t.Run("disabled_and_audit_redaction", func(t *testing.T) {
		_, err := callErr(t, sess, "browser", map[string]any{
			"machine": "box",
			"action":  "goto",
			"url":     "https://example.com/login?token=supersecret123#frag-secret",
			"text":    "my-fill-secret",
		})
		if err == nil || !strings.Contains(err.Error(), "browser tool is disabled") {
			t.Fatalf("disabled browser err = %v", err)
		}

		_, err = callErr(t, sess, "computer_screenshot", map[string]any{"machine": "box"})
		if err == nil || !strings.Contains(err.Error(), "computer use is disabled") {
			t.Fatalf("disabled computer_screenshot err = %v", err)
		}

		_, err = callErr(t, sess, "computer_action", map[string]any{
			"machine": "box",
			"action":  "type",
			"text":    "typed-desktop-secret",
		})
		if err == nil || !strings.Contains(err.Error(), "computer use is disabled") {
			t.Fatalf("disabled computer_action err = %v", err)
		}

		rows, err := st.ListAudit(store.AuditFilter{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		var sawBrowser, sawShot, sawAction bool
		for _, row := range rows {
			for _, secret := range []string{"supersecret123", "frag-secret", "my-fill-secret", "typed-desktop-secret"} {
				if strings.Contains(row.Args, secret) || strings.Contains(row.Error, secret) {
					t.Fatalf("audit leaked %q in tool=%s args=%s err=%s", secret, row.Tool, row.Args, row.Error)
				}
			}
			if row.Tool == "browser" && row.Machine == "box" && row.TokenName == "operator" {
				if !strings.Contains(row.Args, `"text":"[redacted]"`) || !strings.Contains(row.Args, `https://example.com/login?[redacted]`) {
					t.Fatalf("unexpected browser audit args: %s", row.Args)
				}
				sawBrowser = true
			}
			if row.Tool == "computer_screenshot" && row.Machine == "box" && row.TokenName == "operator" {
				sawShot = true
			}
			if row.Tool == "computer_action" && row.Machine == "box" && row.TokenName == "operator" {
				if !strings.Contains(row.Args, `"text":"[redacted]"`) {
					t.Fatalf("unexpected computer_action audit args: %s", row.Args)
				}
				sawAction = true
			}
		}
		if !sawBrowser || !sawShot || !sawAction {
			t.Fatalf("missing audit rows: browser=%v shot=%v action=%v", sawBrowser, sawShot, sawAction)
		}
	})

	t.Run("enabled_agent_validation", func(t *testing.T) {
		_, err := callErr(t, sess, "browser", map[string]any{
			"machine": "webbox",
			"action":  "goto",
			"url":     "http://evil.example/cb?code=oauth-secret-999",
		})
		if err == nil || !strings.Contains(err.Error(), "not in browser_origins") {
			t.Fatalf("disallowed origin err = %v, want origin rejection", err)
		}

		_, err = callErr(t, sess, "browser", map[string]any{
			"machine": "webbox",
			"action":  "eval",
		})
		if err == nil || !strings.Contains(err.Error(), "unknown browser action") {
			t.Fatalf("eval action err = %v", err)
		}

		closed := callOK(t, sess, "browser", map[string]any{
			"machine": "webbox",
			"action":  "close",
		})
		if closed != "browser closed" {
			t.Fatalf("browser close = %q", closed)
		}

		_, err = callErr(t, sess, "computer_screenshot", map[string]any{
			"machine": "webbox",
			"display": -1,
		})
		if err == nil || !strings.Contains(err.Error(), "display must be >= 0") {
			t.Fatalf("invalid display err = %v", err)
		}

		_, err = callErr(t, sess, "computer_action", map[string]any{
			"machine": "webbox",
			"action":  "explode",
		})
		if err == nil || !strings.Contains(err.Error(), "unsupported computer action") {
			t.Fatalf("invalid computer action err = %v", err)
		}

		rows, err := st.ListAudit(store.AuditFilter{Limit: 20, Machine: "webbox"})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if strings.Contains(row.Args, "oauth-secret-999") || strings.Contains(row.Error, "oauth-secret-999") {
				t.Fatalf("audit leaked query secret on webbox: %s", row.Args)
			}
		}
	})
}

func startAgentConfig(t *testing.T, cfg agent.Config) {
	t.Helper()
	ag, err := agent.New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = ag.Run(ctx) }()
	select {
	case <-ag.Ready():
	case <-time.After(5 * time.Second):
		t.Fatalf("agent %s did not connect", cfg.Name)
	}
}
