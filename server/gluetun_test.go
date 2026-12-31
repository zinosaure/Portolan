package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGluetun answers as the real one does (tried in August 2026), and its proxy leads to one site whatever the name asked for.
type fakeGluetun struct {
	control, proxy *httptest.Server
	site           string

	mu      sync.Mutex
	country string
	address int
	passed  []string // what went through the proxy
	down    bool
}

func newFakeGluetun(t *testing.T, site string) *fakeGluetun {
	t.Helper()
	f := &fakeGluetun{country: "france", address: 1, site: strings.TrimPrefix(site, "http://")}
	f.control = httptest.NewServer(http.HandlerFunc(f.answer))
	f.proxy = httptest.NewServer(http.HandlerFunc(f.connect))
	t.Cleanup(f.control.Close)
	t.Cleanup(f.proxy.Close)

	return f
}

func (f *fakeGluetun) answer(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	switch {
	case r.Header.Get("X-API-Key") != "the key":
		w.WriteHeader(http.StatusUnauthorized)
	case r.URL.Path == "/v1/publicip/ip" && f.down:
		fmt.Fprint(w, `{"public_ip":""}`)
	case r.URL.Path == "/v1/publicip/ip":
		fmt.Fprintf(w, `{"public_ip":"198.51.100.%d"}`, f.address)
	case r.URL.Path == "/v1/vpn/settings" && r.Method == "GET":
		fmt.Fprintf(w, `{"type":"wireguard","provider":{"name":"protonvpn","server_selection":{"countries":["%s"]}}}`, f.country)
	case r.URL.Path == "/v1/vpn/settings" && r.Method == "PUT":
		var asked gluetunSettings
		json.NewDecoder(r.Body).Decode(&asked)
		if name := asked.Provider.Selection.Countries[0]; name == "Switzerland" || name == "France" {
			f.country = strings.ToLower(name)
			f.address++
			fmt.Fprint(w, `{"outcome":"running"}`)

			return
		}
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintln(w, "provider settings: server selection: for VPN service provider protonvpn: the country specified is not valid: value is not one of the possible choices: none of x is one of the choices available Peru, France, Switzerland")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeGluetun) connect(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.passed = append(f.passed, r.Method+" "+r.Host)
	f.mu.Unlock()
	site, err := net.Dial("tcp", f.site)
	if err != nil || r.Method != http.MethodConnect {
		w.WriteHeader(http.StatusServiceUnavailable)

		return
	}
	defer site.Close()
	c, _, _ := http.NewResponseController(w).Hijack()
	defer c.Close()
	io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
	go io.Copy(site, c)
	io.Copy(c, site)
}

func (f *fakeGluetun) seen() string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return strings.Join(f.passed, ",")
}

func (f *fakeGluetun) gluetun(t *testing.T, devices *Devices) *Gluetun {
	t.Helper()
	lists := t.TempDir()
	os.Mkdir(lists+"/servers", 0o755)
	os.WriteFile(lists+"/servers/protonvpn.json", []byte(`{"version":4,"servers":[{"vpn":"openvpn","country":"Peru"},{"vpn":"wireguard","country":"Switzerland"},
		{"vpn":"wireguard","country":"France"},{"vpn":"wireguard","country":"France"}]}`), 0o644)

	return NewGluetun(f.control.URL+"/", "the key", strings.TrimPrefix(f.proxy.URL, "http://"), lists, devices)
}

