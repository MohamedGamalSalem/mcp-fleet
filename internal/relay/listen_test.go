package relay

import "testing"

func TestInsecureListen(t *testing.T) {
	safe := []string{"127.0.0.1:8787", "localhost:8787", "[::1]:8787"}
	for _, addr := range safe {
		if InsecureListen(addr) {
			t.Errorf("%s should be loopback", addr)
		}
	}
	unsafe := []string{":8787", "0.0.0.0:8787", "[::]:8787", "192.168.1.10:8787", "relay.example.com:443"}
	for _, addr := range unsafe {
		if !InsecureListen(addr) {
			t.Errorf("%s should warn", addr)
		}
	}
}
