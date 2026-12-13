package agent

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var errBlockedIP = errors.New("destination IP address is not allowed")

type originHostKey struct{}

// ParseBrowserOrigins validates and canonicalizes an allow-list of exact
// http:// or https:// origins. Default ports (:80 for http, :443 for https)
// are stripped, hostnames are lowercased, IPv6 addresses are bracketed, and
// duplicates are removed preserving order.
func ParseBrowserOrigins(origins []string) ([]string, error) {
	if len(origins) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(origins))
	out := make([]string, 0, len(origins))
	for _, raw := range origins {
		if raw == "" || strings.TrimSpace(raw) != raw {
			return nil, fmt.Errorf("invalid browser origin %q", raw)
		}
		// Reject trailing '?' or '#' which net/url can collapse to empty query/fragment.
		if strings.ContainsAny(raw, "?#") {
			return nil, fmt.Errorf("browser origin %q must not include query or fragment", raw)
		}
		u, err := url.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid browser origin %q: %w", raw, err)
		}
		if u.Path != "" && u.Path != "/" {
			return nil, fmt.Errorf("browser origin %q must not include a path", raw)
		}
		if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return nil, fmt.Errorf("browser origin %q must not include query or fragment", raw)
		}
		origin, _, _, _, err := canonicalOrigin(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid browser origin %q: %w", raw, err)
		}
		if _, ok := seen[origin]; ok {
			continue
		}
		seen[origin] = struct{}{}
		out = append(out, origin)
	}
	return out, nil
}

// canonicalOrigin parses an http:// or https:// URL and returns its canonical
// origin (without default ports), normalized hostname (without brackets),
// effective TCP port ("80", "443", or explicit), and lowercase scheme.
func canonicalOrigin(rawURL string) (origin string, host string, port string, scheme string, err error) {
	if rawURL == "" {
		return "", "", "", "", errors.New("URL is required")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			return "", "", "", "", fmt.Errorf("malformed URL: %w", ue.Err)
		}
		return "", "", "", "", errors.New("malformed URL")
	}
	if u.Opaque != "" {
		return "", "", "", "", errors.New("opaque URLs are not allowed")
	}
	scheme = strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", "", "", fmt.Errorf("unsupported scheme %q (only http and https are allowed)", u.Scheme)
	}
	if u.User != nil {
		return "", "", "", "", errors.New("URL userinfo is not allowed")
	}
	rawHost := u.Host
	if rawHost == "" {
		return "", "", "", "", errors.New("missing host")
	}
	if strings.ContainsAny(rawHost, "*\\/@% \t\r\n") {
		return "", "", "", "", fmt.Errorf("invalid host %q", rawHost)
	}

	host, explicitPort, err := splitValidateHostPort(rawHost)
	if err != nil {
		return "", "", "", "", err
	}
	host = strings.ToLower(host)
	if addr, parseErr := netip.ParseAddr(host); parseErr == nil {
		if addr.Zone() != "" {
			return "", "", "", "", errors.New("IPv6 zone identifiers are not allowed")
		}
		host = addr.String()
	}

	defaultPort := "80"
	if scheme == "https" {
		defaultPort = "443"
	}
	port = explicitPort
	if port == "" {
		port = defaultPort
	}

	var hostPort string
	if port == defaultPort {
		if strings.Contains(host, ":") {
			hostPort = "[" + host + "]"
		} else {
			hostPort = host
		}
	} else {
		hostPort = net.JoinHostPort(host, port)
	}
	return scheme + "://" + hostPort, host, port, scheme, nil
}

func splitValidateHostPort(rawHost string) (host, port string, err error) {
	if strings.HasPrefix(rawHost, "[") {
		end := strings.IndexByte(rawHost, ']')
		if end < 0 {
			return "", "", errors.New("unclosed IPv6 bracket")
		}
		host = rawHost[1:end]
		rest := rawHost[end+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") {
				return "", "", fmt.Errorf("invalid host %q", rawHost)
			}
			port = rest[1:]
			if port == "" {
				return "", "", errors.New("empty port")
			}
		}
		if host == "" {
			return "", "", errors.New("empty host")
		}
		if _, parseErr := netip.ParseAddr(host); parseErr != nil {
			return "", "", fmt.Errorf("invalid IPv6 address %q", host)
		}
	} else if strings.Contains(rawHost, ":") {
		h, p, splitErr := net.SplitHostPort(rawHost)
		if splitErr != nil {
			return "", "", splitErr
		}
		if h == "" || p == "" {
			return "", "", errors.New("invalid host:port")
		}
		host, port = h, p
	} else {
		host = rawHost
	}

	if port != "" {
		for i := 0; i < len(port); i++ {
			if port[i] < '0' || port[i] > '9' {
				return "", "", fmt.Errorf("invalid port %q", port)
			}
		}
		n, convErr := strconv.Atoi(port)
		if convErr != nil || n < 1 || n > 65535 {
			return "", "", fmt.Errorf("port out of range: %q", port)
		}
		port = strconv.Itoa(n)
	}
	return host, port, nil
}

