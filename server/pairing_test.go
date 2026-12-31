package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type pairingServer struct {
	*httptest.Server
	mode    pairingMode
	devices *Devices
}

func newPairingServer(t *testing.T) pairingServer {
	t.Helper()
	state := t.TempDir()
	devices := &Devices{path: state + "/devices.json"}
	b := newBench(t, t.TempDir(), anywhere)
	s := httptest.NewServer(NewAPI(devices, b.Manager, b.folders, &Phone{state: state, name: "attic", local: "http://192.0.2.1:8096", public: "https://p.example"}, nil, testGuard(), ""))
	t.Cleanup(s.Close)

	return pairingServer{s, pairingMode{state + "/pairing.json", pairingLife}, devices}
}

// begin is the first step, as the app does it.
func (s pairingServer) begin(t *testing.T, code string) (status int, id string, key []byte) {
	t.Helper()
	secret, session := make([]byte, 32), make([]byte, 16)
	rand.Read(secret)
	rand.Read(session)
	share, err := cpaceShare(secret, []byte(code), []byte(cpaceContext), session)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string][]byte{"session": session, "share": share})
	response, err := http.Post(s.URL+"/pair", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var answer struct {
		ID    string
		Share []byte
	}

	if response.StatusCode != 200 {
		return response.StatusCode, "", nil
	}

	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil {
		t.Fatal(err)
	}
	shared, err := x25519(secret, answer.Share)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, cpaceKey(shared, session, share, []byte(cpacePhone), answer.Share, []byte(cpaceServer)))
	mac.Write([]byte(cpaceContext))

	return 200, answer.ID, mac.Sum(nil)
}

func (s pairingServer) finish(t *testing.T, id, name string, key []byte) (int, Device) {
	t.Helper()
	plain, _ := json.Marshal(map[string]string{"name": name})
	response, err := http.Post(s.URL+"/pair/"+id, "application/octet-stream", bytes.NewReader(seal(key, plain, "pair|"+id)))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	sealed, _ := io.ReadAll(response.Body)
	var d struct {
		ID, Server, Name string
		Key              []byte
		Local, Public    string
	}

	if response.StatusCode != 200 {
		return response.StatusCode, Device{}
	}
	opened, err := unseal(key, sealed, "paired|"+id)
	if err != nil || json.Unmarshal(opened, &d) != nil || d.Name != "attic" || !identifier.MatchString(d.Server) || d.Local != "http://192.0.2.1:8096" || d.Public != "https://p.example" {
		t.Fatalf("%v %s", err, opened)
	}

	return 200, Device{d.ID, name, d.Key}
}

func TestServerKeepsItsNumber(t *testing.T) {
	p := &Phone{state: t.TempDir(), public: "https://p.example"}

	if first := p.Server(); !identifier.MatchString(first) || p.Server() != first || p.Name() != "p.example" {
		t.Fatal(first, p.Server(), p.Name())
	}
}

func (s pairingServer) pair(t *testing.T, code, name string) (int, Device) {
	t.Helper()
	status, id, key := s.begin(t, code)
	if status != 200 {
		return status, Device{}
	}

	return s.finish(t, id, name, key)
}

// wrongCode is any other.
func wrongCode(code string) string {
	if code[0] == '9' {
		return "0" + code[1:]
	}

	return "9" + code[1:]
}

func TestPairing(t *testing.T) {
	s := newPairingServer(t)

	if status, _ := s.pair(t, "123456", "x"); status != 409 {
		t.Fatal("paired while the mode is off: ", status)
	}
	now, err := s.mode.turnOn()
	if err != nil || len(now.Code) != 6 {
		t.Fatal(now, err)
	}

	if again, _ := s.mode.turnOn(); again.Code != now.Code || again.Round != now.Round {
		t.Fatal("asking twice gives two codes")
	}

	if info, _ := os.Stat(s.mode.path); info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}

	if status, _ := s.pair(t, wrongCode(now.Code), "x"); status != 401 {
		t.Fatal("a wrong code: ", status)
	}
	status, d := s.pair(t, now.Code, "  Galaxy\x00 S25‮ ")
	if status != 200 || len(d.Key) != 32 {
		t.Fatal(status)
	}
	all, _ := s.devices.List()

	if len(all) != 1 || all[0].Name != "Galaxy S25" || !bytes.Equal(all[0].Key, d.Key) || s.mode.read().Paired != "Galaxy S25" {
		t.Fatal(all, s.mode.read())
	}
	p := phone{s.URL, d.ID, d.Key}
	time.Sleep(2 * time.Millisecond)

	if _, got := p.do(t, "home", nil); !strings.Contains(got, `"local":"http://192.0.2.1:8096"`) || !strings.Contains(got, `"public":"https://p.example"`) {
		t.Fatal(got)
	}

	if status, _ := s.pair(t, now.Code, "second"); status != 409 {
		t.Fatal("the code works twice: ", status)
	}

	if _, got := p.do(t, "leave", nil); strings.Contains(got, "error") {
		t.Fatal(got)
	}

	if status, _ := p.do(t, "home", nil); status != 401 {
		t.Fatal("still there after leaving: ", status)
	}
}

func TestPairingLimits(t *testing.T) {
	s := newPairingServer(t)
	now, _ := s.mode.turnOn()

	for range pairingTries {
		if status, _ := s.pair(t, wrongCode(now.Code), "x"); status != 401 {
			t.Fatal(status)
		}
	}

	if status, _ := s.pair(t, now.Code, "x"); status != 409 {
		t.Fatal("still on after too many wrong codes: ", status)
	}

	// An exchange is one guess, and does not outlive its code.
	now, _ = s.mode.turnOn()
	_, id, key := s.begin(t, now.Code)

	if status, _ := s.finish(t, id, "x", make([]byte, 32)); status != 401 {
		t.Fatal(status)
	}

	if status, _ := s.finish(t, id, "x", key); status != 401 {
		t.Fatal("a second guess in one exchange: ", status)
	}
	_, id, key = s.begin(t, now.Code)
	s.mode.turnOff()
	s.mode.turnOn()

	if status, _ := s.finish(t, id, "x", key); status != 401 {
		t.Fatal("an exchange begun with the code before: ", status)
	}

	// Beginning without ever finishing does not last either.
	now, _ = s.mode.turnOn()
	status := 200

	for range pairingStarts + 1 {
		status, _, _ = s.begin(t, now.Code)
	}

	if status != 409 {
		t.Fatal(status)
	}

	editJSON(s.mode.path, func(s *pairingState) error {
		*s = pairingState{Round: "r", Code: "123456", Until: time.Now().Add(-time.Second)}

		return nil
	})

	if status, _ := s.pair(t, "123456", "x"); status != 409 {
		t.Fatal("past its time: ", status)
	}

	for _, body := range []string{"", "{}", `{"session":"AAAA","share":"AAAA"}`, strings.Repeat("x", maxPairing+1)} {
		s.mode.turnOn()
		response, err := http.Post(s.URL+"/pair", "application/json", strings.NewReader(body))
		if err != nil || response.StatusCode != 400 {
			t.Errorf("%.20q: %v %v", body, response, err)
		}
	}

	if all, _ := s.devices.List(); len(all) != 0 {
		t.Fatal(all)
	}
}

func TestServerAddress(t *testing.T) {
	for from, want := range map[string]string{"": "", " 192.0.2.1:8096/ ": "http://192.0.2.1:8096", "https://p.example/": "https://p.example"} {
		if got := serverAddress(from); got != want {
			t.Errorf("%q: %q", from, got)
		}
	}
}
