package relay

import (
	"net"
	"strings"
)

// InsecureListen reports whether addr accepts non-loopback traffic.
// An empty host, 0.0.0.0, and :: mean every interface. localhost and
// loopback IPs do not.
func InsecureListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(host, "[]")
	switch strings.ToLower(host) {
	case "localhost":
		return false
	case "", "0.0.0.0", "::":
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return true
	}
	return !ip.IsLoopback()
}
