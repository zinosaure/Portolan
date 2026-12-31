package main

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestPage(t *testing.T) {
	if _, err := exec.LookPath("qrencode"); err != nil {
		t.Skip("no qrencode")
	}
	state := t.TempDir()
	os.WriteFile(state+"/update.json", []byte(`{"code":7,"sha256":"abc"}`), 0o644)
	p := &PairingPage{devices: &Devices{path: state + "/devices.json"}, codes: &Codes{path: state + "/codes.json", now: time.Now},
		phone: &Phone{state: state, app: state, local: "http://192.0.2.1:8096", public: "https://b"}, password: state + "/password.json", logs: state + "/logs"}
	server := httptest.NewServer(NewPage(p))
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	owner := &http.Client{Jar: jar}
	language := "en"
	ask := func(c *http.Client, method, path string, form url.Values, headers ...string) (*http.Response, string) {
		t.Helper()
		r, _ := http.NewRequest(method, server.URL+path, strings.NewReader(form.Encode()))
		r.Header.Set("Accept-Language", language)

		if form != nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}

		for i := 0; i < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		response, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)

		return response, string(body)
	}

	if _, got := ask(owner, "GET", "/", nil); !strings.Contains(got, "buymeacoffee.com/zinosaure") || !strings.Contains(got, "github.com/zinosaure/Portolan") {
		t.Fatal("no footer: " + got)
	}

	if _, got := ask(owner, "GET", "/", nil); !strings.Contains(got, "portolan password") || strings.Contains(got, `type="password"`) {
		t.Fatal("no password yet, and it is not said: " + got)
	}

	if r, _ := ask(owner, "POST", "/sign-in", url.Values{"password": {""}}); r.StatusCode != 401 {
		t.Fatal("signed in without a password being set")
	}
	password, err := newPassword(p.password)
	if err != nil {
		t.Fatal(err)
	}

	if kept, _ := os.ReadFile(p.password); strings.Contains(string(kept), password) || len(password) != 27 {
		t.Fatal(password, " kept as it is")
	}

	// Nor from outside the network.
	if r, got := ask(owner, "GET", "/", nil, "X-Forwarded-For", "203.0.113.9"); r.StatusCode != 404 || strings.Contains(got, "Portolan") {
		t.Fatal(r.StatusCode, got)
	}

	// Nothing answers a stranger, not even that something exists.
	for path, method := range map[string]string{"/active/pairing": "GET", "/active/pairing/cancel": "POST", "/active/pairing/left": "GET", "/remove": "POST", "/code": "POST", "/install": "GET"} {
		if _, got := ask(&http.Client{}, method, path, url.Values{}); !strings.Contains(got, `type="password"`) {
			t.Errorf("%s: %s", path, got)
		}
	}

	if all, _ := p.devices.List(); len(all) > 0 || p.codes.Ready() || (pairingMode{path: state + "/pairing.json"}).read().Code != "" {
		t.Fatal("a stranger changed something")
	}

	if r, _ := ask(owner, "POST", "/sign-in", url.Values{"password": {password + "x"}}); r.StatusCode != 401 {
		t.Fatal("a wrong password opens")
	}

	if _, got := ask(owner, "POST", "/sign-in", url.Values{"password": {strings.ToUpper(password)}}); !strings.Contains(got, "No phone yet") {
		t.Fatal(got)
	}
	// Another site cannot make the owner's browser pair a phone.
	if r, _ := ask(owner, "POST", "/code", url.Values{}, "Sec-Fetch-Site", "cross-site"); r.StatusCode != 403 {
		t.Fatal(r.StatusCode)
	}

	if r, _ := ask(owner, "POST", "/code", url.Values{}, "Origin", "http://evil.example"); r.StatusCode != 403 {
		t.Fatal(r.StatusCode)
	}
	// What a browser really sends over plain HTTP. It follows from the policy of the page: seen in Chromium.
	if r, _ := ask(owner, "GET", "/", nil, "Origin", server.URL); r.Header.Get("Referrer-Policy") != "same-origin" {
		t.Fatal(r.Header)
	}

	// Opening the page turns the mode on; the page then stays about that code.
	r, got := ask(owner, "GET", "/active/pairing", nil)
	mode := pairingMode{state + "/pairing.json", pairingLife}
	now := mode.read()

	if !now.active() || !strings.Contains(got, `<p class="code">`+now.Code+"<") || !strings.Contains(got, "192.0.2.1:8096") || !strings.Contains(got, "https://b") ||
		!strings.Contains(got, "<svg") || !strings.Contains(got, "portolan://pair?code="+now.Code) || strings.Contains(got, "style=") {
		t.Fatal(got)
	}

	if policy := r.Header.Get("Content-Security-Policy"); !strings.Contains(policy, "default-src 'none'") || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatal(r.Header)
	}
	waiting := r.Request.URL.RequestURI()
	left := strings.Replace(waiting, "?", "/left?", 1)

	if _, got = ask(owner, "GET", left, nil); !strings.Contains(got, "Time left: 4:5") || !strings.Contains(got, `http-equiv="refresh" content="3"`) || strings.Contains(got, now.Code) {
		t.Fatal(got)
	}
	paired := newDevice(`<b>"s25`)
	p.devices.add(paired)

	if err := mode.end(now.Round, paired.Name, true); err != nil {
		t.Fatal(err)
	}

	if _, got = ask(owner, "GET", left, nil); !strings.Contains(got, "&lt;b&gt;&#34;s25") || strings.Contains(got, "refresh") {
		t.Fatal(got)
	}

	if _, got = ask(owner, "GET", waiting, nil); !strings.Contains(got, "&lt;b&gt;&#34;s25") || strings.Contains(got, "refresh") || mode.read().Code != "" {
		t.Fatal(got)
	}
	ask(owner, "GET", "/active/pairing", nil)
	ask(owner, "POST", "/active/pairing/cancel", url.Values{})

	if r, got = ask(owner, "GET", "/", nil); mode.read().Code != "" || !strings.Contains(got, "&lt;b&gt;&#34;s25") {
		t.Fatal(got)
	}

	if _, got = ask(owner, "GET", waiting, nil); !strings.Contains(got, "no longer works") {
		t.Fatal(got)
	}
	ask(owner, "POST", "/remove", url.Values{"id": {paired.ID}})

	if all, _ := p.devices.List(); len(all) > 0 {
		t.Fatal(all)
	}

	if _, got := ask(owner, "GET", "/install", nil); !strings.Contains(got, "http://192.0.2.1:8096/app/abc") {
		t.Fatal(got)
	}

	if _, got := ask(owner, "POST", "/code", url.Values{}); !strings.Contains(got, "otpauth://") || !p.codes.Ready() {
		t.Fatal(got)
	}
	language = "fr-FR,fr;q=0.9"

	if _, got := ask(owner, "GET", "/", nil); !strings.Contains(got, "Appairer un téléphone") || !strings.Contains(got, `lang="fr"`) {
		t.Fatal(got)
	}
	ask(owner, "POST", "/sign-out", url.Values{})

	// Signing in leads back to the page asked for, and to no other.
	if _, got := ask(owner, "GET", "/active/pairing", nil); !strings.Contains(got, `name="to" value="/active/pairing"`) {
		t.Fatal(got)
	}

	for to, want := range map[string]string{"/active/pairing": "/active/pairing", "//evil.example": "/", "https://evil.example/": "/"} {
		if r, _ := ask(owner, "POST", "/sign-in", url.Values{"password": {password}, "to": {to}}); r.Request.URL.Path != want || r.Request.URL.Host != strings.TrimPrefix(server.URL, "http://") {
			t.Errorf("%s: %s", to, r.Request.URL)
		}
		ask(owner, "POST", "/sign-out", url.Values{})
	}

	if _, got := ask(owner, "GET", "/", nil); !strings.Contains(got, `type="password"`) {
		t.Fatal(got)
	}
}