func TestCountries(t *testing.T) {
	f := newFakeGluetun(t, "")
	g := f.gluetun(t, nil)
	ctx := context.Background()
	exit, err := g.State(ctx)
	if err != nil || exit.Country != "France" || strings.Join(exit.Countries, ",") != "France,Switzerland" || exit.Address != "198.51.100.1" {
		t.Error(exit, err)
	}
	os.RemoveAll(g.lists + "/servers")
	os.WriteFile(g.lists+"/servers.json", []byte(`{"version":1,"airvpn":{"servers":[{"country":"Austria"}]},"protonvpn":{"version":4,"servers":[{"vpn":"wireguard","country":"Switzerland"}]}}`), 0o644)

	if exit, _ := g.State(ctx); strings.Join(exit.Countries, ",") != "Switzerland" {
		t.Error("from the older list: ", exit.Countries)
	}
	os.Remove(g.lists + "/servers.json")

	if exit, _ := g.State(ctx); strings.Join(exit.Countries, ",") != "France,Peru,Switzerland" {
		t.Error("from what it says: ", exit.Countries)
	}
	exit, err = g.Choose(ctx, "Switzerland")
	if err != nil || exit.Country != "Switzerland" || exit.Address != "198.51.100.2" {
		t.Error(exit, err)
	}

	if exit, err = g.Choose(ctx, "Switzerland"); err != nil || exit.Address != "198.51.100.2" { // nothing to restart
		t.Error(exit, err)
	}

	if _, err := g.Choose(ctx, "Atlantis"); err == nil || err.Error() != "Gluetun refuses this country" {
		t.Error(err)
	}
	f.mu.Lock()
	f.down = true
	f.mu.Unlock()

	if _, err := g.Choose(ctx, ""); err == nil || err.Error() != "the VPN of Gluetun does not connect" {
		t.Error(err)
	}
	g.key = "another"

	if _, err := g.State(ctx); err == nil || err.Error() != "Gluetun refuses the key of this server" {
		t.Error(err)
	}
	f.control.Close()

	if _, err := g.State(ctx); err == nil || err.Error() != "Gluetun does not answer" {
		t.Error(err)
	}

	for _, none := range []*Gluetun{nil, NewGluetun("", "", "", "", nil)} {
		if _, err := none.Choose(ctx, "France"); err != errNoGluetun {
			t.Error(err)
		}
	}

	if near := NewGluetun("http://gluetun:8000", "", "", "", nil); near.proxy != "gluetun:8888" {
		t.Error(near.proxy)
	}
}

// Several of them, each with its name, its address and its key.
func TestSeveralExits(t *testing.T) {
	s := newSite(t)
	films, travels := newFakeGluetun(t, s.URL), newFakeGluetun(t, s.URL)
	devices := &Devices{path: t.TempDir() + "/devices.json"}
	one := newDevice("one")
	writeJSON(devices.path, []Device{one})
	b := newBench(t, t.TempDir(), publicAddress)
	b.exits = NewExits("Films="+films.control.URL+", Travels="+travels.control.URL, "the key", strings.TrimPrefix(films.proxy.URL, "http://")+","+strings.TrimPrefix(travels.proxy.URL, "http://"),
		t.TempDir(), devices)

	if got := strings.Join(b.exits.names(), " "); got != "Films Travels" || b.exits.find("") != b.exits[0] || b.exits.find("Travels") != b.exits[1] || b.exits.find("Work") != nil {
		t.Fatal(got)
	}
	b.checkAfter(t, b.add(t, Order{URL: "http://files.example/file", Name: "one", Exit: true}))
	b.checkAfter(t, b.add(t, Order{URL: "http://travels.example/file", Name: "two", Exit: true, Way: "Travels"}))

	if films.seen() != "CONNECT files.example:80" || travels.seen() != "CONNECT travels.example:80" {
		t.Error(films.seen(), "|", travels.seen())
	}

	if failed := b.until(t, b.add(t, Order{URL: "http://files.example/file", Name: "x", Exit: true, Way: "Work"}), is(Failed)); failed.Error != errNoGluetun.Error() {
		t.Error(failed.Error)
	}
	server := httptest.NewServer(NewAPI(devices, b.Manager, b.folders, &Phone{state: t.TempDir()}, nil, testGuard(), ""))
	defer server.Close()
	time.Sleep(2 * time.Millisecond)
	p := phone{server.URL, one.ID, one.Key}

	if _, got := p.do(t, "home", nil); !strings.Contains(got, `"ways":["Films","Travels"]`) {
		t.Error(got)
	}

	if _, got := p.do(t, "exit", map[string]any{"way": "Travels", "country": "Switzerland"}); !strings.Contains(got, `"country":"Switzerland"`) || films.country != "france" || travels.country != "switzerland" {
		t.Error(got, films.country, travels.country)
	}
	// The pass of one only opens that one.
	for i, g := range b.exits {
		r := httptest.NewRequest("CONNECT", "/", nil)
		r.Header.Set("Proxy-Authorization", "Basic "+g.pass(one, time.Now().Add(time.Hour)))

		if b.exits.allowed(r) != b.exits[i] {
			t.Error("another door for ", g.name)
		}
	}

	for list, want := range map[string]string{"": "", "http://gluetun:8000": "Gluetun", "http://a:8000,http://b:8000": "Gluetun Gluetun (2)", " A=http://a:8000 , ": "A"} {
		if got := strings.Join(NewExits(list, "k", "", "", nil).names(), " "); got != want {
			t.Errorf("%q gives %q", list, got)
		}
	}
}