var (
	cgnatPrefix        = netip.MustParsePrefix("100.64.0.0/10")
	restrictedPrefixes = []netip.Prefix{
		cgnatPrefix,
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("255.255.255.255/32"),
		netip.MustParsePrefix("64:ff9b::/96"),
		netip.MustParsePrefix("64:ff9b:1::/48"),
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("2001::/32"),
		netip.MustParsePrefix("2002::/16"),
	}
)

func isRestrictedIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return true
	}
	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		addr.IsInterfaceLocalMulticast() {
		return true
	}
	for _, pfx := range restrictedPrefixes {
		if pfx.Contains(addr) {
			return true
		}
	}
	return false
}

// allowResolvedIP checks whether a resolved IP may be dialed for an allowed
// origin host. Loopback and private IPs are rejected unless the operator
// explicitly put localhost or that exact literal IP in browser_origins.
func allowResolvedIP(originHost string, addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return false
	}
	originHost = strings.ToLower(originHost)
	if originHost == "localhost" {
		return addr.IsLoopback()
	}
	if literal, err := netip.ParseAddr(originHost); err == nil {
		literal = literal.Unmap()
		if addr != literal {
			return false
		}
		if literal.IsLoopback() || literal.IsPrivate() || cgnatPrefix.Contains(literal) {
			return true
		}
		return !isRestrictedIP(literal)
	}
	return !isRestrictedIP(addr)
}

// browserProxy is a loopback HTTP/CONNECT proxy that enforces per-process
// Proxy-Authorization, an exact origin allow-list, and DNS-rebinding /
// private-IP blocking.
type browserProxy struct {
	origins   map[string]struct{}
	username  string
	password  string
	authToken string // base64(username + ":" + password)

	ln        net.Listener
	server    *http.Server
	client    *http.Client
	transport *http.Transport
	dialer    *net.Dialer
	lookupIP  func(ctx context.Context, host string) ([]net.IPAddr, error)

	mu          sync.Mutex
	closed      bool
	activeConns map[net.Conn]struct{}
	wg          sync.WaitGroup
}

func newBrowserProxy(origins []string) (*browserProxy, error) {
	parsed, err := ParseBrowserOrigins(origins)
	if err != nil {
		return nil, err
	}
	if len(parsed) == 0 {
		return nil, errors.New("browser proxy requires at least one allowed origin")
	}
	user, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	pass, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}

	allowed := make(map[string]struct{}, len(parsed))
	for _, o := range parsed {
		allowed[o] = struct{}{}
	}

	p := &browserProxy{
		origins:     allowed,
		username:    user,
		password:    pass,
		authToken:   base64.StdEncoding.EncodeToString([]byte(user + ":" + pass)),
		ln:          ln,
		dialer:      &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second},
		lookupIP:    net.DefaultResolver.LookupIPAddr,
		activeConns: make(map[net.Conn]struct{}),
	}
	p.transport = &http.Transport{
		Proxy:              nil,
		DisableCompression: true,
		IdleConnTimeout:    30 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			originHost := host
			if v, ok := ctx.Value(originHostKey{}).(string); ok && v != "" {
				originHost = v
			}
			return p.resolveAndDial(ctx, originHost, port)
		},
	}
	// Never follow redirects inside the proxy so every 3xx hop returns to
	// Chromium and is re-checked against the allow-list.
	p.client = &http.Client{
		Transport: p.transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	p.server = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 15 * time.Second,
	}

	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		_ = p.server.Serve(ln)
	}()
	return p, nil
}

func (p *browserProxy) URL() string {
	return "http://" + p.ln.Addr().String()
}

func (p *browserProxy) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	conns := make([]net.Conn, 0, len(p.activeConns))
	for c := range p.activeConns {
		conns = append(conns, c)
	}
	p.mu.Unlock()

	err := p.server.Close()
	p.transport.CloseIdleConnections()
	for _, c := range conns {
		_ = c.Close()
	}
	p.wg.Wait()
	return err
}

func (p *browserProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !p.authorized(r.Header.Get("Proxy-Authorization")) {
		w.Header().Set("Proxy-Authenticate", `Basic realm="fleet-browser"`)
		http.Error(w, "proxy authentication required", http.StatusProxyAuthRequired)
		return
	}
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	p.handleHTTP(w, r)
}

func (p *browserProxy) authorized(header string) bool {
	if len(header) <= 6 || !strings.EqualFold(header[:6], "basic ") {
		return false
	}
	tok := strings.TrimSpace(header[6:])
	return subtle.ConstantTimeCompare([]byte(tok), []byte(p.authToken)) == 1
}

func (p *browserProxy) isAllowedOrigin(origin string) bool {
	_, ok := p.origins[origin]
	return ok
}

