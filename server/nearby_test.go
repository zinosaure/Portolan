package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNearbyOnly(t *testing.T) {
	page := nearbyOnly("http://attic.example.org:8096", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	for _, c := range []struct {
		about, from, host string
		headers           []string
		status            int
	}{
		{"at home", "192.168.0.20:5000", "192.168.0.10:8097", nil, 200},
		{"from the server itself, or through SSH", "127.0.0.1:5000", "localhost:8097", nil, 200},
		{"through a VPN that shows up as Docker", "172.28.0.1:5000", "192.168.0.10:8097", nil, 200},
		{"Tailscale", "100.100.1.2:5000", "100.100.1.1:8097", nil, 200},
		{"IPv6 at home", "[fd00::2]:5000", "[fd00::1]:8097", nil, 200},
		{"IPv6 on the same wire", "[fe80::2%eth0]:5000", "[fe80::1]:8097", nil, 200},
		{"a short name", "192.168.0.20:5000", "nas:8097", nil, 200},
		{"a name of the network", "192.168.0.20:5000", "NAS.local.:8097", nil, 200},
		{"the name of the settings", "192.168.0.20:5000", "attic.example.org:8097", nil, 200},

		{"a port forwarded by the router", "203.0.113.9:5000", "198.51.100.1:8097", nil, 404},
		{"the same, asking for a local name", "203.0.113.9:5000", "192.168.0.10:8097", nil, 404},
		{"IPv6 from outside", "[2001:db8::9]:5000", "[fd00::1]:8097", nil, 404},
		{"a proxy that keeps the public name", "172.20.0.2:5000", "portolan.example.org", nil, 404},
		{"a name made to lead here", "192.168.0.20:5000", "192.168.0.10.example.org:8097", nil, 404},
		{"no name", "192.168.0.20:5000", "", nil, 404},
		{"a proxy that changes the name", "172.20.0.2:5000", "192.168.0.10:8097", []string{"X-Forwarded-For", "203.0.113.9"}, 404},
		{"only the scheme", "172.20.0.2:5000", "192.168.0.10:8097", []string{"X-Forwarded-Proto", "https"}, 404},
		{"nginx", "172.20.0.2:5000", "192.168.0.10:8097", []string{"X-Real-IP", "192.168.0.20"}, 404},
		{"a tunnel", "127.0.0.1:5000", "localhost:8097", []string{"CF-Connecting-IP", "203.0.113.9"}, 404},
		{"the standard one", "127.0.0.1:5000", "localhost:8097", []string{"Forwarded", "for=203.0.113.9"}, 404},
		{"an empty one", "127.0.0.1:5000", "localhost:8097", []string{"Via", ""}, 404},
	} {
		r := httptest.NewRequest("GET", "/active/pairing", nil)
		r.RemoteAddr, r.Host = c.from, c.host

		for i := 0; i < len(c.headers); i += 2 {
			r.Header.Set(c.headers[i], c.headers[i+1])
		}
		w := httptest.NewRecorder()
		page.ServeHTTP(w, r)

		if w.Code != c.status {
			t.Errorf("%s: %d", c.about, w.Code)
		}
	}
	old := httptest.NewRequest("GET", "/", nil)
	old.RemoteAddr, old.Host, old.Proto, old.ProtoMinor = "172.20.0.2:5000", "192.168.0.10:8097", "HTTP/1.0", 0
	w := httptest.NewRecorder()

	if page.ServeHTTP(w, old); w.Code != 404 {
		t.Error("HTTP/1.0: ", w.Code)
	}
}