// What is found through the VPN is downloaded through the VPN, or not at all.
func TestDownloadsGoOutTheSameWay(t *testing.T) {
	s := newSite(t)
	f := newFakeGluetun(t, s.URL)
	b := newBench(t, t.TempDir(), publicAddress)
	b.exits = Exits{f.gluetun(t, nil)}
	b.checkAfter(t, b.add(t, Order{URL: "http://files.example/file", Name: "through", Exit: true}))

	if f.seen() != "CONNECT files.example:80" {
		t.Error(f.seen())
	}

	for _, inside := range []string{"http://127.0.0.1/file", "http://192.168.0.1/file", "http://portainer:9000/file", "http://box.home/file", "http://[::1]/file"} {
		if failed := b.until(t, b.add(t, Order{URL: inside, Name: "x", Exit: true}), is(Failed)); !strings.Contains(failed.Error, "internal network") {
			t.Error(inside, failed.Error)
		}
	}

	// Without Gluetun, or with one that is off, the file is not asked for by the ordinary way.
	direct := 0
	watched := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { direct++ }))
	defer watched.Close()
	b = newBench(t, t.TempDir(), anywhere)

	if failed := b.until(t, b.add(t, Order{URL: watched.URL + "/file", Name: "x", Exit: true}), is(Failed)); failed.Error != errNoGluetun.Error() {
		t.Error(failed.Error)
	}
	f.proxy.Close()
	b.exits = Exits{f.gluetun(t, nil)}

	if _, err := b.Heights(Order{URL: "http://" + strings.TrimPrefix(watched.URL, "http://") + "/a.m3u8", Exit: true}); err == nil {
		t.Error("read")
	}

	if direct != 0 {
		t.Error("went out by the ordinary way ", direct)
	}
}

func (b *bench) checkAfter(t *testing.T, id string) {
	t.Helper()
	b.checkContent(t, b.until(t, id, is(Done)).Name)
}