func (p *browserProxy) handleHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL == nil || r.URL.Scheme == "" {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	origin, host, _, scheme, err := canonicalOrigin(r.URL.String())
	if err != nil || scheme != "http" || !p.isAllowedOrigin(origin) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	if r.Host != "" {
		hostOrigin, _, _, _, herr := canonicalOrigin("http://" + r.Host)
		if herr != nil || hostOrigin != origin {
			http.Error(w, "origin not allowed", http.StatusForbidden)
			return
		}
	}

	ctx := context.WithValue(r.Context(), originHostKey{}, host)
	outReq := r.Clone(ctx)
	outReq.RequestURI = ""
	stripHopHeaders(outReq.Header)

	resp, err := p.client.Do(outReq)
	if err != nil {
		if errors.Is(err, errBlockedIP) {
			http.Error(w, "destination IP not allowed", http.StatusForbidden)
			return
		}
		http.Error(w, "upstream request failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	dst := w.Header()
	copyHeaders(dst, resp.Header)
	stripHopHeaders(dst)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (p *browserProxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	if r.URL != nil && r.URL.Host != "" && r.URL.Host != r.Host {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	// CONNECT targets must carry an explicit host:port.
	if _, _, err := net.SplitHostPort(r.Host); err != nil {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	origin, host, port, _, err := canonicalOrigin("https://" + r.Host)
	if err != nil || !p.isAllowedOrigin(origin) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}

	targetConn, err := p.resolveAndDial(r.Context(), host, port)
	if err != nil {
		if errors.Is(err, errBlockedIP) {
			http.Error(w, "destination IP not allowed", http.StatusForbidden)
			return
		}
		http.Error(w, "upstream dial failed", http.StatusBadGateway)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = targetConn.Close()
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}
	clientConn, rw, err := hj.Hijack()
	if err != nil {
		_ = targetConn.Close()
		return
	}

	if !p.trackConns(clientConn, targetConn) {
		_ = clientConn.Close()
		_ = targetConn.Close()
		return
	}

	if _, err := io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		p.untrackConns(clientConn, targetConn)
		_ = clientConn.Close()
		_ = targetConn.Close()
		p.wg.Done()
		return
	}

	go func() {
		defer p.wg.Done()
		defer func() {
			p.untrackConns(clientConn, targetConn)
			_ = clientConn.Close()
			_ = targetConn.Close()
		}()

		clientReader := bufferedConnReader(rw, clientConn)
		done := make(chan struct{}, 2)
		go func() {
			_, _ = io.Copy(targetConn, clientReader)
			done <- struct{}{}
		}()
		go func() {
			_, _ = io.Copy(clientConn, targetConn)
			done <- struct{}{}
		}()
		<-done
		// Close both sides to unblock the peer copy immediately.
		_ = clientConn.Close()
		_ = targetConn.Close()
		<-done
	}()
}

func bufferedConnReader(rw *bufio.ReadWriter, c net.Conn) io.Reader {
	if rw == nil || rw.Reader == nil {
		return c
	}
	if n := rw.Reader.Buffered(); n > 0 {
		return io.MultiReader(io.LimitReader(rw.Reader, int64(n)), c)
	}
	return c
}

func (p *browserProxy) trackConns(conns ...net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	p.wg.Add(1)
	for _, c := range conns {
		p.activeConns[c] = struct{}{}
	}
	return true
}

func (p *browserProxy) untrackConns(conns ...net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range conns {
		delete(p.activeConns, c)
	}
}

func (p *browserProxy) resolveAndDial(ctx context.Context, host, port string) (net.Conn, error) {
	var addrs []netip.Addr
	if literal, err := netip.ParseAddr(host); err == nil {
		if !allowResolvedIP(host, literal) {
			return nil, errBlockedIP
		}
		addrs = []netip.Addr{literal.Unmap()}
	} else {
		ips, err := p.lookupIP(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("no IP addresses resolved for %q", host)
		}
		addrs = make([]netip.Addr, 0, len(ips))
		for _, ip := range ips {
			addr, ok := netip.AddrFromSlice(ip.IP)
			if !ok || !allowResolvedIP(host, addr) {
				return nil, errBlockedIP
			}
			addrs = append(addrs, addr.Unmap())
		}
	}

	var lastErr error
	for _, addr := range addrs {
		conn, err := p.dialer.DialContext(ctx, "tcp", net.JoinHostPort(addr.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("dial failed")
	}
	return nil, lastErr
}

var hopHeaders = []string{
	"Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Proxy-Connection",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
}

func stripHopHeaders(h http.Header) {
	for _, v := range h.Values("Connection") {
		for _, f := range strings.Split(v, ",") {
			if f = strings.TrimSpace(f); f != "" {
				h.Del(f)
			}
		}
	}
	for _, k := range hopHeaders {
		h.Del(k)
	}
}

func copyHeaders(dst, src http.Header) {
	for k, vv := range src {
		for _, v := range vv {
			dst.Add(k, v)
		}
	}
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
