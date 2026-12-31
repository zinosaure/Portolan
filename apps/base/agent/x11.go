package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// The part of the X11 protocol that filming a screen and touching it takes: https://www.x.org/releases/current/doc/. Every request is some
// numbers in the order of this machine, every answer comes in the order of the requests, and what happens on the screen comes in between.

var le = binary.LittleEndian

type display struct {
	conn          net.Conn
	root          uint32
	width, height int
	low, high     byte // the numbers that keys may have

	mu       sync.Mutex
	next     uint32 // identifier for what is created here
	sequence uint16
	waiting  []waiting
	failed   error

	test, damage, shm, randr byte // the numbers of the extensions
	damaged                  byte // the number of its event
	changed                  chan struct{}
}

type waiting struct {
	sequence uint16
	answer   chan []byte
}

func connect(number int) (*display, error) {
	conn, err := net.Dial("unix", fmt.Sprintf("/tmp/.X11-unix/X%d", number))
	if err != nil {
		return nil, err
	}
	d := &display{conn: conn, changed: make(chan struct{}, 1)}
	hello := []byte{'l', 0, 11, 0, 0, 0, 0, 0, 0, 0, 0, 0}

	if _, err := conn.Write(hello); err != nil {
		return nil, err
	}
	head := make([]byte, 8)

	if _, err := io.ReadFull(conn, head); err != nil {
		return nil, err
	}
	about := make([]byte, 4*int(le.Uint16(head[6:])))

	if _, err := io.ReadFull(conn, about); err != nil || head[0] != 1 {
		return nil, errors.Join(err, errors.New("the screen refuses"))
	}
	d.next = le.Uint32(about[4:])
	vendor, formats := int(le.Uint16(about[16:])), int(about[21])
	d.low, d.high = about[26], about[27]
	screen := about[32+(vendor+3)/4*4+8*formats:]
	d.root, d.width, d.height = le.Uint32(screen), int(le.Uint16(screen[20:])), int(le.Uint16(screen[22:]))
	go d.listen()

	for name, number := range map[string]*byte{"XTEST": &d.test, "DAMAGE": &d.damage, "MIT-SHM": &d.shm, "RANDR": &d.randr} {
		answer, err := d.ask(98, 0, append(binary.LittleEndian.AppendUint32(nil, uint32(len(name))), name...))
		if err != nil {
			return nil, err
		}

		if answer[8] == 0 {
			return nil, errors.New("the screen has no " + name)
		}

		if *number = answer[9]; name == "DAMAGE" {
			d.damaged = answer[10]
		}
	}

	return d, nil
}

// listen sorts what comes: answers, to whoever asked, and events.
func (d *display) listen() {
	for {
		packet := make([]byte, 32)
		_, err := io.ReadFull(d.conn, packet)

		if err == nil && (packet[0] == 1 || packet[0]&0x7f == 35) {
			if more := int(le.Uint32(packet[4:])) * 4; more > 0 {
				packet = append(packet, make([]byte, more)...)
				_, err = io.ReadFull(d.conn, packet[32:])
			}
		}
		if err != nil {
			d.mu.Lock()
			d.failed = err

			for _, w := range d.waiting {
				close(w.answer)
			}
			d.waiting = nil
			d.mu.Unlock()
			close(d.changed)

			return
		}

		switch kind := packet[0] & 0x7f; {
		case packet[0] <= 1:
			d.mu.Lock()
			sequence := le.Uint16(packet[2:])

			for i, w := range d.waiting {
				if w.sequence == sequence {
					w.answer <- packet
					d.waiting = append(d.waiting[:i], d.waiting[i+1:]...)

					break
				}
			}
			d.mu.Unlock()
		case kind == d.damaged && d.damaged != 0:
			select {
			case d.changed <- struct{}{}:
			default:
			}
		}
	}
}