// The gate of yt-dlp leads to the same place.
func TestGateGoesOutTheSameWay(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "page of "+r.Host) }))
	defer site.Close()
	f := newFakeGluetun(t, site.URL)
	b := newBench(t, t.TempDir(), publicAddress)
	b.exits = Exits{f.gluetun(t, nil)}
	gate, port, err := b.gate(b.through(b.ctx, true, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(c, "CONNECT video.example:80 HTTP/1.1\r\nHost: video.example:80\r\n\r\n")
	in := bufio.NewReader(c)
	if line, _ := in.ReadString('\n'); !strings.Contains(line, "200") {
		t.Fatal(line)
	}
	in.ReadString('\n')
	io.WriteString(c, "GET / HTTP/1.1\r\nHost: video.example\r\nConnection: close\r\n\r\n")

	if all, _ := io.ReadAll(in); !strings.HasSuffix(string(all), "page of video.example") || f.seen() != "CONNECT video.example:80" {
		t.Errorf("%q %s", all, f.seen())
	}
}

// The port of the phones is a proxy for them, and for nobody else.
func TestProxyOfThePhones(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "page of ", r.Host, r.URL.Path, " ", r.Header.Get("Proxy-Authorization"), r.Header.Get("X-Hop"), r.Header.Get("Cookie"))
	}))
	defer site.Close()
	f := newFakeGluetun(t, site.URL)
	devices := &Devices{path: t.TempDir() + "/devices.json"}
	one, gone := newDevice("one"), newDevice("gone")
	if err := writeJSON(devices.path, []Device{one}); err != nil {
		t.Fatal(err)
	}
	b := newBench(t, t.TempDir(), publicAddress)
	b.exits = Exits{f.gluetun(t, devices)}
	api := NewAPI(devices, b.Manager, b.folders, &Phone{state: t.TempDir()}, nil, testGuard(), "")
	server := httptest.NewServer(api)
	defer server.Close()
	time.Sleep(2 * time.Millisecond)
	p := phone{server.URL, one.ID, one.Key}
	code, answer := p.do(t, "exits", nil)
	if code != 200 || !strings.Contains(answer, `"gluetun":true`) || !strings.Contains(answer, `"countries":["France","Switzerland"]`) {
		t.Error(code, answer)
	}

	if _, answer := p.do(t, "home", nil); !strings.Contains(answer, `"gluetun":true`) {
		t.Error(answer)
	}
	_, answer = p.do(t, "exit", map[string]any{"country": "Switzerland"})
	var opened struct {
		Data struct {
			Exit Exit
			Pass string
		}
	}
	json.Unmarshal([]byte(answer), &opened)
	given := opened.Data

	if given.Pass == "" || given.Exit.Country != "Switzerland" {
		t.Fatal(answer)
	}
	through := func(pass, address string) (int, string) {
		t.Helper()
		proxy, _ := url.Parse(server.URL)
		request, _ := http.NewRequest("GET", address, nil)
		request.Header.Set("Cookie", "a=b")
		request.Header.Set("Connection", "X-Hop")
		request.Header.Set("X-Hop", "hop")
		if pass != "" {
			request.Header.Set("Proxy-Authorization", "Basic "+pass)
		}
		response, err := (&http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}).RoundTrip(request)
		if err != nil {
			return 0, err.Error()
		}
		defer response.Body.Close()
		text, _ := io.ReadAll(response.Body)

		return response.StatusCode, string(text)
	}

	if code, text := through(given.Pass, "http://site.example/a"); code != 200 || text != "page of site.example/a a=b" {
		t.Error(code, text)
	}

	for name, pass := range map[string]string{
		"none": "", "nonsense": "????", "late": b.exits[0].pass(one, time.Now().Add(-time.Second)), "of a phone that left": b.exits[0].pass(gone, time.Now().Add(time.Hour)),
		"made up": b.exits[0].pass(Device{ID: one.ID, Key: gone.Key}, time.Now().Add(time.Hour)),
	} {
		if code, text := through(pass, "http://site.example/a"); code != http.StatusProxyAuthRequired {
			t.Error(name, code, text)
		}
	}

	for _, inside := range []string{"http://127.0.0.1/", "http://192.168.0.1/", "http://portainer:9000/", "http://100.64.0.1/"} {
		if code, text := through(given.Pass, inside); code != http.StatusForbidden {
			t.Error(inside, code, text)
		}
	}

	// The browser does this for all that is encrypted.
	c, err := net.Dial("tcp", strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(c, "CONNECT site.example:443 HTTP/1.1\r\nHost: site.example:443\r\nProxy-Authorization: Basic %s\r\n\r\n", given.Pass)
	in := bufio.NewReader(c)
	if line, _ := in.ReadString('\n'); !strings.Contains(line, "200") {
		t.Fatal(line)
	}
	in.ReadString('\n')
	io.WriteString(c, "GET /b HTTP/1.1\r\nHost: site.example\r\nConnection: close\r\n\r\n")

	if all, _ := io.ReadAll(in); !strings.HasSuffix(string(all), "page of site.example/b ") {
		t.Errorf("%q", all)
	}

	// From the internet there is nothing here, pass or not.
	for _, from := range []string{"203.0.113.9:1234", "[2001:db8::1]:1234"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "http://site.example/a", nil)
		r.RemoteAddr = from
		r.Header.Set("Proxy-Authorization", "Basic "+given.Pass)
		api.ServeHTTP(w, r)

		if w.Code != http.StatusNotFound {
			t.Error(from, w.Code)
		}
	}
	devices.Revoke(one.ID)

	if code, _ := through(given.Pass, "http://site.example/a"); code != http.StatusProxyAuthRequired {
		t.Error("a phone that was removed still goes through: ", code)
	}
}

func TestOutside(t *testing.T) {
	for address, want := range map[string]bool{
		"example.org:443": true, "1.1.1.1:80": true, "[2606:4700::1111]:443": true, "example.org.:443": true,
		"gluetun:8000": false, "localhost:80": false, "127.0.0.1:80": false, "[::ffff:127.0.0.1]:80": false, "box.lan:80": false, "Box.LOCAL.:80": false, "example.org": false,
		"example.org:0": false, "example.org:99999": false, ":80": false, "a@example.org:80": false, "10.2.3.4:1": false, "2130706433:80": false,
		"127.1:80": false, "0x7f.0.0.1:80": false,
	} {
		if got := outside(address); got != want {
			t.Error(address, got)
		}
	}
}
