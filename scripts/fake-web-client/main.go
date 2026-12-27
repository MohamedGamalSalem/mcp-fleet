// Command fake-web-client behaves like a hosted MCP connector.
// It discovers the relay from a 401, registers over HTTPS with a redirect
// on another origin, submits the real approval page in Chrome, then calls tools.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	relay := flag.String("relay", "", "relay origin, such as https://localhost:8443")
	caFile := flag.String("ca", "", "PEM file for the relay and callback CA")
	callback := flag.String("callback", "", "https redirect URI on another origin")
	listen := flag.String("listen", "127.0.0.1:9099", "plain HTTP address Caddy proxies the callback to")
	approval := flag.String("approval", "", "one-time approval code or - for stdin")
	machine := flag.String("machine", "laptop", "machine to grant read on")
	tokenFile := flag.String("token-file", "", "write the access token here before refresh")
	flag.Parse()
	if *approval == "-" {
		line, err := io.ReadAll(io.LimitReader(os.Stdin, 1024))
		if err != nil {
			fatal(fmt.Errorf("reading approval from stdin"))
		}
		*approval = strings.TrimSpace(string(line))
	}
	if *relay == "" || *caFile == "" || *callback == "" || *approval == "" {
		fmt.Fprintln(os.Stderr, "relay, ca, callback, and approval are required")
		os.Exit(2)
	}
	client, err := httpClient(*caFile)
	if err != nil {
		fatal(err)
	}
	codeCh := make(chan url.Values, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		codeCh <- r.URL.Query()
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("callback ok"))
	})
	srv := &http.Server{Addr: *listen, Handler: mux}
	go func() { _ = srv.ListenAndServe() }()
	defer srv.Close()

	resource := strings.TrimRight(*relay, "/") + "/mcp"
	status, www, err := probe(client, resource)
	if err != nil {
		fatal(err)
	}
	if status != http.StatusUnauthorized || !strings.Contains(www, "resource_metadata=") {
		fatal(fmt.Errorf("expected 401 with resource_metadata, got %d %q", status, www))
	}
	metaURL := headerParam(www, "resource_metadata")
	var prm struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
	}
	if err := getJSON(client, metaURL, &prm); err != nil {
		fatal(err)
	}
	if prm.Resource != resource || len(prm.AuthorizationServers) != 1 {
		fatal(fmt.Errorf("protected resource metadata %+v", prm))
	}
	var asm struct {
		Issuer                            string   `json:"issuer"`
		AuthorizationEndpoint             string   `json:"authorization_endpoint"`
		TokenEndpoint                     string   `json:"token_endpoint"`
		RegistrationEndpoint              string   `json:"registration_endpoint"`
		CodeChallengeMethodsSupported     []string `json:"code_challenge_methods_supported"`
		AuthorizationResponseIssSupported bool     `json:"authorization_response_iss_parameter_supported"`
	}
	if err := getJSON(client, strings.TrimRight(prm.AuthorizationServers[0], "/")+"/.well-known/oauth-authorization-server", &asm); err != nil {
		fatal(err)
	}
	if asm.Issuer != prm.AuthorizationServers[0] || !contains(asm.CodeChallengeMethodsSupported, "S256") || !asm.AuthorizationResponseIssSupported {
		fatal(fmt.Errorf("authorization server metadata %+v", asm))
	}

	regBody, _ := json.Marshal(map[string]any{
		"client_name":                "chatgpt.example",
		"redirect_uris":              []string{*callback},
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
	})
	regRes, err := client.Post(asm.RegistrationEndpoint, "application/json", strings.NewReader(string(regBody)))
	if err != nil {
		fatal(err)
	}
	var reg map[string]any
	if err := json.NewDecoder(regRes.Body).Decode(&reg); err != nil {
		fatal(err)
	}
	regRes.Body.Close()
	if regRes.StatusCode != http.StatusCreated {
		fatal(fmt.Errorf("register %d", regRes.StatusCode))
	}
	clientID, _ := reg["client_id"].(string)
	verifier := randomVerifier()
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {*callback},
		"code_challenge":        {s256(verifier)},
		"code_challenge_method": {"S256"},
		"resource":              {resource},
		"scope":                 {"fleet"},
		"state":                 {"web"},
	}
	authURL := asm.AuthorizationEndpoint + "?" + q.Encode()
	query, err := approveInBrowser(authURL, *approval, *machine, *caFile, codeCh)
	if err != nil {
		fatal(err)
	}
	if query.Get("state") != "web" || query.Get("iss") == "" || query.Get("code") == "" {
		fatal(fmt.Errorf("invalid callback parameters"))
	}
	tok, err := token(client, asm.TokenEndpoint, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {query.Get("code")},
		"redirect_uri":  {*callback},
		"client_id":     {clientID},
		"code_verifier": {verifier},
		"resource":      {resource},
	})
	if err != nil {
		fatal(err)
	}
	access, _ := tok["access_token"].(string)
	refresh, _ := tok["refresh_token"].(string)
	if *tokenFile != "" {
		if err := os.WriteFile(*tokenFile, []byte(access), 0o600); err != nil {
			fatal(err)
		}
	}
	if err := callTools(resource, access, client); err != nil {
		fatal(err)
	}
	if err := runInspector(resource, access, *caFile); err != nil {
		fatal(fmt.Errorf("mcp inspector: %w", err))
	}
	rotated, err := token(client, asm.TokenEndpoint, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
		"client_id":     {clientID},
		"resource":      {resource},
	})
	if err != nil {
		fatal(err)
	}
	if rotated["refresh_token"] == refresh || rotated["access_token"] == "" {
		fatal(fmt.Errorf("refresh did not rotate"))
	}
	rev, err := client.PostForm(strings.TrimRight(*relay, "/")+"/revoke", url.Values{
		"token":     {rotated["refresh_token"].(string)},
		"client_id": {clientID},
	})
	if err != nil {
		fatal(err)
	}
	rev.Body.Close()
	if rev.StatusCode != http.StatusOK {
		fatal(fmt.Errorf("revoke %d", rev.StatusCode))
	}
	if err := callTools(resource, rotated["access_token"].(string), client); err == nil {
		fatal(fmt.Errorf("revoked access token was accepted"))
	}
	fmt.Println("fake-web-client ok")
}

