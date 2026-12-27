package desktop

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// DashboardURL converts a trusted relay address or MCP link into its owner page.
// Only send a validated origin and a fixed path to the system browser.
func DashboardURL(address string) (string, error) {
	raw := strings.TrimSpace(address)
	invalid := errors.New("enter your trusted HTTPS relay address without a password, code or query string")
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || strings.ContainsAny(raw, "?#") || strings.HasSuffix(u.Host, ":") || u.RawPath != "" {
		return "", invalid
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n <= 0 || n > 65535 {
			return "", invalid
		}
	}
	switch strings.TrimSuffix(u.Path, "/") {
	case "", "/mcp", "/admin", "/admin/pair", "/admin/passkeys", "/admin/clients", "/admin/audit":
	default:
		return "", invalid
	}
	origin := u.Scheme + "://" + u.Host
	local := strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return "", invalid
	}
	return origin + "/admin", nil
}
