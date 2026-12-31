package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type phone struct {
	url, id string
	key     []byte
}

// letter is a request as it travels.
type letter struct {
	id, order string
	body      []byte
}

// send returns the status code and, when accepted, the opened answer.
func (p phone) send(t *testing.T, l letter) (int, string) {
	t.Helper()
	r, _ := http.NewRequest("POST", p.url+"/api", bytes.NewReader(l.body))
	r.Header.Set("X-Device", p.id)
	r.Header.Set("X-Order", l.order)
	response, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	if response.StatusCode != 200 {
		return response.StatusCode, ""
	}
	plain, err := unseal(p.key, data, "answer|"+l.id)
	if err != nil {
		t.Fatal("answer not for this request")
	}

	return 200, string(plain)
}

// other is a letter that is not this one.
func other(letter string) string {
	if letter == "A" {
		return "B"
	}

	return "A"
}

func (p phone) announce(id string, at time.Time, size int) string {
	plain, _ := json.Marshal(Announce{id, at.UnixMilli(), int64(size)})

	return base64.StdEncoding.EncodeToString(seal(p.key, plain, "order|"+p.id))
}

func (p phone) request(id, op string, at time.Time, more map[string]any, piece ...byte) letter {
	r := map[string]any{"op": op}

	for k, v := range more {
		r[k] = v
	}
	plain, _ := json.Marshal(r)

	if piece != nil {
		plain = append(append(binary.BigEndian.AppendUint32(nil, uint32(len(plain))), plain...), piece...)
	}
	body := seal(p.key, plain, "request|"+p.id+"|"+id)

	return letter{id, p.announce(id, at, len(body)), body}
}

func (p phone) do(t *testing.T, op string, more map[string]any) (int, string) {
	t.Helper()

	return p.send(t, p.request(op+time.Now().String(), op, time.Now(), more))
}

// testGuard accepts "123456".
func testGuard() *Guard {
	return &Guard{until: map[string]time.Time{}, verify: func(code string) error {
		if code != "123456" {
			return errCode
		}

		return nil
	}}
}

// newPhone is already paired with a server showing these folders.
func newPhone(t *testing.T, f *Folders) phone {
	t.Helper()
	devices := &Devices{path: t.TempDir() + "/devices.json"}
	d := newDevice("test")
	if err := writeJSON(devices.path, []Device{d}); err != nil {
		t.Fatal(err)
	}
	b := newBench(t, t.TempDir(), anywhere)
	b.folders = f
	server := httptest.NewServer(NewAPI(devices, b.Manager, f, &Phone{state: t.TempDir()}, nil, testGuard(), ""))
	t.Cleanup(server.Close)
	time.Sleep(2 * time.Millisecond)

	return phone{server.URL, d.ID, d.Key}
}

