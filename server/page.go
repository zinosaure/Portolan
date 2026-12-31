package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// PairingPage is where the owner pairs and removes phones, from a browser. It listens on a port of its own, never
// forwarded to the internet, since whoever signs in can let a phone in. No script: everything is a form.
type PairingPage struct {
	devices  *Devices
	codes    *Codes
	phone    *Phone
	password string // file holding the fingerprint of the one made here
	chosen   string // the one of the settings, which comes before it
	logs     string // folder of the log of refused sign-ins

	mu       sync.Mutex
	sessions map[string]pageSession
	failed   int // wrong passwords since `counted`
	counted  time.Time
}

type pageSession struct {
	until    time.Time
	password string // its fingerprint: a new password closes the sessions of the old one
}

const (
	sessionLife = 2 * time.Hour
	pageTries   = 10 // wrong passwords in pageWait
	pageWait    = time.Minute
	signInLog   = "sign-ins.log"
	cookieName  = "portolan"
	pairingPath = "/active/pairing"
)

//go:embed page.html left.html logo.svg
var pageFiles embed.FS

func fingerprint(password string) string {
	sum := sha256.Sum256([]byte(password))

	return hex.EncodeToString(sum[:])
}

// newPassword replaces the password of the page, for those who did not choose one in the settings.
func newPassword(file string) (string, error) {
	raw := make([]byte, 15) // 24 letters and digits
	rand.Read(raw)
	text := strings.ToLower(base32.StdEncoding.EncodeToString(raw))

	return text[:6] + "-" + text[6:12] + "-" + text[12:18] + "-" + text[18:], writeJSON(file, fingerprint(text))
}

// wanted is the fingerprint of the password, empty while there is none.
func (p *PairingPage) wanted() (wanted string) {
	if p.chosen != "" {
		return fingerprint(p.chosen)
	}

	if readJSON(p.password, &wanted) != nil {
		return ""
	}

	return wanted
}

func (p *PairingPage) correct(password string) bool {
	typed, wanted := password, p.wanted()

	if p.chosen == "" { // written in groups, to be read more easily
		typed = strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(password))
	}

	return wanted != "" && subtle.ConstantTimeCompare([]byte(wanted), []byte(fingerprint(typed))) == 1
}

func (p *PairingPage) signedIn(r *http.Request) bool {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	session := p.sessions[cookie.Value]

	return time.Now().Before(session.until) && session.password == p.wanted()
}

// tooMany counts the tries: a password that someone chose can be guessed, by a machine that has all night. It only slows
// down, without ever closing the door: nobody can keep the owner out for long.
func (p *PairingPage) tooMany(wrong bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	if time.Since(p.counted) > pageWait {
		p.failed, p.counted = 0, time.Now()
	}

	if wrong {
		p.failed++
	}

	return p.failed >= pageTries
}

// refused writes down who failed to sign in, one line each, for a tool such as fail2ban. The address is that of the
// connection: a header can say anything.
func (p *PairingPage) refused(r *http.Request) {
	address, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	name := p.logs + "/" + signInLog

	if info, err := os.Stat(name); err == nil && info.Size() > 1<<20 {
		os.Rename(name, name+".1")
	}
	file, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("%v", err)

		return
	}
	defer file.Close()
	fmt.Fprintf(file, "%s sign-in refused from %s\n", time.Now().Format(time.RFC3339), address)
}

func (p *PairingPage) signIn(w http.ResponseWriter, r *http.Request) {
	if p.tooMany(false) { // before looking at it, or a right one would still show
		p.refused(r)
		w.WriteHeader(http.StatusTooManyRequests)
		p.show(w, r, view{Error: "too many tries, wait a minute", To: destination(r)})

		return
	}

	if !p.correct(r.PostFormValue("password")) {
		p.tooMany(true)
		p.refused(r)
		w.WriteHeader(http.StatusUnauthorized)
		p.show(w, r, view{Error: "wrong password", To: destination(r)})

		return
	}
	id := rand.Text()
	p.mu.Lock()

	for old, session := range p.sessions {
		if time.Now().After(session.until) {
			delete(p.sessions, old)
		}
	}
	p.sessions[id] = pageSession{time.Now().Add(sessionLife), p.wanted()}
	p.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil, MaxAge: int(sessionLife.Seconds())})
	http.Redirect(w, r, destination(r), http.StatusSeeOther)
}

