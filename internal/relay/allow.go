package relay

import (
	"fmt"
	"net"
	"strings"
)

// AllowList is the set of TCP sources that may open a connection.
// A nil list allows every source.
type AllowList struct {
	nets []*net.IPNet
}

// ParseAllowList parses IP addresses and CIDR blocks. A bare address is one host.
func ParseAllowList(entries []string) (*AllowList, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	var nets []*net.IPNet
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			_, n, err := net.ParseCIDR(entry)
			if err != nil {
				return nil, fmt.Errorf("allow entry %q is not a CIDR", entry)
			}
			nets = append(nets, n)
			continue
		}
		ip := net.ParseIP(entry)
		if ip == nil {
			return nil, fmt.Errorf("allow entry %q is not an IP or CIDR", entry)
		}
		bits := 128
		if v4 := ip.To4(); v4 != nil {
			ip = v4
			bits = 32
		}
		nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
	}
	if len(nets) == 0 {
		return nil, fmt.Errorf("allow list is empty")
	}
	return &AllowList{nets: nets}, nil
}

// Allows reports whether ip is inside the list.
func (a *AllowList) Allows(ip net.IP) bool {
	if a == nil {
		return true
	}
	if ip == nil {
		return false
	}
	for _, n := range a.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