func approveInBrowser(authURL, approval, machine, caFile string, codeCh <-chan url.Values) (url.Values, error) {
	// Trust the local Caddy CA only in a disposable Linux Chromium home.
	// Releases of Chromium use either the legacy or the XDG NSS location.
	home, err := os.MkdirTemp("", "fleet-connector-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)
	for _, dir := range []string{".pki/nssdb", ".local/share/pki/nssdb"} {
		db := filepath.Join(home, dir)
		if err = os.MkdirAll(db, 0700); err != nil {
			return nil, err
		}
		if err = exec.Command("certutil", "-N", "-d", "sql:"+db, "--empty-password").Run(); err != nil {
			return nil, fmt.Errorf("create test NSS database: %w", err)
		}
		if err = exec.Command("certutil", "-A", "-d", "sql:"+db, "-n", "Fleet test CA", "-t", "C,,", "-i", caFile).Run(); err != nil {
			return nil, fmt.Errorf("trust test CA: %w", err)
		}
	}
	var last error
	for attempt := 1; attempt <= 2; attempt++ {
		query, err := approveOnce(authURL, approval, machine, home, codeCh)
		if err == nil {
			return query, nil
		}
		last = err
		if attempt == 1 && strings.Contains(err.Error(), "websocket url timeout") {
			fmt.Fprintf(os.Stderr, "browser start attempt %d: %v\n", attempt, err)
			continue
		}
		return nil, err
	}
	return nil, last
}

func approveOnce(authURL, approval, machine, home string, codeCh <-chan url.Values) (url.Values, error) {
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Env("HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, ".local/share"), "XDG_CONFIG_HOME="+filepath.Join(home, ".config")),
		chromedp.Flag("headless", true),
		// Resolve the test callback only in this browser, without editing /etc/hosts.
		chromedp.Flag("host-resolver-rules", "MAP chatgpt.example 127.0.0.1"),
		// Both test servers are local, even on machines with an HTTPS proxy.
		chromedp.Flag("no-proxy-server", true),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.WSURLReadTimeout(45*time.Second),
	)
	// Use the same sandbox-capable browser as the passkey test. Automatic
	// discovery can prefer an unpackaged headless shell on hosted runners.
	if chrome := os.Getenv("CHROME_BIN"); chrome != "" {
		opts = append(opts, chromedp.ExecPath(chrome))
	}
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), opts...)
	defer allocCancel()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 70*time.Second)
	defer cancel()
	var html string
	keep := machine + ":read"
	script := fmt.Sprintf(`(() => {
		const code = document.querySelector('input[name="code"]');
		if (!code) return "missing code field";
		code.value = %q;
		const grants = Array.from(document.querySelectorAll('input[name="grant"]'));
		const values = grants.map((el) => el.value);
		const want = values.includes(%q) ? %q : (values.find((v) => v.endsWith(":read")) || "");
		if (!want) return "missing grant checkbox: " + values.join(",");
		grants.forEach((el) => { el.checked = el.value === want; });
		code.form.submit();
		return "submitted";
	})()`, approval, keep, keep)
	runErr := make(chan error, 1)
	go func() {
		var result string
		err := chromedp.Run(ctx,
			chromedp.Navigate(authURL),
			chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
			chromedp.OuterHTML("html", &html, chromedp.ByQuery),
			chromedp.Evaluate(script, &result),
		)
		if err == nil && result != "submitted" {
			err = fmt.Errorf("browser submit: %s", result)
		}
		runErr <- err
	}()
	select {
	case query := <-codeCh:
		if !strings.Contains(html, `name="code"`) || !strings.Contains(html, `name="grant"`) {
			return nil, fmt.Errorf("approval page did not contain the expected form")
		}
		return query, nil
	case err := <-runErr:
		select {
		case query := <-codeCh:
			return query, nil
		case <-time.After(5 * time.Second):
			if err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("callback did not arrive")
		}
	case <-time.After(65 * time.Second):
		return nil, fmt.Errorf("callback did not arrive")
	}
}

