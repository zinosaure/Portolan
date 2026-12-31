package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Gluetun is a container beside this one, connected to a VPN provider. The browser of a phone can go out through it, in the country
// one chooses, and the downloads found that way go out by the same door: many sites refuse a file asked from another address than
// the page. There is one country at a time, for all the phones.
type Gluetun struct {
	name         string // for the phones, when there are several
	control, key string // its control server
	proxy        string // host:port of its HTTP proxy
	lists        string // the folder where it keeps the servers of the providers
	devices      *Devices
	client       *http.Client

	changing sync.Mutex
}

var errNoGluetun = errors.New("this server has no Gluetun")

// NewGluetun takes the address of the control server. The proxy is next to it unless it is said to be elsewhere.
func NewGluetun(control, key, proxy, lists string, devices *Devices) *Gluetun {
	g := &Gluetun{control: strings.TrimRight(control, "/"), key: key, proxy: proxy, lists: lists, devices: devices, client: &http.Client{Timeout: 15 * time.Second}}

	if u, err := url.Parse(control); err == nil && g.proxy == "" && u.Hostname() != "" {
		g.proxy = net.JoinHostPort(u.Hostname(), "8888")
	}

	return g
}

func (g *Gluetun) there() bool { return g != nil && g.control != "" }

// Exits are the ways out other than the network of this server: one Gluetun, or several, each with its provider.
type Exits []*Gluetun

// NewExits reads "http://gluetun:8000", or "Films=http://one:8000,Travels=http://two:8000". The keys and the proxies come in the same order; a single key
// is that of all.
func NewExits(controls, keys, proxies, lists string, devices *Devices) (all Exits) {
	nth := func(list string, i int) string {
		if some := strings.Split(list, ","); i < len(some) {
			return strings.TrimSpace(some[i])
		}

		return ""
	}

	for i, one := range strings.Split(controls, ",") {
		name, address, named := strings.Cut(strings.TrimSpace(one), "=")

		if !named {
			name, address = "", name
		}

		if address == "" {
			continue
		}
		key := nth(keys, i)

		if key == "" {
			key = nth(keys, 0)
		}
		g := NewGluetun(address, key, nth(proxies, i), lists, devices)

		if name == "" {
			name = "Gluetun"
		}
		g.name = free(deviceName(name), func(name string) bool { return slices.Contains(all.names(), name) })
		all = append(all, g)
	}

	return all
}

func (e Exits) names() []string {
	names := []string{}

	for _, g := range e {
		names = append(names, g.name)
	}

	return names
}

// find gives the one of this name, or the first when none is said, as the apps from before did. Nil goes nowhere.
func (e Exits) find(name string) *Gluetun {
	for _, g := range e {
		if name == "" || g.name == name {
			return g
		}
	}

	return nil
}

// ask speaks to the control server. Its errors are for the log of whoever set it up: the phone gets a sentence.
func (g *Gluetun) ask(ctx context.Context, method, path string, body, answer any) error {
	var sent io.Reader

	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		sent = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, g.control+path, sent)
	if err != nil {
		return err
	}
	request.Header.Set("X-API-Key", g.key)
	response, err := g.client.Do(request)
	if err != nil {
		return errors.New("Gluetun does not answer")
	}
	defer response.Body.Close()

	switch {
	case response.StatusCode == http.StatusUnauthorized:
		return errors.New("Gluetun refuses the key of this server")
	case response.StatusCode == http.StatusBadRequest:
		why, _ := io.ReadAll(io.LimitReader(response.Body, 1<<16))

		return refusedCountry(why)
	case response.StatusCode != http.StatusOK:
		return errors.New("Gluetun does not answer")
	case answer == nil:
		return nil
	}

	return json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(answer)
}

// refusedCountry is what Gluetun says of one it does not know, with all those it does.
type refusedCountry string

func (refusedCountry) Error() string { return "Gluetun refuses this country" }

type gluetunSettings struct {
	Type     string `json:"type"`
	Provider struct {
		Name      string `json:"name"`
		Selection struct {
			Countries []string `json:"countries"`
		} `json:"server_selection"`
	} `json:"provider"`
}

// Exit is where one goes out.
type Exit struct {
	Country   string   `json:"country"`
	Countries []string `json:"countries"`
	Address   string   `json:"address"` // public, empty while it connects
}

func (g *Gluetun) State(ctx context.Context) (Exit, error) {
	if !g.there() {
		return Exit{}, errNoGluetun
	}
	var now gluetunSettings

	if err := g.ask(ctx, "GET", "/v1/vpn/settings", nil, &now); err != nil {
		return Exit{}, err
	}
	exit := Exit{Countries: g.countries(ctx, now), Address: g.address(ctx)}

	if len(now.Provider.Selection.Countries) == 1 {
		exit.Country = now.Provider.Selection.Countries[0]

		for _, name := range exit.Countries { // it answers in small letters
			if strings.EqualFold(name, exit.Country) {
				exit.Country = name
			}
		}
	}

	return exit, nil
}

