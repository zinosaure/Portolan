package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Codes checks the six digits an authenticator app shows (TOTP, RFC 6238), which protected folders ask for.
// Six digits are little: failures are counted and written down, so that a restart does not forget them, and
// a code that was accepted is never accepted again.
type Codes struct {
	path string
	now  func() time.Time
}

const (
	codeStep  = 30 // seconds
	codeTries = 5  // failures within codeWait close the door for as long
	codeWait  = 5 * time.Minute
)

type codeState struct {
	Key    []byte    `json:"key"`
	Last   int64     `json:"last"` // counter of the last accepted code
	Failed int       `json:"failed"`
	Since  time.Time `json:"since"` // first of these failures
	Closed time.Time `json:"closed"`
}

var (
	errNoCode   = errors.New("no one-time code is set up yet: do it on the server's page")
	errTooMany  = errors.New("too many tries, wait a few minutes")
	errCodeUsed = errors.New("code already used, wait for the next one")
	errCode     = errors.New("wrong code")

	base32Key = base32.StdEncoding.WithPadding(base32.NoPadding)
)

func codeAt(key []byte, counter int64) string {
	mac := hmac.New(sha1.New, key)
	binary.Write(mac, binary.BigEndian, counter)
	sum := mac.Sum(nil)

	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[sum[19]&15:])&0x7fffffff%1000000)
}

func (c *Codes) Ready() bool {
	var s codeState

	return readJSON(c.path, &s) == nil && len(s.Key) > 0
}

// New makes a key, which replaces the last one, and returns the address an authenticator app reads.
func (c *Codes) New(account string) (string, error) {
	key := make([]byte, 20)
	rand.Read(key)
	err := editJSON(c.path, func(s *codeState) error {
		*s = codeState{Key: key}

		return nil
	})

	return "otpauth://totp/" + url.PathEscape("Portolan:"+account) + "?secret=" + base32Key.EncodeToString(key) + "&issuer=Portolan", err
}

func (c *Codes) Verify(code string) error {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	var answer error
	err := editJSON(c.path, func(s *codeState) error {
		now := c.now()

		switch {
		case len(s.Key) == 0:
			return errNoCode
		case now.Before(s.Closed):
			return errTooMany
		}

		if now.Sub(s.Since) > codeWait {
			s.Since, s.Failed = now, 0
		}
		matched := int64(-1)

		for counter := now.Unix()/codeStep - 1; counter <= now.Unix()/codeStep+1; counter++ { // clocks drift
			if subtle.ConstantTimeCompare([]byte(codeAt(s.Key, counter)), []byte(code)) == 1 {
				matched = counter
			}
		}

		switch {
		case matched > s.Last:
			s.Last, s.Failed = matched, 0

			return nil
		case matched >= 0:
			answer = errCodeUsed // replaying is never legitimate: it counts
		default:
			answer = errCode
		}

		if s.Failed++; s.Failed >= codeTries {
			s.Closed, s.Failed = now.Add(codeWait), 0
		}

		return nil
	})
	if err == nil {
		err = answer
	}

	return err
}