// send writes a request. Detail is its second byte, and the rest is made as long as it has to be.
func (d *display) send(opcode, detail byte, body []byte, answer chan []byte) error {
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	request := append([]byte{opcode, detail, 0, 0}, body...)
	le.PutUint16(request[2:], uint16(len(request)/4))
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.failed != nil {
		return d.failed
	}
	d.sequence++

	if answer != nil {
		d.waiting = append(d.waiting, waiting{d.sequence, answer})
	}
	_, err := d.conn.Write(request)

	return err
}

func (d *display) tell(opcode, detail byte, body []byte) error {
	return d.send(opcode, detail, body, nil)
}

func (d *display) ask(opcode, detail byte, body []byte) ([]byte, error) {
	answer := make(chan []byte, 1)

	if err := d.send(opcode, detail, body, answer); err != nil {
		return nil, err
	}

	select {
	case packet, open := <-answer:
		if !open {
			return nil, errors.New("the screen is gone")
		}

		if packet[0] == 0 {
			return nil, fmt.Errorf("the screen refuses: error %d for request %d.%d", packet[1], packet[10], le.Uint16(packet[8:]))
		}

		return packet, nil
	case <-time.After(5 * time.Second):
		return nil, errors.New("the screen does not answer")
	}
}

func numbers(all ...uint32) (body []byte) {
	for _, n := range all {
		body = le.AppendUint32(body, n)
	}

	return body
}

func pairs(all ...int) (body []byte) {
	for _, n := range all {
		body = le.AppendUint16(body, uint16(n))
	}

	return body
}

func (d *display) name() uint32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.next++

	return d.next
}

// watch has every change of the screen told once, until it is said to be seen.
func (d *display) watch() (damage uint32, err error) {
	if _, err := d.ask(d.damage, 0, numbers(1, 1)); err != nil {
		return 0, err
	}
	damage = d.name()

	return damage, d.tell(d.damage, 1, append(numbers(damage, d.root), 3, 0, 0, 0))
}

func (d *display) seen(damage uint32) error { return d.tell(d.damage, 3, numbers(damage, 0, 0)) }

// photo is memory shared with the screen, which writes its picture there.
type photo struct {
	d    *display
	name uint32
	data []byte
}

func (d *display) photo(size int) (*photo, error) {
	id, _, code := syscall.Syscall(syscall.SYS_SHMGET, 0, uintptr(size), 0o1600) // IPC_CREAT, for this user only
	if code != 0 {
		return nil, code
	}
	at, _, code := syscall.Syscall(syscall.SYS_SHMAT, id, 0, 0)
	if code != 0 {
		return nil, code
	}
	p := &photo{d, d.name(), unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&at))), size)}
	err := d.tell(d.shm, 1, append(numbers(p.name, uint32(id)), 0, 0, 0, 0))

	if err == nil {
		_, err = d.ask(43, 0, nil) // the screen has it now
	}
	syscall.Syscall(syscall.SYS_SHMCTL, id, 0, 0) // it goes with the last of the two

	return p, err
}

func (p *photo) release() {
	if p.data != nil {
		p.d.tell(p.d.shm, 2, numbers(p.name))
		syscall.Syscall(syscall.SYS_SHMDT, uintptr(unsafe.Pointer(&p.data[0])), 0, 0)
		p.data = nil
	}
}

func (d *display) take(p *photo, width, height int) error {
	body := append(numbers(d.root), pairs(0, 0, width, height)...)
	body = append(body, numbers(0xffffffff)...)
	body = append(body, 2, 0, 0, 0)
	_, err := d.ask(d.shm, 4, append(body, numbers(p.name, 0)...))

	return err
}

const (
	keyDown, keyUp, buttonDown, buttonUp, motion = 2, 3, 4, 5, 6
)

// touch does as if a hand had.
func (d *display) touch(kind, detail byte, x, y int) error {
	body := []byte{kind, detail, 0, 0}
	body = append(body, numbers(0, d.root, 0, 0)...)
	body = append(body, pairs(x, y)...)

	return d.tell(d.test, 2, append(body, 0, 0, 0, 0, 0, 0, 0, 0))
}