// destination is one of our own pages, whatever the form says.
func destination(r *http.Request) string {
	if r.PostFormValue("to") == pairingPath {
		return pairingPath
	}

	return "/"
}

func (p *PairingPage) signOut(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(cookieName); err == nil {
		p.mu.Lock()
		delete(p.sessions, cookie.Value)
		p.mu.Unlock()
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// view is what the page shows: the form to sign in, the list, or one QR code.
type view struct {
	SignedIn, HasPassword bool
	Chosen                bool // the password is in the settings of the server
	Error                 string
	Language              string
	Devices               []Device
	Local, Public         string
	To                    string // where to go once signed in
	CodesReady            bool
	Version               string

	Pairing *pairingState // the pairing page, whether its code still works or not
	Code    string
	Seconds int    // before it stops working
	Left    string // the same, to be read
	Install bool   // the QR code leads to the app
	NewCode bool   // the QR code is for an authenticator app
	Link    string
	QR      template.HTML
	App     Update
}

func NewPage(p *PairingPage) http.Handler {
	// There from the start: what watches it may refuse to begin without it.
	os.MkdirAll(p.logs, 0o700)

	if file, err := os.OpenFile(p.logs+"/"+signInLog, os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		file.Close()
	}
	p.sessions = map[string]pageSession{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sign-in", p.signIn)
	mux.HandleFunc("POST /sign-out", p.signOut)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { p.show(w, r, view{SignedIn: p.signedIn(r)}) })
	mux.HandleFunc("GET /logo.svg", func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, pageFiles, "logo.svg") })
	private := func(pattern string, handle http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !p.signedIn(r) && r.URL.Path == pairingPath {
				p.show(w, r, view{To: pairingPath})

				return
			}

			if !p.signedIn(r) {
				http.Redirect(w, r, "/", http.StatusSeeOther)

				return
			}
			handle(w, r)
		})
	}
	mode := p.phone.phones()
	// Opening the page turns the mode on. The address then names that code: loaded again every few seconds, the page tells
	// what became of it, and never makes another by itself.
	private("GET "+pairingPath, func(w http.ResponseWriter, r *http.Request) {
		now, round := mode.read(), r.URL.Query().Get("round")
		if round == "" || now.active() && now.Round != round {
			now, err := mode.turnOn()
			if err != nil {
				p.fail(w, err)

				return
			}
			http.Redirect(w, r, pairingPath+"?round="+now.Round, http.StatusSeeOther)

			return
		}
		v := view{SignedIn: true, Pairing: &now}

		if now.active() {
			left := int(time.Until(now.Until).Seconds())
			v.Code, v.Seconds, v.Link = now.Code, left+1, p.phone.pairingLink(now.Code)
		} else if now.Round != round {
			now.Paired = ""
		}
		p.show(w, r, v)
	})
	// What changes is in a frame of its own: a page that loads again loses the code someone is copying.
	private("GET "+pairingPath+"/left", func(w http.ResponseWriter, r *http.Request) {
		now := mode.read()
		v := view{Left: "0:00"}

		if now.Round != r.URL.Query().Get("round") {
			now.Paired = ""
		} else if now.active() {
			left := int(time.Until(now.Until).Seconds())
			v.Left = fmt.Sprintf("%d:%02d", left/60, left%60)
		}
		v.Pairing = &now
		p.write(w, r, "left.html", v)
	})
	private("POST "+pairingPath+"/cancel", func(w http.ResponseWriter, r *http.Request) {
		if err := mode.turnOff(); err != nil {
			p.fail(w, err)

			return
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
	private("POST /remove", func(w http.ResponseWriter, r *http.Request) {
		if err := p.devices.Revoke(r.PostFormValue("id")); err != nil && !errors.Is(err, errUnknownDevice) {
			p.fail(w, err)

			return
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
	private("POST /code", func(w http.ResponseWriter, r *http.Request) {
		link, err := p.codes.New(p.phone.host())
		if err != nil {
			p.fail(w, err)

			return
		}
		p.show(w, r, view{NewCode: true, Link: link})
	})
	private("GET /install", func(w http.ResponseWriter, r *http.Request) {
		u := p.phone.Update()
		if u.SHA256 == "" || p.phone.first() == "" {
			http.Redirect(w, r, "/", http.StatusSeeOther)

			return
		}
		p.show(w, r, view{Install: true, Link: p.phone.first() + "/app/" + u.SHA256})
	})
	// Refuses forms sent from other sites, on top of the cookie that does not follow them.
	return nearbyOnly(p.phone.local, http.NewCrossOriginProtection().Handler(mux))
}

func (p *PairingPage) fail(w http.ResponseWriter, err error) {
	log.Printf("page: %v", err)
	http.Error(w, "failed", http.StatusInternalServerError)
}

func (p *PairingPage) show(w http.ResponseWriter, r *http.Request, v view) {
	_, err := os.Stat(p.password)
	v.Chosen = p.chosen != ""
	v.HasPassword = v.Chosen || !errors.Is(err, fs.ErrNotExist)
	if v.SignedIn = v.SignedIn || v.Link != ""; v.SignedIn {
		if v.Devices, err = p.devices.List(); err != nil {
			p.fail(w, err)

			return
		}
		v.Local, v.Public, v.CodesReady, v.App, v.Version = p.phone.local, p.phone.public, p.codes.Ready(), p.phone.Update(), release
	}

	if v.Link != "" {
		if v.QR, err = qrImage(v.Link); err != nil {
			p.fail(w, err)

			return
		}
	}
	p.write(w, r, "page.html", v)
}

func (p *PairingPage) write(w http.ResponseWriter, r *http.Request, name string, v view) {
	v.Language = "en"

	if strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "fr") {
		v.Language = "fr"
	}
	nonce := rand.Text()
	t, err := template.New(name).Funcs(template.FuncMap{
		"t":     func(text string) string { return translate(v.Language, text) },
		"nonce": func() string { return nonce },
		"url":   func(link string) template.URL { return template.URL(link) }, // ours, never typed by anyone
	}).ParseFS(pageFiles, "*.html")
	var page bytes.Buffer
	if err == nil {
		err = t.Execute(&page, v)
	}
	if err != nil {
		p.fail(w, err)

		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+nonce+"'; img-src 'self'; form-action 'self'; frame-src 'self'; frame-ancestors 'self'; base-uri 'none'")
	// Not "no-referrer": browsers then send "Origin: null" with our own forms, which the protection refuses.
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Content-Type-Options", "nosniff")
	w.Write(page.Bytes())
}

// qrImage goes through stdin: what it draws opens the server, and arguments can be read by others.
func qrImage(text string) (template.HTML, error) {
	command := exec.Command("qrencode", "-t", "SVG", "--inline", "--svg-path", "-m", "4", "-o", "-")
	command.Stdin = strings.NewReader(text)
	image, err := command.Output()
	// The page allows no style but its own.
	return template.HTML(bytes.ReplaceAll(image, []byte(`style="stroke:#000000"`), []byte(`stroke="#000"`))), err
}

// first is the address to give when there is room for only one.
func (p *Phone) first() string {
	if p.local != "" {
		return p.local
	}

	return p.public
}

// host names this server for people.
func (p *Phone) host() string {
	if u, err := url.Parse(p.first()); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}

	return "server"
}