func (g *Gluetun) address(ctx context.Context) string {
	var ip struct {
		Address string `json:"public_ip"`
	}
	g.ask(ctx, "GET", "/v1/publicip/ip", nil, &ip)

	return ip.Address
}

// countries of this provider, from the lists of Gluetun: one file for each provider, or a single one before its version 3.42. Without
// them, for a Gluetun that is somewhere else, it names them itself when it is asked for one that does not exist.
func (g *Gluetun) countries(ctx context.Context, now gluetunSettings) []string {
	names := []string{}
	name := strings.ToLower(now.Provider.Name)
	var list struct {
		Servers []struct{ VPN, Country string }
	}

	if data, err := os.ReadFile(filepath.Join(g.lists, "servers", filepath.Base(name)+".json")); err == nil {
		json.Unmarshal(data, &list)
	} else if data, err := os.ReadFile(filepath.Join(g.lists, "servers.json")); err == nil {
		var all map[string]json.RawMessage
		json.Unmarshal(data, &all)
		json.Unmarshal(all[name], &list)
	}

	for _, one := range list.Servers {
		if one.Country != "" && (one.VPN == "" || now.Type == "" || strings.EqualFold(one.VPN, now.Type)) {
			names = append(names, one.Country)
		}
	}
	var known refusedCountry

	if len(names) == 0 && errors.As(g.move(ctx, "none"), &known) {
		if _, all, found := strings.Cut(string(known), "choices available "); found {
			names = strings.Split(strings.TrimSpace(all), ", ")
		}
	}
	slices.Sort(names)

	return slices.Compact(names)
}

func (g *Gluetun) move(ctx context.Context, country string) error {
	return g.ask(ctx, "PUT", "/v1/vpn/settings", map[string]any{"provider": map[string]any{"server_selection": map[string]any{"countries": []string{country}}}}, nil)
}

// Choose moves to another country, and waits for the VPN to be up again.
func (g *Gluetun) Choose(ctx context.Context, country string) (Exit, error) {
	if !g.there() {
		return Exit{}, errNoGluetun
	}
	g.changing.Lock()
	defer g.changing.Unlock()
	now, err := g.State(ctx)
	if err != nil {
		return Exit{}, err
	}

	if country != "" && !strings.EqualFold(now.Country, country) {
		if err := g.move(ctx, country); err != nil {
			return Exit{}, err
		}
		before := now.Address
		now.Address = ""

		for deadline := time.Now().Add(25 * time.Second); time.Now().Before(deadline) && ctx.Err() == nil; time.Sleep(500 * time.Millisecond) {
			// It empties the address when it stops, and finds it again once connected.
			if found := g.address(ctx); found != "" && (found != before || time.Until(deadline) < 5*time.Second) {
				now.Address = found

				break
			}
		}
		now.Country = country
	}

	if now.Address == "" {
		return Exit{}, errors.New("the VPN of Gluetun does not connect")
	}

	return now, nil
}

// Dial goes to the site through the proxy, which looks its name up by itself: nothing about the site leaves by another way.
func (g *Gluetun) Dial(ctx context.Context, _, address string) (net.Conn, error) {
	if !g.there() {
		return nil, permanent(errNoGluetun.Error())
	}

	if !outside(address) {
		return nil, permanent("address on the internal network refused")
	}
	c, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", g.proxy)
	if err != nil {
		return nil, errors.New("Gluetun does not answer")
	}
	deadline := time.Now().Add(30 * time.Second)
	c.SetDeadline(deadline)
	io.WriteString(c, "CONNECT "+address+" HTTP/1.1\r\nHost: "+address+"\r\n\r\n")
	in := bufio.NewReader(c)
	response, err := http.ReadResponse(in, &http.Request{Method: http.MethodConnect})
	if err != nil || response.StatusCode != http.StatusOK || in.Buffered() > 0 {
		c.Close()

		return nil, errors.New("the site cannot be reached through the VPN")
	}
	c.SetDeadline(time.Time{})

	return c, nil
}

// outside refuses what is on this side of the VPN: the addresses of a network, and the names that only exist there, such as those of
// the containers. Gluetun itself refuses public names that lead inside.
func outside(address string) bool {
	host, port, err := net.SplitHostPort(address)
	if n, wrong := strconv.Atoi(port); err != nil || wrong != nil || n < 1 || n > 65535 {
		return false
	}

	if ip, err := netip.ParseAddr(host); err == nil {
		return allowedAddress(ip)
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))

	for _, end := range homeNames {
		if strings.HasSuffix(host, end) {
			return false
		}
	}

	last := host[strings.LastIndexByte(host, '.')+1:]

	// A name that ends with a number is an address written in another way, such as 127.1.
	return last != host && last != "" && (last[0] < '0' || last[0] > '9') && !strings.ContainsAny(host, " /@\\")
}

