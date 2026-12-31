package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

// sharedSpace is what VPNs such as Tailscale give to their machines.
var sharedSpace = netip.MustParsePrefix("100.64.0.0/10")

// homeNames end the names that only exist inside a network.
var homeNames = []string{".local", ".lan", ".home", ".home.arpa", ".internal", ".intranet", ".localdomain", ".localhost"}

// passedOn are the headers that proxies and tunnels add. Those ending with a dash are the beginning of a family.
var passedOn = []string{"Forwarded", "Via", "X-Forwarded-", "X-Real-Ip", "X-Client-Ip", "X-Original-", "True-Client-Ip", "Cf-", "Cdn-Loop", "Tailscale-"}

func nearbyAddress(text string) bool {
	address, err := netip.ParseAddr(strings.Trim(text, "[]"))
	if err != nil {
		return false
	}
	address = address.Unmap().WithZone("")

	return address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() || sharedSpace.Contains(address)
}

// farAway says why a request seems to come from outside the local network, or nothing. The address it comes from is not
// enough: behind a proxy, it is that of the proxy, which is nearby. So the name that was asked for has to be a local one
// too, and nothing may show that the request was passed on. `known` is the name the settings give to this server at home.
//
// A proxy set up to say nothing of what it does cannot be told from a browser: the password remains.
func farAway(r *http.Request, known string) string {
	if from, _, err := net.SplitHostPort(r.RemoteAddr); err != nil || !nearbyAddress(from) {
		return fmt.Sprintf("it comes from %q", r.RemoteAddr)
	}

	for header := range r.Header {
		for _, added := range passedOn {
			if header == added || strings.HasSuffix(added, "-") && strings.HasPrefix(header, added) {
				return "a proxy passed it on, with " + added
			}
		}
	}

	if !r.ProtoAtLeast(1, 1) { // no browser speaks 1.0 any more, but nginx does to what is behind it
		return "a proxy passed it on, in HTTP/1.0"
	}
	name := strings.ToLower((&url.URL{Host: r.Host}).Hostname())
	name = strings.TrimSuffix(name, ".")

	if name != "" && (name == known || nearbyAddress(name) || !strings.ContainsAny(name, ".:")) {
		return ""
	}

	for _, end := range homeNames {
		if strings.HasSuffix(name, end) {
			return ""
		}
	}

	return fmt.Sprintf("it asks for %q", r.Host)
}

// nearbyOnly answers 404 to whoever is outside, as if there were nothing here. The log says why, once a minute at most:
// the owner has to find out, and a stranger must not fill it.
func nearbyOnly(local string, next http.Handler) http.Handler {
	known := ""

	if address, err := url.Parse(local); err == nil {
		known = strings.ToLower(address.Hostname())
	}
	var mu sync.Mutex
	var told time.Time

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		why := farAway(r, known)
		if why == "" {
			next.ServeHTTP(w, r)

			return
		}
		mu.Lock()

		if time.Since(told) > time.Minute {
			told = time.Now()
			log.Printf("answered 404, it is for the local network only: %.200s", why)
		}
		mu.Unlock()
		http.NotFound(w, r)
	})
}