// The password of the settings comes before the one made here, and cannot be tried for ever.
func TestChosenPassword(t *testing.T) {
	state := t.TempDir()
	p := &PairingPage{devices: &Devices{path: state + "/devices.json"}, codes: &Codes{path: state + "/codes.json", now: time.Now},
		phone: &Phone{state: state, app: state}, password: state + "/password.json", chosen: "Correct-Horse 9", logs: state + "/logs"}
	made, _ := newPassword(p.password)
	server := httptest.NewServer(NewPage(p))
	defer server.Close()
	try := func(password string) (int, string) {
		t.Helper()
		jar, _ := cookiejar.New(nil)
		response, err := (&http.Client{Jar: jar}).PostForm(server.URL+"/sign-in", url.Values{"password": {password}})
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)

		return response.StatusCode, string(body)
	}

	if code, got := try("Correct-Horse 9"); code != 200 || !strings.Contains(got, "Sign out") {
		t.Fatal(code, got)
	}

	for i, wrong := range []string{"correct-horse 9", "CorrectHorse9", made, "", "a", "b", "c", "d", "e", "f"} { // to the letter, unlike the other
		if code, _ := try(wrong); code != 401 {
			t.Fatal(i, code)
		}
	}

	if code, got := try("Correct-Horse 9"); code != 429 || strings.Contains(got, "Sign out") || !strings.Contains(got, "too many tries") {
		t.Fatal("no limit: ", code)
	}
	written, _ := os.ReadFile(state + "/logs/sign-ins.log")

	if lines := strings.Split(strings.TrimSpace(string(written)), "\n"); len(lines) != 11 || !strings.HasSuffix(lines[0], " sign-in refused from 127.0.0.1") {
		t.Fatalf("%q", written)
	}
	p.mu.Lock()
	p.counted = p.counted.Add(-pageWait - time.Second)
	p.mu.Unlock()

	if code, _ := try("Correct-Horse 9"); code != 200 {
		t.Fatal("still closed a minute later: ", code)
	}
}
