package agent

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseBrowserOrigins(t *testing.T) {
	got, err := ParseBrowserOrigins(nil)
	if err != nil || got != nil {
		t.Fatalf("ParseBrowserOrigins(nil) = (%v, %v), want (nil, nil)", got, err)
	}
	got, err = ParseBrowserOrigins([]string{})
	if err != nil || got != nil {
		t.Fatalf("ParseBrowserOrigins([]) = (%v, %v), want (nil, nil)", got, err)
	}

	valid, err := ParseBrowserOrigins([]string{
		"http://Example.COM:80/",
		"https://EXAMPLE.com:443",
		"http://example.com",
		"http://127.0.0.1:3000",
		"https://[::1]:443/",
		"http://[0:0::1]:8080",
		"https://app.internal:8443",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{
		"http://example.com",
		"https://example.com",
		"http://127.0.0.1:3000",
		"https://[::1]",
		"http://[::1]:8080",
		"https://app.internal:8443",
	}
	if len(valid) != len(want) {
		t.Fatalf("len = %d (%v), want %d (%v)", len(valid), valid, len(want), want)
	}
	for i := range want {
		if valid[i] != want[i] {
			t.Errorf("valid[%d] = %q, want %q", i, valid[i], want[i])
		}
	}

	invalid := []string{
		"",
		"   ",
		" https://example.com",
		"example.com",
		"file:///etc/passwd",
		"ftp://example.com",
		"javascript:alert(1)",
		"ws://example.com:8080",
		"http://*.example.com",
		"https://example.com:*",
		"https://example.com/path",
		"https://example.com/a/b",
		"https://example.com?x=1",
		"https://example.com?",
		"https://example.com#frag",
		"https://example.com#",
		"https://user@example.com",
		"https://user:pass@example.com",
		"http://example.com:",
		"http://example.com:0",
		"http://example.com:65536",
		"http://example.com:abc",
		"http://example.com:-80",
		"http://[::1",
		"http://allowed.com\\@evil.com",
	}
	for _, raw := range invalid {
		if origins, err := ParseBrowserOrigins([]string{raw}); err == nil {
			t.Errorf("ParseBrowserOrigins(%q) unexpectedly succeeded: %v", raw, origins)
		}
	}
}

func TestBrowserProxyHTTPAndRedirect(t *testing.T) {
	var disallowedHits atomic.Int32
	disallowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		disallowedHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "secret")
	}))
	defer disallowed.Close()

	var leakedProxyAuth atomic.Bool
	allowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			leakedProxyAuth.Store(true)
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, disallowed.URL+"/secret", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "hello-allowed")
	}))
	defer allowed.Close()

	p, err := newBrowserProxy([]string{allowed.URL})
	if err != nil {
		t.Fatalf("newBrowserProxy: %v", err)
	}
	defer p.Close()

	proxyURLNoAuth, _ := url.Parse(p.URL())
	proxyURLBadAuth, _ := url.Parse(p.URL())
	proxyURLBadAuth.User = url.UserPassword(p.username, "wrong-password")
	proxyURLGoodAuth, _ := url.Parse(p.URL())
	proxyURLGoodAuth.User = url.UserPassword(p.username, p.password)

	newClient := func(pu *url.URL) *http.Client {
		return &http.Client{
			Transport: &http.Transport{
				Proxy: http.ProxyURL(pu),
			},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}

	// 1. Missing Proxy-Authorization -> 407.
	resp, err := newClient(proxyURLNoAuth).Get(allowed.URL + "/ok")
	if err != nil {
		t.Fatalf("missing auth request error: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("missing auth status = %d, want 407", resp.StatusCode)
	}

	// 2. Bad Proxy-Authorization -> 407.
	resp, err = newClient(proxyURLBadAuth).Get(allowed.URL + "/ok")
	if err != nil {
		t.Fatalf("bad auth request error: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("bad auth status = %d, want 407", resp.StatusCode)
	}

	// 3. Allowed origin -> 200 and no leaked Proxy-Authorization header.
	client := newClient(proxyURLGoodAuth)
	resp, err = client.Get(allowed.URL + "/ok")
	if err != nil {
		t.Fatalf("allowed request error: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "hello-allowed" {
		t.Fatalf("allowed response = (%d, %q), want (200, hello-allowed)", resp.StatusCode, string(body))
	}
	if leakedProxyAuth.Load() {
		t.Fatal("Proxy-Authorization header was forwarded upstream")
	}

	// 4. Disallowed origin -> 403.
	resp, err = client.Get(disallowed.URL + "/secret")
	if err != nil {
		t.Fatalf("disallowed request error: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("disallowed status = %d, want 403", resp.StatusCode)
	}

	// 5. Redirect from allowed -> disallowed returns 302 untouched, and following
	// the redirect Location through the proxy gets 403.
	resp, err = client.Get(allowed.URL + "/redirect")
	if err != nil {
		t.Fatalf("redirect request error: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("redirect status = %d, want 302", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if loc != disallowed.URL+"/secret" {
		t.Fatalf("Location = %q, want %q", loc, disallowed.URL+"/secret")
	}

	resp, err = client.Get(loc)
	if err != nil {
		t.Fatalf("follow redirect request error: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("follow redirect status = %d, want 403", resp.StatusCode)
	}

	if disallowedHits.Load() != 0 {
		t.Fatalf("disallowed server was hit %d times, want 0", disallowedHits.Load())
	}
}

func TestBrowserProxyConnectHTTPS(t *testing.T) {
	var disallowedHits atomic.Int32
	disallowedTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		disallowedHits.Add(1)
		_, _ = io.WriteString(w, "nope")
	}))
	defer disallowedTLS.Close()

	allowedTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "tls-ok")
	}))
	defer allowedTLS.Close()

	p, err := newBrowserProxy([]string{allowedTLS.URL})
	if err != nil {
		t.Fatalf("newBrowserProxy: %v", err)
	}
	defer p.Close()

	proxyURL, _ := url.Parse(p.URL())
	proxyURL.User = url.UserPassword(p.username, p.password)

	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	// Allowed HTTPS origin via CONNECT succeeds.
	resp, err := client.Get(allowedTLS.URL + "/hello")
	if err != nil {
		t.Fatalf("allowed CONNECT failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "tls-ok" {
		t.Fatalf("allowed CONNECT = (%d, %q), want (200, tls-ok)", resp.StatusCode, string(body))
	}

	// Disallowed HTTPS origin via CONNECT gets 403.
	disallowedHost := strings.TrimPrefix(disallowedTLS.URL, "https://")
	statusCode := rawConnectStatus(t, p.ln.Addr().String(), disallowedHost, p.username, p.password)
	if statusCode != http.StatusForbidden {
		t.Fatalf("disallowed CONNECT status = %d, want 403", statusCode)
	}

	// Missing auth on CONNECT gets 407.
	allowedHost := strings.TrimPrefix(allowedTLS.URL, "https://")
	statusCode = rawConnectStatus(t, p.ln.Addr().String(), allowedHost, "", "")
	if statusCode != http.StatusProxyAuthRequired {
		t.Fatalf("unauth CONNECT status = %d, want 407", statusCode)
	}

	if disallowedHits.Load() != 0 {
		t.Fatalf("disallowed TLS server was hit %d times, want 0", disallowedHits.Load())
	}
}

