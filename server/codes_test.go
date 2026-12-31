package main

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// The examples of RFC 6238, cut to six digits.
func TestCodeAt(t *testing.T) {
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 20000000000: "353130"} {
		if got := codeAt([]byte("12345678901234567890"), at/codeStep); got != want {
			t.Errorf("%d: %s", at, got)
		}
	}
}

func TestCodes(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	c := &Codes{path: t.TempDir() + "/codes.json", now: func() time.Time { return now }}
	if err := c.Verify("123456"); !errors.Is(err, errNoCode) || c.Ready() {
		t.Fatal(err)
	}
	link, err := c.New("home")
	if err != nil || !c.Ready() || !strings.HasPrefix(link, "otpauth://totp/Portolan:home?secret=") {
		t.Fatal(link, err)
	}
	right := func() string {
		var s codeState
		data, _ := os.ReadFile(c.path)
		json.Unmarshal(data, &s)

		return codeAt(s.Key, now.Unix()/codeStep)
	}
	first := right()
	if err := c.Verify(" " + first[:3] + " " + first[3:]); err != nil {
		t.Fatal(err)
	}
	if err := c.Verify(first); !errors.Is(err, errCodeUsed) {
		t.Fatal("accepted twice: ", err)
	}
	now = now.Add(time.Minute)

	for range codeTries - 1 { // with the replay above, that makes five
		if err := c.Verify("nope"); !errors.Is(err, errCode) {
			t.Fatal(err)
		}
	}
	// Closed: a right code is refused too, and a restart changes nothing.
	c = &Codes{path: c.path, now: c.now}
	if err := c.Verify(right()); !errors.Is(err, errTooMany) {
		t.Fatal(err)
	}
	now = now.Add(codeWait + time.Second)
	if err := c.Verify(right()); err != nil {
		t.Fatal(err)
	}
	// A state that cannot be written opens nothing.
	now = now.Add(time.Minute)
	code := right()
	os.Mkdir(c.path+".tmp", 0o700)

	if c.Verify(code) == nil {
		t.Fatal("accepted without being remembered")
	}

	if info, _ := os.Stat(c.path); info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}
}