// Client is the one of the downloads that go out this way. Redirections and cookies are handled as for the others.
func (g *Gluetun) Client() *http.Client {
	client := NewClient(allowedAddress)
	transport := client.Transport.(*http.Transport)
	transport.DialContext, transport.Proxy = g.Dial, nil

	return client
}

// The browser of a phone knows how to speak to a proxy, not to seal what it says. So this port is one too, for the local network only, with
// a pass that the phone gets in its envelopes: it says until when, and is signed with the key of the phone.

const passLife = 24 * time.Hour

func (g *Gluetun) pass(device Device, until time.Time) string {
	name := device.ID + "." + strconv.FormatInt(until.Unix(), 10) + "." + hex.EncodeToString([]byte(g.name))
	mac := hmac.New(sha256.New, device.Key)
	mac.Write([]byte("exit|" + name))

	return base64.StdEncoding.EncodeToString([]byte(name + ":" + hex.EncodeToString(mac.Sum(nil))))
}

// allowed says which way out a pass opens, or nil.
func (e Exits) allowed(r *http.Request) *Gluetun {
	shown, _ := strings.CutPrefix(r.Header.Get("Proxy-Authorization"), "Basic ")
	plain, err := base64.StdEncoding.DecodeString(shown)
	if err != nil {
		return nil
	}
	said, _, _ := strings.Cut(string(plain), ":")
	parts := strings.Split(said, ".")

	if len(parts) != 3 {
		return nil
	}
	name, wrong := hex.DecodeString(parts[2])
	until, err := strconv.ParseInt(parts[1], 10, 64)
	g := e.find(string(name))

	if err != nil || wrong != nil || time.Now().Unix() > until || g == nil {
		return nil
	}

	if device, found := g.devices.Get(parts[0]); !found || !hmac.Equal([]byte(g.pass(device, time.Unix(until, 0))), []byte(shown)) {
		return nil
	}

	return g
}

// ServeHTTP is the proxy.
func (e Exits) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	from, _, err := net.SplitHostPort(r.RemoteAddr)
	if len(e) == 0 || err != nil || !nearbyAddress(from) {
		http.NotFound(w, r)

		return
	}
	g := e.allowed(r)

	if g == nil {
		w.Header().Set("Proxy-Authenticate", `Basic realm="Portolan"`)
		http.Error(w, "pass needed", http.StatusProxyAuthRequired)

		return
	}

	if r.Method != http.MethodConnect {
		g.forward(w, r)

		return
	}
	site, err := g.Dial(r.Context(), "tcp", r.Host)
	if err != nil {
		http.Error(w, "unreachable", http.StatusBadGateway)

		return
	}
	defer site.Close()
	phone, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer phone.Close()
	phone.SetDeadline(time.Time{})

	if _, err := io.WriteString(phone, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { io.Copy(site, buffered); closeWrite(site); done <- struct{}{} }()
	go func() { io.Copy(phone, site); closeWrite(phone); done <- struct{}{} }()
	<-done
	// The other way may still have something to say, but not for ever.
	time.AfterFunc(time.Minute, func() { site.Close(); phone.Close() })
	<-done
}

func closeWrite(c net.Conn) {
	if half, ok := c.(interface{ CloseWrite() error }); ok {
		half.CloseWrite()
	}
}

// forward is for the pages without encryption.
func (g *Gluetun) forward(w http.ResponseWriter, r *http.Request) {
	port := r.URL.Port()

	if port == "" {
		port = "80"
	}

	if r.URL.Scheme != "http" || !outside(net.JoinHostPort(r.URL.Hostname(), port)) {
		http.Error(w, "refused", http.StatusForbidden)

		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(6 * time.Hour))
	out := r.Clone(r.Context())
	out.RequestURI = ""

	for _, name := range append(strings.Split(r.Header.Get("Connection"), ","), "Connection", "Proxy-Connection", "Proxy-Authorization", "Keep-Alive", "Te", "Trailer", "Transfer-Encoding", "Upgrade") {
		out.Header.Del(strings.TrimSpace(name))
	}
	response, err := (&http.Transport{DialContext: g.Dial, DisableKeepAlives: true, ResponseHeaderTimeout: time.Minute, DisableCompression: true}).RoundTrip(out)
	if err != nil {
		http.Error(w, "unreachable", http.StatusBadGateway)

		return
	}
	defer response.Body.Close()

	for name, values := range response.Header {
		w.Header()[name] = values
	}
	w.WriteHeader(response.StatusCode)
	io.Copy(w, response.Body)
}
