package app

import "testing"

// Where the chained sign-out may go on to: the hub's own domain, whatever its ending, and never somebody else's.
func TestHopURL(t *testing.T) {
	for _, c := range []struct {
		u, hub string
		ok     bool
	}{
		{"https://hel.ink/", "https://hub.hel.ink", true},
		{"https://note.hel.ink/auth/sso/logout", "https://hub.hel.ink", true},
		{"https://note.hel.ink/auth/sso/logout", "https://hel.ink", true},
		{"http://hel.ink/", "https://hub.hel.ink", false},
		{"https://hel.ink.evil.com/", "https://hub.hel.ink", false},
		{"https://user@hel.ink/", "https://hub.hel.ink", false},
		{"https://note.example.co.uk/", "https://hub.example.co.uk", true},
		{"https://evil.co.uk/", "https://hub.example.co.uk", false},
		{"https://evil.web.id/", "https://example.web.id", false},
		{"https://hop.id/", "https://hub.hop.id", true},
		{"http://localhost:8097/logout/done", "http://localhost:8000", true},
		{"http://127.0.0.1:8097/logout/done", "http://localhost:8000", true},
		{"http://localhost:8097/", "https://hub.hel.ink", false},
		{"http://192.168.1.5:8000/logout/done", "http://192.168.1.5:8000", true},
		{"http://10.0.1.5/", "http://192.168.1.5:8000", false},
		{"https://10.0.1.5/", "https://192.168.1.5", false},
		{"http://evil.example/", "http://192.168.1.5:8000", false},
		{"javascript:alert(1)", "http://localhost:8000", false},
		{"//evil.example/", "http://localhost:8000", false},
		{"", "https://hel.ink", false},
		{"https://hel.ink/", "", false},
	} {
		if got := hopURL(c.u, c.hub); got != c.ok {
			t.Errorf("hopURL(%q, %q) = %v", c.u, c.hub, got)
		}
	}
}
