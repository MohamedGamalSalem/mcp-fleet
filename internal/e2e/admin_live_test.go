//go:build e2e

package e2e

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/version"
)

func TestAdminDashboard(t *testing.T) {
	if os.Getenv("FLEET_E2E_ADMIN_CODE") == "" {
		t.Skip("FLEET_E2E_ADMIN_CODE is set by the admin section of scripts/e2e.sh")
	}
	base := strings.TrimRight(env(t, "FLEET_E2E_URL"), "/")
	token := env(t, "FLEET_E2E_TOKEN")
	code := env(t, "FLEET_E2E_ADMIN_CODE")
	work := env(t, "FLEET_E2E_WORK")
	ctx := context.Background()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 20 * time.Second, Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			r.Header.Set("Origin", base)
		}
		return http.DefaultTransport.RoundTrip(r)
	})}

	loginPage := adminGET(t, client, base+"/admin")
	if !strings.Contains(loginPage, "Sign in") || strings.Contains(loginPage, "cdn.") {
		t.Fatalf("login page %s", loginPage)
	}
	res := adminPOST(t, client, base+"/admin/login", url.Values{"code": {code}}, "")
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusSeeOther {
		t.Fatalf("login status %d", res.StatusCode)
	}
	body := adminGET(t, client, base+"/admin")
	wantOS := runtime.GOOS
	switch wantOS {
	case "darwin":
		wantOS = "macOS"
	case "linux":
		wantOS = "Linux"
	case "windows":
		wantOS = "Windows"
	}
	for _, want := range []string{"laptop", "online", wantOS, runtime.GOARCH, version.Version, "spare", "offline"} {
		if !strings.Contains(body, want) {
			t.Fatalf("devices missing %q\n%s", want, body)
		}
	}
	csrf := between(t, body, `name="csrf" value="`, `"`)

	bad := adminPOST(t, client, base+"/admin/devices/pause", url.Values{"name": {"workstation"}}, "")
	if bad.StatusCode != http.StatusForbidden {
		t.Fatalf("csrf status %d", bad.StatusCode)
	}
	adminPOST(t, client, base+"/admin/devices/pause", url.Values{"csrf": {csrf}, "name": {"workstation"}}, "")
	paused := adminGET(t, client, base+"/admin")
	if !strings.Contains(paused, "paused") {
		t.Fatalf("pause did not show\n%s", paused)
	}

	s := connect(t, ctx, base, token)
	defer s.Close()
	if _, err := callErr(ctx, s, "run_command", map[string]any{"machine": "workstation", "command": "echo should-not-run", "cwd": work}); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("paused tool call: %v", err)
	}
	adminPOST(t, client, base+"/admin/devices/resume", url.Values{"csrf": {csrf}, "name": {"workstation"}}, "")
	if got := call(t, ctx, s, "run_command", map[string]any{"machine": "workstation", "command": "echo fleet-admin-marker", "cwd": work}); !strings.Contains(got, "fleet-admin-marker") {
		t.Fatalf("resumed command %s", got)
	}

	adminPOST(t, client, base+"/admin/devices/rename", url.Values{"csrf": {csrf}, "name": {"spare"}, "new_name": {"spare-2"}}, "")
	renamed := adminGET(t, client, base+"/admin")
	if !strings.Contains(renamed, "spare-2") || strings.Contains(renamed, `value="spare"`) {
		t.Fatalf("rename\n%s", renamed)
	}
	adminPOST(t, client, base+"/admin/devices/revoke", url.Values{"csrf": {csrf}, "name": {"spare-2"}}, "")
	revoked := adminGET(t, client, base+"/admin")
	if !strings.Contains(revoked, "revoked") {
		t.Fatalf("revoke\n%s", revoked)
	}

	audit := adminGET(t, client, base+"/admin/audit?tool=run_command&machine=workstation")
	if !strings.Contains(audit, "run_command") || !strings.Contains(audit, "workstation") {
		t.Fatalf("audit\n%s", audit)
	}
	css, err := client.Get(base + "/admin/static/admin.css")
	if err != nil {
		t.Fatal(err)
	}
	defer css.Body.Close()
	sheet, _ := io.ReadAll(css.Body)
	if css.StatusCode != http.StatusOK || !strings.Contains(string(sheet), "--accent") {
		t.Fatalf("css %d", css.StatusCode)
	}
}

func adminGET(t *testing.T, client *http.Client, rawURL string) string {
	t.Helper()
	res, err := client.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET %s %d %s", rawURL, res.StatusCode, body)
	}
	return string(body)
}

func adminPOST(t *testing.T, client *http.Client, rawURL string, form url.Values, _ string) *http.Response {
	t.Helper()
	res, err := client.PostForm(rawURL, form)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	if res.StatusCode >= 400 && res.StatusCode != http.StatusForbidden {
		t.Fatalf("POST %s %d", rawURL, res.StatusCode)
	}
	return res
}
