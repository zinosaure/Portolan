package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Pairing mode: the owner turns it on, the server shows six digits, and the phone that types them gets a key of its own.
// The code works once, for a few minutes. It never travels: see cpace.go.
const (
	pairingTries  = 5  // wrong codes, then the mode is off
	pairingStarts = 30 // exchanges begun with one code, whether finished or not
)

var pairingLife = 5 * time.Minute // longer in the emulator test only

// pairingState is read from disk on every use: the command line turns it on from another process.
type pairingState struct {
	Round   string    `json:"round"` // tells one code from the next
	Code    string    `json:"code"`  // empty when off
	Until   time.Time `json:"until"`
	Started int       `json:"started"`
	Failed  int       `json:"failed"`
	Paired  string    `json:"paired"`          // the phone that used it
	Gives   []Share   `json:"gives,omitempty"` // to the friend who joins
}

type pairingMode struct {
	path string
	life time.Duration
}

func (p pairingMode) fresh(gives []Share) (pairingState, error) {
	number, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return pairingState{}, err
	}

	return pairingState{Round: newID(), Code: fmt.Sprintf("%06d", number), Until: time.Now().Add(p.life), Gives: gives}, nil
}

// phones is the mode of the pairing page.
func (p *Phone) phones() pairingMode { return pairingMode{p.state + "/pairing.json", pairingLife} }

// invite always makes a new code: the one before gave something else.
func (p pairingMode) invite(gives []Share) (now pairingState, err error) {
	if now, err = p.fresh(gives); err == nil {
		err = editJSON(p.path, func(s *pairingState) error {
			*s = now

			return nil
		})
	}

	return now, err
}

func (s pairingState) active() bool { return s.Code != "" && time.Now().Before(s.Until) }

func (p pairingMode) read() (s pairingState) {
	readJSON(p.path, &s)

	return s
}

// turnOn gives the code of now, or a new one.
func (p pairingMode) turnOn() (now pairingState, err error) {
	err = editJSON(p.path, func(s *pairingState) error {
		if !s.active() {
			fresh, err := p.fresh(nil)
			if err != nil {
				return err
			}
			*s = fresh
		}
		now = *s

		return nil
	})

	return now, err
}

func (p pairingMode) turnOff() error {
	return editJSON(p.path, func(s *pairingState) error {
		s.Code = ""

		return nil
	})
}

var (
	errNotPairing = errors.New("not in pairing mode")
	errRefused    = errors.New("refused")
)

// begin counts an exchange, and gives the code it is about.
func (p pairingMode) begin() (now pairingState, err error) {
	err = editJSON(p.path, func(s *pairingState) error {
		if !s.active() {
			return errNotPairing
		}

		if s.Started++; s.Started > pairingStarts {
			s.Code = ""
		}
		now = *s

		return nil
	})
	if err == nil && now.Code == "" {
		err = errNotPairing
	}

	return now, err
}

// end uses the code up, or counts a failure.
func (p pairingMode) end(round, phone string, right bool) error {
	refused := false
	err := editJSON(p.path, func(s *pairingState) error {
		if !s.active() || s.Round != round {
			return errRefused
		}

		if refused = !right; right {
			s.Code, s.Paired = "", phone
		} else if s.Failed++; s.Failed >= pairingTries {
			s.Code = ""
		}

		return nil
	})
	if err == nil && refused {
		err = errRefused
	}

	return err
}

// Pairings takes in a phone, or a friend, in two steps: the shares, from which both sides make a key, then a name sealed
// with it, which proves that the code was right.
type Pairings struct {
	mode    pairingMode
	purpose string
	accept  func(now pairingState, name string, said, key []byte) (any, error) // what is answered

	mu    sync.Mutex
	begun map[string]attempt
}

type attempt struct {
	key []byte
	now pairingState
}

// phones pairs them: each gets a key of its own.
func (api *API) phones() *Pairings {
	return &Pairings{mode: api.phone.phones(), purpose: cpaceContext, begun: map[string]attempt{}, accept: func(_ pairingState, name string, _, _ []byte) (any, error) {
		d := newDevice(name)

		return map[string]any{"id": d.ID, "key": d.Key, "server": api.phone.Server(), "name": api.phone.Name(), "local": api.phone.local, "public": api.phone.public},
			api.devices.add(d)
	}}
}

// invited meets the friends: see friends.go.
func (api *API) invited() *Pairings {
	return &Pairings{mode: api.friends.invitation(), purpose: meeting, begun: map[string]attempt{}, accept: func(now pairingState, _ string, said, key []byte) (any, error) {
		var met Meet
		json.Unmarshal(said, &met)
		who, err := api.friends.add(key, met, "", now.Gives, true)
		api.journal.Write(friendMark+who.Name, "join", told(who.Gives), err)

		return api.friends.self(now.Gives), err
	}}
}

const maxPairing = 4 << 10 // bytes in either step

func (p *Pairings) begin(w http.ResponseWriter, r *http.Request) {
	var asked struct{ Session, Share []byte }

	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPairing)).Decode(&asked); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)

		return
	}
	now, err := p.mode.begin()
	if err != nil {
		http.Error(w, errNotPairing.Error(), http.StatusConflict)

		return
	}
	share, key, err := answerPairing(p.purpose, now.Code, asked.Session, asked.Share)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)

		return
	}
	id := newID()
	p.mu.Lock()

	for old, one := range p.begun {
		if time.Now().After(one.now.Until) {
			delete(p.begun, old)
		}
	}
	p.begun[id] = attempt{key, now}
	p.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"id": id, "share": share})
}

func (p *Pairings) finish(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p.mu.Lock()
	one, known := p.begun[id]
	delete(p.begun, id) // one guess for each exchange
	p.mu.Unlock()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPairing))

	if !known || err != nil {
		refuse(w)

		return
	}
	var asked struct{ Name string }
	plain, err := unseal(one.key, body, "pair|"+id)
	right := err == nil && json.Unmarshal(plain, &asked) == nil
	name := deviceName(asked.Name)

	if err := p.mode.end(one.now.Round, name, right); err != nil {
		refuse(w)

		return
	}
	given, err := p.accept(one.now, name, plain, one.key)
	if err != nil {
		log.Printf("not paired: %v", err)
		http.Error(w, "failed", http.StatusInternalServerError)

		return
	}
	answer, _ := json.Marshal(given)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(seal(one.key, answer, "paired|"+id))
}

// deviceName keeps what a list can show of the name a phone gives itself.
func deviceName(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}

		return r
	}, strings.ToValidUTF8(name, "")))

	if runes := []rune(name); len(runes) > 40 {
		name = string(runes[:40])
	}

	if name == "" {
		return "phone"
	}

	return name
}

// pairingLink fills in the app's form, for a phone that scans instead of typing.
func (p *Phone) pairingLink(code string) string {
	fields := url.Values{"code": {code}}

	for name, address := range map[string]string{"local": p.local, "public": p.public} {
		if address != "" {
			fields.Set(name, address)
		}
	}

	return "portolan://pair?" + fields.Encode()
}

// serverAddress reads an address from the settings, with or without its beginning.
func serverAddress(text string) string {
	text = strings.TrimRight(strings.TrimSpace(text), "/")

	if text != "" && !strings.Contains(text, "://") {
		text = "http://" + text
	}

	return text
}
