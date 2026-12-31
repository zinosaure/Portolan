package main

import (
	"context"
	"encoding/binary"
	"log"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// keyboard types any letter. A keyboard of X11 is a list of keys with the letters that each has. Those that none has are lent a key that is
// free: the one that was needed the longest ago. Only a few are used, and all of them from the beginning: Wine has numbers for no more.
type keyboard struct {
	d *display

	mu    sync.Mutex
	at    map[uint32]key // letter -> where it is
	lent  []lent         // the last used at the end
	shift byte
}

type lent struct {
	code         byte
	small, large uint32
}

type key struct {
	code    byte
	shifted bool
}

const (
	shiftKey = 0xffe1
	common   = "ùçêàèé" // on the keys that are lent, to begin with
)

func newKeyboard(d *display) (*keyboard, error) {
	k := &keyboard{d: d, at: map[uint32]key{}}
	count := int(d.high) - int(d.low) + 1
	answer, err := d.ask(101, 0, []byte{d.low, byte(count), 0, 0})
	if err != nil {
		return nil, err
	}

	wine := os.Getenv("APP_HOLDS") == "windows" // it only has a number for a few keys more than those of a real keyboard: no letter comes from the others

	for i, each := 0, int(answer[1]); i < count; i++ {
		row, empty := answer[32+i*each*4:], true

		for j := range each {
			letter := le.Uint32(row[j*4:])
			if letter == 0 {
				continue
			}
			empty = false

			if _, known := k.at[letter]; j < 2 && !known {
				k.at[letter] = key{d.low + byte(i), j == 1}
			}
		}

		// Elsewhere all of them: a text with many letters of that kind would take back a key before the program has read it.
		if empty && !(wine && len(k.lent) >= utf8.RuneCountInString(common)) {
			k.lent = append(k.lent, lent{code: d.low + byte(i)})
		}
	}

	if len(k.lent) > 0 {
		for _, letter := range common {
			k.give(letter)
		}
	}
	k.shift = k.at[shiftKey].code

	return k, nil
}

// give puts a letter, and its capital, on the key that was needed the longest ago.
func (k *keyboard) give(letter rune) {
	one := k.lent[0]
	delete(k.at, one.small)
	delete(k.at, one.large)
	one.small, one.large = name(unicode.ToLower(letter)), name(unicode.ToUpper(letter))
	k.d.tell(100, 1, append([]byte{one.code, 2, 0, 0}, numbers(one.small, one.large)...))
	k.at[one.large] = key{one.code, true}
	k.at[one.small] = key{one.code, false}
	k.lent = append(k.lent[1:], one)
}

// name is what X11 calls a letter.
func name(letter rune) uint32 {
	switch {
	case letter == '\n' || letter == '\r':
		return 0xff0d
	case letter == '\t':
		return 0xff09
	case letter >= 0x20 && letter < 0x7f || letter >= 0xa0 && letter < 0x100:
		return uint32(letter)
	}

	return 0x01000000 | uint32(letter)
}

// find says which key has a letter, and gives it one if none does.
func (k *keyboard) find(letter rune) (key, bool) {
	wanted := name(letter)

	if found, known := k.at[wanted]; known {
		if i := slices.IndexFunc(k.lent, func(one lent) bool { return one.code == found.code }); i >= 0 {
			one := k.lent[i]
			k.lent = append(slices.Delete(k.lent, i, i+1), one)
		}

		return found, true
	}

	if len(k.lent) == 0 {
		return key{}, false
	}
	k.give(letter)
	time.Sleep(50 * time.Millisecond) // an application takes a moment to learn of it
	found, known := k.at[wanted]

	return found, known
}

func (k *keyboard) press(letter uint32, down bool) {
	k.mu.Lock()
	defer k.mu.Unlock()

	found, known := k.at[letter]
	if !known {
		return
	}

	if down && found.shifted { // Ctrl and a capital: with Shift, as on a real keyboard
		k.d.touch(keyDown, k.shift, 0, 0)
	}

	if down {
		k.d.touch(keyDown, found.code, 0, 0)
	} else {
		k.d.touch(keyUp, found.code, 0, 0)
	}

	if !down && found.shifted {
		k.d.touch(keyUp, k.shift, 0, 0)
	}
}

func (k *keyboard) write(text string) {
	k.mu.Lock()
	defer k.mu.Unlock()

	for _, letter := range text {
		found, known := k.find(letter)
		if !known {
			continue
		}

		if found.shifted {
			k.d.touch(keyDown, k.shift, 0, 0)
		}
		k.d.touch(keyDown, found.code, 0, 0)
		k.d.touch(keyUp, found.code, 0, 0)

		if found.shifted {
			k.d.touch(keyUp, k.shift, 0, 0)
		}
	}
}

// do is what the phone asks for. A place is told as a part of the screen, out of 65535: its size may be changing.
func (k *keyboard) do(p *play, kind byte, body []byte) {
	switch {
	case kind == aFinger && len(body) == 6:
		p.mu.Lock()
		x, y := int(binary.BigEndian.Uint16(body[2:]))*p.width/65536, int(binary.BigEndian.Uint16(body[4:]))*p.height/65536
		p.mu.Unlock()
		k.d.touch(motion, 0, x, y)

		if button := body[1]; button >= 1 && button <= 7 {
			switch body[0] {
			case 1:
				k.d.touch(buttonDown, button, 0, 0)
			case 2:
				k.d.touch(buttonUp, button, 0, 0)
			case 3: // both, as a wheel does
				k.d.touch(buttonDown, button, 0, 0)
				k.d.touch(buttonUp, button, 0, 0)
			}
		}
	case kind == aKey && len(body) == 5:
		k.press(binary.BigEndian.Uint32(body[1:]), body[0] == 1)
	case kind == words && utf8.Valid(body):
		k.write(string(body))
	case kind == pasted && utf8.Valid(body):
		c := exec.Command("xclip", "-selection", "clipboard", "-in")
		c.Env, c.Stdin = p.around, stringReader(string(body))

		if err := c.Run(); err != nil {
			log.Printf("not pasted: %v", err)

			return
		}
		k.press(0xffe3, true) // Ctrl+V
		k.press('v', true)
		k.press('v', false)
		k.press(0xffe3, false)
	}
}

// copied asks the application to copy what is chosen in it, and reads that.
func (k *keyboard) copied(p *play) string {
	k.press(0xffe3, true)
	k.press('c', true)
	k.press('c', false)
	k.press(0xffe3, false)
	time.Sleep(200 * time.Millisecond)
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	c := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-out")
	c.Env = p.around
	text, err := c.Output()
	if err != nil || len(text) > 1<<20 {
		return ""
	}

	return string(text)
}
