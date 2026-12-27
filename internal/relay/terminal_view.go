package relay

import (
	"crypto/rand"
	"net/http"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

type terminalDevice struct {
	ID, Name, Platform, Reason string
	Selected                   bool
}

type terminalView struct {
	Private, Verified, Choose bool
	Nonce                     string
	Ready, Blocked            []terminalDevice
}

func (s *Server) renderTerminal(w http.ResponseWriter, r *http.Request, sess store.AdminSession) {
	origin := s.passkeyOrigin()
	if origin == "" {
		http.NotFound(w, r)
		return
	}
	view := adminView{Title: "Terminal", Kind: "terminal", CSRF: sess.CSRF, LoggedIn: true}
	t := &view.Terminal
	t.Private = s.privateTerminal(r)
	t.Verified = t.Private && s.Store.PasskeyOwner(origin, sess.ID)
	view.HasPasskey, _ = s.Store.HasPasskey(origin)
	if t.Verified {
		machines, err := s.Store.ListMachines()
		if err != nil {
			http.Error(w, "could not load devices", http.StatusInternalServerError)
			return
		}
		for _, m := range machines {
			if m.RevokedAt != nil {
				continue
			}
			device := terminalDevice{ID: m.ID, Name: m.Name, Platform: adminPlatform(m.OS)}
			a := s.Hub.terminalAgent(m.ID, m.Name)
			switch {
			case m.PausedAt != nil:
				device.Reason = "Paused"
			case !s.Hub.Online(m.Name):
				device.Reason = "Offline"
			case a != nil && a.readOnly:
				device.Reason = "Read-only"
			case a == nil || !a.enabled:
				device.Reason = "Terminal off"
			default:
				if _, ok := s.terminalTarget(m.ID); !ok {
					device.Reason = "Unavailable"
				}
			}
			if device.Reason != "" {
				t.Blocked = append(t.Blocked, device)
				continue
			}
			device.Selected = r.URL.Query().Get("machine") == m.ID
			t.Ready = append(t.Ready, device)
		}
	}
	if len(t.Ready) > 0 {
		// A stale shortcut must never open a different computer by default.
		t.Choose = len(t.Ready) > 1 || r.URL.Query().Has("machine")
		for _, device := range t.Ready {
			if device.Selected {
				t.Choose = false
				break
			}
		}
		t.Nonce = rand.Text()
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self' 'nonce-"+t.Nonce+"'; script-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		// Keep the origin on the same-site logout form without sending a device path.
		w.Header().Set("Referrer-Policy", "strict-origin")
		w.Header().Set("Permissions-Policy", "clipboard-read=(), clipboard-write=(), camera=(), microphone=(), geolocation=()")
	}
	s.renderAdmin(w, "layout", view)
}

func (s *Server) terminalAsset(w http.ResponseWriter, r *http.Request, sess store.AdminSession) bool {
	var asset string
	mime := "text/javascript"
	switch r.URL.Path {
	case "/admin/static/terminal.js":
		asset = "terminal.js"
	case "/admin/static/xterm.mjs":
		asset = "xterm/xterm.mjs"
	case "/admin/static/addon-fit.mjs":
		asset = "xterm/addon-fit.mjs"
	case "/admin/static/xterm.css":
		asset = "xterm/xterm.css"
		mime = "text/css"
	default:
		return false
	}
	if !s.privateTerminal(r) || !s.Store.PasskeyOwner(s.passkeyOrigin(), sess.ID) {
		http.NotFound(w, r)
		return true
	}
	s.serveAdminAsset(w, r, asset, mime)
	return true
}