func callTools(resource, access string, base *http.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := mcp.NewClient(&mcp.Implementation{Name: "fake-web", Version: "0"}, nil)
	session, err := c.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   resource,
		HTTPClient: bearerClient(base, access),
	}, nil)
	if err != nil {
		return err
	}
	defer session.Close()
	if _, err := session.ListTools(ctx, nil); err != nil {
		return err
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_machines", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		return fmt.Errorf("list_machines failed: %v", err)
	}
	denied, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "run_command", Arguments: map[string]any{
		"machine": "laptop", "command": "echo no",
	}})
	if err != nil {
		return err
	}
	if !denied.IsError || !strings.Contains(textOf(denied), "shell") {
		return fmt.Errorf("shell was not denied")
	}
	return nil
}

func textOf(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

func probe(client *http.Client, resource string) (int, string, error) {
	req, err := http.NewRequest(http.MethodPost, resource, strings.NewReader(`{}`))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	res.Body.Close()
	return res.StatusCode, res.Header.Get("WWW-Authenticate"), nil
}

func headerParam(header, name string) string {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		part = strings.TrimPrefix(part, "Bearer ")
		key, val, ok := strings.Cut(part, "=")
		if ok && strings.TrimSpace(key) == name {
			return strings.Trim(val, `"`)
		}
	}
	return ""
}

func getJSON(client *http.Client, raw string, dest any) error {
	res, err := client.Get(raw)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("metadata request failed with status %d", res.StatusCode)
	}
	return json.NewDecoder(res.Body).Decode(dest)
}

func token(client *http.Client, endpoint string, form url.Values) (map[string]any, error) {
	res, err := client.PostForm(endpoint, form)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token %d", res.StatusCode)
	}
	return out, nil
}

func httpClient(caFile string) (*http.Client, error) {
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("no certificates in %s", caFile)
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}, nil
}

func bearerClient(base *http.Client, token string) *http.Client {
	baseTransport := base.Transport
	return &http.Client{Transport: rt(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer "+token)
		return baseTransport.RoundTrip(r)
	})}
}

type rt func(*http.Request) (*http.Response, error)

func (f rt) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func s256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func randomVerifier() string {
	buf := make([]byte, 32)
	_, _ = rand.Read(buf)
	return base64.RawURLEncoding.EncodeToString(buf)
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func runInspector(resource, access, caFile string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// Keep credentials out of npm's command arguments and debug log.
	cmd := exec.CommandContext(ctx, "npx", "-y", "--package=@modelcontextprotocol/inspector@2.21.0", "--call",
		`NODE_EXTRA_CA_CERTS="$FLEET_TEST_CA" mcp-inspector --cli "$FLEET_TEST_RESOURCE" --method tools/list --transport http --header "Authorization: Bearer $FLEET_TEST_ACCESS"`)
	cmd.Env = append(os.Environ(), "FLEET_TEST_CA="+caFile, "FLEET_TEST_RESOURCE="+resource, "FLEET_TEST_ACCESS="+access)
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("inspector execution: %w", err)
	}
	if !strings.Contains(string(out), "list_machines") {
		return fmt.Errorf("inspector output missing tools")
	}
	fmt.Println("mcp inspector ok")
	return nil
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