func TestAPI(t *testing.T) {
	b := newBench(t, t.TempDir(), anywhere)
	devices := &Devices{path: t.TempDir() + "/devices.json"}
	house := &Phone{state: t.TempDir(), app: t.TempDir(), local: "http://a", public: "https://b"}
	os.WriteFile(house.state+"/vpn.conf", []byte("[Interface]"), 0o600)
	os.WriteFile(house.app+"/update.json", []byte(`{"code":7,"sha256":"abc"}`), 0o644)
	os.WriteFile(house.app+"/portolan.apk", []byte("apk"), 0o644)
	server := httptest.NewServer(NewAPI(devices, b.Manager, b.folders, house, nil, testGuard(), "Downloads"))
	defer server.Close()
	time.Sleep(2 * time.Millisecond) // requests carry milliseconds, and must not predate the server

	d := newDevice("s25")
	if err := devices.add(d); err != nil {
		t.Fatal(err)
	}
	p := phone{server.URL, d.ID, d.Key}

	if _, got := p.do(t, "status", nil); !strings.Contains(got, `"name":"Downloads"`) || !strings.Contains(got, "s25") {
		t.Fatal(got)
	}

	if _, got := p.do(t, "home", nil); !strings.Contains(got, `"local":"http://a"`) || !strings.Contains(got, "https://b") ||
		!strings.Contains(got, "[Interface]") || strings.Contains(got, "update") {
		t.Fatal(got)
	}
	os.WriteFile(house.app+"/update.json", []byte(`{"dev":true,"code":7,"sha256":"abc"}`), 0o644)

	if _, got := p.do(t, "home", nil); !strings.Contains(got, `"code":7`) { // only a server in development offers its app
		t.Fatal(got)
	}

	for path, want := range map[string]int{"/app/abc": 200, "/app/abd": 404, "/app/": 404, "/vpn.conf": 404, "/app/..%2fvpn.conf": 404} {
		if r, err := http.Get(server.URL + path); err != nil || r.StatusCode != want {
			t.Errorf("%s: %v %v", path, r.StatusCode, err)
		}
	}
	s := newSite(t)
	order := map[string]any{"url": s.URL + "/file", "headers": map[string]string{"Cookie": "session=secret"}}
	if _, got := p.do(t, "add", order); !strings.Contains(got, `"root":"Downloads"`) {
		t.Fatal(got)
	}

	if _, got := p.do(t, "jobs", nil); !strings.Contains(got, "/file") || strings.Contains(got, "secret") {
		t.Fatal(got)
	}

	once := p.request("once", "status", time.Now(), nil)
	if code, _ := p.send(t, once); code != 200 {
		t.Fatal(code)
	}
	fresh := func(change func(*letter)) letter {
		l := p.request(newID(), "status", time.Now(), nil)
		change(&l)

		return l
	}
	raw := newDevice("other").Key
	stranger := phone{server.URL, p.id, raw}

	for name, c := range map[string]struct {
		from phone
		sent letter
	}{
		"replay":         {p, once},
		"other body":     {p, fresh(func(l *letter) { l.body = once.body })},
		"tampered":       {p, fresh(func(l *letter) { l.body[20] ^= 1 })},
		"tampered order": {p, fresh(func(l *letter) { l.order = other(l.order[:1]) + l.order[1:] })},
		"no order":       {p, fresh(func(l *letter) { l.order = "" })},
		"wrong key":      {stranger, stranger.request("a", "status", time.Now(), nil)},
		"unknown device": {phone{server.URL, "x", raw}, once},
		"no id":          {p, p.request("", "status", time.Now(), nil)},
		"empty":          {p, fresh(func(l *letter) { l.body = nil })},
		"longer":         {p, fresh(func(l *letter) { l.body = make([]byte, len(l.body)+1) })},
		"too big":        {p, letter{"big", p.announce("big", time.Now(), maxBody+maxChunk+1), make([]byte, maxBody+maxChunk+1)}},
	} {
		if code, _ := c.from.send(t, c.sent); code != 401 {
			t.Errorf("%s: %d", name, code)
		}
	}
	// Off by too much: nothing is done, and the time comes sealed, or anyone on the way could set the phone's clock.
	for name, at := range map[string]time.Time{"before restart": time.Now().Add(-time.Minute), "future": time.Now().Add(time.Hour)} {
		var told Answer

		if code, got := p.send(t, p.request(name, "status", at, nil)); code != 200 || json.Unmarshal([]byte(got), &told) != nil ||
			told.Data != nil || time.Since(time.UnixMilli(told.Now)).Abs() > time.Minute {
			t.Errorf("%s: %d %s", name, code, got)
		}
	}

	// Without the key, no one gets the server to wait for a large body, nor to keep it.
	for name, header := range map[string]string{"stranger": "X-Device: nobody", "no order": "X-Device: " + p.id} {
		connection, err := net.Dial("tcp", strings.TrimPrefix(server.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(connection, "POST /api HTTP/1.1\r\nHost: x\r\n%s\r\nContent-Length: 4000000\r\n\r\nabc", header)
		connection.SetReadDeadline(time.Now().Add(5 * time.Second))
		if answer, err := io.ReadAll(connection); err != nil || !strings.Contains(string(answer), " 401 ") {
			t.Errorf("%s: %v %q", name, err, answer)
		}
		connection.Close()
	}

	if err := devices.Revoke(p.id); err != nil {
		t.Fatal(err)
	}

	if code, _ := p.do(t, "status", nil); code != 401 {
		t.Fatal("still accepted once revoked")
	}
}