func rawConnectStatus(t *testing.T, proxyAddr, targetHostPort, user, pass string) int {
	t.Helper()
	conn, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer conn.Close()

	var req strings.Builder
	req.WriteString("CONNECT " + targetHostPort + " HTTP/1.1\r\n")
	req.WriteString("Host: " + targetHostPort + "\r\n")
	if user != "" || pass != "" {
		tok := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
		req.WriteString("Proxy-Authorization: Basic " + tok + "\r\n")
	}
	req.WriteString("\r\n")
	if _, err := io.WriteString(conn, req.String()); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatalf("read CONNECT response: %v", err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestBrowserProxyPrivateIPProtection(t *testing.T) {
	cases := []struct {
		originHost string
		ip         string
		want       bool
	}{
		{"example.com", "93.184.216.34", true},
		{"example.com", "2606:2800:220:1:248:1893:25c8:1946", true},
		{"example.com", "127.0.0.1", false},
		{"example.com", "::1", false},
		{"example.com", "::ffff:127.0.0.1", false},
		{"example.com", "169.254.169.254", false},
		{"example.com", "fe80::1", false},
		{"example.com", "10.0.0.1", false},
		{"example.com", "172.16.0.1", false},
		{"example.com", "192.168.1.1", false},
		{"example.com", "fc00::1", false},
		{"example.com", "0.0.0.0", false},
		{"example.com", "0.0.0.1", false},
		{"example.com", "::", false},
		{"example.com", "224.0.0.1", false},
		{"example.com", "100.64.0.1", false},
		{"example.com", "100.100.100.200", false},
		{"example.com", "192.0.0.1", false},
		{"example.com", "198.18.0.1", false},
		{"example.com", "240.0.0.1", false},
		{"example.com", "255.255.255.255", false},
		{"example.com", "64:ff9b::1", false},
		{"example.com", "64:ff9b:1::1", false},
		{"example.com", "100::1", false},
		{"example.com", "2001::1", false},
		{"example.com", "2002::1", false},
		{"localhost", "127.0.0.1", true},
		{"localhost", "::1", true},
		{"localhost", "169.254.169.254", false},
		{"localhost", "10.0.0.1", false},
		{"127.0.0.1", "127.0.0.1", true},
		{"127.0.0.1", "127.0.0.2", false},
		{"127.0.0.1", "169.254.169.254", false},
		{"::1", "::1", true},
		{"10.0.0.5", "10.0.0.5", true},
		{"10.0.0.5", "10.0.0.6", false},
		{"100.64.0.42", "100.64.0.42", true},
		{"100.64.0.42", "100.64.0.43", false},
	}
	for _, tc := range cases {
		addr := netip.MustParseAddr(tc.ip)
		if got := allowResolvedIP(tc.originHost, addr); got != tc.want {
			t.Errorf("allowResolvedIP(%q, %s) = %v, want %v", tc.originHost, tc.ip, got, tc.want)
		}
	}

	// End-to-end DNS rebinding check through the proxy.
	p, err := newBrowserProxy([]string{"http://rebind.example:8080"})
	if err != nil {
		t.Fatalf("newBrowserProxy: %v", err)
	}
	defer p.Close()

	blockedIPs := []string{"127.0.0.1", "169.254.169.254", "10.0.0.1", "100.100.100.200", "64:ff9b::1"}
	proxyURL, _ := url.Parse(p.URL())
	proxyURL.User = url.UserPassword(p.username, p.password)
	client := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
	}

	for _, ip := range blockedIPs {
		p.lookupIP = func(ctx context.Context, host string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP(ip)}}, nil
		}
		resp, err := client.Get("http://rebind.example:8080/")
		if err != nil {
			t.Fatalf("rebind %s request error: %v", ip, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("rebind %s status = %d, want 403", ip, resp.StatusCode)
		}
	}
}

func TestBrowserCanonicalOriginNoCredentialLeak(t *testing.T) {
	secret := "s3cr3t-cred-xyz"
	queryTok := "tok-leak-999"
	malformed := []string{
		"http://user:" + secret + "@example.com:badport/?token=" + queryTok,
		"http://user:" + secret + "@example.com/\x7f?token=" + queryTok,
	}
	for _, raw := range malformed {
		_, _, _, _, err := canonicalOrigin(raw)
		if err == nil {
			t.Fatalf("canonicalOrigin(%q) unexpectedly succeeded", raw)
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), queryTok) {
			t.Fatalf("canonicalOrigin leaked sensitive URL content in error: %q", err.Error())
		}
	}
}
