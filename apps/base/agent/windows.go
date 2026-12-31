package main

import (
	"math"
	"os"
	"time"
)

// Programs make their windows for a large screen, with a mouse and a taskbar. This looks after them: the main ones have the whole screen, one that is
// minimised comes back since nothing here could call it, and when a window is larger than the phone, the screen grows until it fits. The phone then shows it
// smaller, and two fingers look closer.
type windows struct {
	d             *display
	atoms         map[string]uint32
	width, height int // of the screen, the last time
}

// area is where a window is, frame included.
type area struct{ x, y, width, height int }

func (w *windows) atom(name string) uint32 {
	if found, known := w.atoms[name]; known {
		return found
	}
	answer, err := w.d.ask(16, 0, append(pairs(len(name), 0), name...))
	if err != nil {
		return 0
	}
	w.atoms[name] = le.Uint32(answer[8:])

	return w.atoms[name]
}

// about reads what is written on a window: numbers of 32 bits.
func (w *windows) about(window uint32, name string) (all []uint32) {
	answer, err := w.d.ask(20, 0, numbers(window, w.atom(name), 0, 0, 1024))
	if err != nil || answer[1] != 32 {
		return nil
	}

	for i := range le.Uint32(answer[16:]) {
		all = append(all, le.Uint32(answer[32+4*i:]))
	}

	return all
}

// want asks the window manager for something about a window.
func (w *windows) want(window uint32, name string, values ...uint32) {
	event := append([]byte{33, 32, 0, 0}, numbers(window, w.atom(name))...)
	event = append(event, numbers(append(values, make([]uint32, 5-len(values))...)...)...)
	w.d.tell(25, 0, append(numbers(w.d.root, 0x180000), event...))
}

func (w *windows) fill(window, add uint32) {
	w.want(window, "_NET_WM_STATE", add, w.atom("_NET_WM_STATE_MAXIMIZED_VERT"), w.atom("_NET_WM_STATE_MAXIMIZED_HORZ"), 2)
}

func (w *windows) where(window uint32) (a area, ok bool) {
	size, err := w.d.ask(14, 0, numbers(window))
	if err != nil {
		return a, false
	}
	place, err := w.d.ask(40, 0, append(numbers(window, w.d.root), 0, 0, 0, 0)) // its own place is told from inside its frame
	if err != nil {
		return a, false
	}
	a = area{int(int16(le.Uint16(place[12:]))), int(int16(le.Uint16(place[14:]))), int(le.Uint16(size[16:])), int(le.Uint16(size[18:]))}

	if frame := w.about(window, "_NET_FRAME_EXTENTS"); len(frame) == 4 {
		a = area{a.x - int(frame[0]), a.y - int(frame[2]), a.width + int(frame[0]+frame[1]), a.height + int(frame[2]+frame[3])}
	}

	return a, true
}

func has(all []uint32, one uint32) bool {
	for _, each := range all {
		if each == one {
			return true
		}
	}

	return false
}

// tidy puts the windows in order on a screen of this size, and says how large the screen should be for them.
func (w *windows) tidy(width, height int) (wide, high int) {
	turned := w.width != 0 && (w.width != width || w.height != height)
	w.width, w.height = width, height

	for _, window := range w.about(w.d.root, "_NET_CLIENT_LIST") {
		state, kind, hints := w.about(window, "_NET_WM_STATE"), w.about(window, "_NET_WM_WINDOW_TYPE"), w.about(window, "WM_NORMAL_HINTS")

		if has(kind, w.atom("_NET_WM_WINDOW_TYPE_SPLASH")) { // the picture that a program shows as it begins
			continue
		}
		var least [2]int
		fixed := false

		if len(hints) >= 9 && hints[0]&16 != 0 {
			least = [2]int{int(hints[5]), int(hints[6])}
			fixed = hints[0]&32 != 0 && hints[5] == hints[7] && hints[6] == hints[8]
		}

		if has(state, w.atom("_NET_WM_STATE_HIDDEN")) {
			w.want(window, "_NET_ACTIVE_WINDOW", 2)
		}

		if !fixed && (len(kind) == 0 || kind[0] == w.atom("_NET_WM_WINDOW_TYPE_NORMAL")) && len(w.about(window, "WM_TRANSIENT_FOR")) == 0 {
			if full := has(state, w.atom("_NET_WM_STATE_MAXIMIZED_VERT")); !full {
				w.fill(window, 1)
			} else if turned && os.Getenv("APP_REPAINT") != "" { // Wine paints only what its window was before, until it is done again
				w.fill(window, 0)
				w.fill(window, 1)
			}
			wide, high = max(wide, least[0]), max(high, least[1])

			continue
		}
		a, ok := w.where(window)
		if !ok {
			continue
		}
		wide, high = max(wide, a.width), max(high, a.height)

		if a.width <= width && a.height <= height && (a.x < 0 || a.y < 0 || a.x+a.width > width || a.y+a.height > height) {
			w.want(window, "_NET_MOVERESIZE_WINDOW", 2<<12|3<<8|1, uint32((width-a.width)/2), uint32((height-a.height)/2))
		}
	}

	return wide, high
}

func (w *windows) leave() {
	for _, window := range w.about(w.d.root, "_NET_CLIENT_LIST") {
		w.want(window, "_NET_CLOSE_WINDOW", 0, 2)
	}
}

// room is by how much a screen has to grow for something of that size, by steps, so that it does not change at each window.
func room(width, height, wide, high int) float64 {
	grow := max(1, float64(wide)/float64(width), float64(high)/float64(height))
	grow = min(math.Ceil(grow*8-0.01)/8, float64(largest)/float64(max(width, height)))

	return max(1, grow)
}

// arrange looks after the windows for as long as a phone is there. The sizes it says are those of the film.
func (p *play) arrange(done <-chan struct{}, wanted func() [2]int, film func(width, height int)) {
	w := &windows{d: p.screen, atoms: map[string]uint32{}}
	last, before := [2]int{}, 1.0

	for {
		select {
		case <-done:
			return
		case <-time.After(400 * time.Millisecond):
		}
		p.mu.Lock()
		width, height := p.width, p.height
		p.mu.Unlock()
		phone := wanted()
		wide, high := w.tidy(width, height)
		seen := room(phone[0], phone[1], wide, high)
		grow := min(seen, before) // larger only for what stays: not for the picture that a program shows as it begins
		before = seen
		now := [2]int{int(float64(phone[0])*grow) &^ 1, int(float64(phone[1])*grow) &^ 1}

		if now != last && last != [2]int{} || last == [2]int{} && now != phone {
			film(now[0], now[1])
		}
		last = now
	}
}
