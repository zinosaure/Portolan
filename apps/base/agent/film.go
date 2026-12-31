package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// What goes between the agent and the phone, both ways: a kind, a length on four bytes, and that many bytes. The server in the middle does not look.
const (
	// To the phone
	aPicture   = 1 // 1 when it needs nothing before it, then the picture, H.264 as in a file
	aSize      = 2 // width, height: the pictures that follow have it
	aSound     = 3 // one piece of AAC
	aSoundKind = 4 // what a decoder has to know first
	aText      = 5 // copied in the application
	anEnd      = 6 // why

	// From the phone
	aFinger = 1 // what it does, a button, x, y
	aKey    = 2 // 1 when it goes down, its name in X11
	words   = 3
	newSize = 4 // width, height
	got     = 5 // one more picture has arrived
	pasted  = 6
	copying = 7 // what is chosen in the application is wanted on the phone. A last kind, 8, only says that the phone is still there
)

const mostBytes = 8 << 20

type pipe struct {
	conn net.Conn
	mu   sync.Mutex
}

func (p *pipe) send(kind byte, parts ...[]byte) error {
	size := 0

	for _, part := range parts {
		size += len(part)
	}
	message := append(make([]byte, 0, 5+size), kind, 0, 0, 0, 0)
	binary.BigEndian.PutUint32(message[1:], uint32(size))

	for _, part := range parts {
		message = append(message, part...)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.conn.SetWriteDeadline(time.Now().Add(20 * time.Second))
	_, err := p.conn.Write(message)

	return err
}

func receive(in io.Reader) (kind byte, body []byte, err error) {
	head := make([]byte, 5)

	if _, err := io.ReadFull(in, head); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(head[1:])
	if size > mostBytes {
		return 0, nil, errors.New("too long")
	}
	body = make([]byte, size)
	_, err = io.ReadFull(in, body)

	return head[0], body, err
}

// show films the application for one phone until it leaves, or until the application ends.
func (p *play) show(conn net.Conn, in *bufio.Reader, width, height int) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	out := &pipe{conn: conn}
	sizes, room := make(chan [2]int, 1), make(chan struct{}, inFlight)
	sizes <- [2]int{width, height}
	var mu sync.Mutex
	phone := [2]int{width, height}
	film := func(width, height int) {
		select {
		case <-sizes:
		default:
		}

		select {
		case sizes <- [2]int{width, height}:
		default: // another came in between
		}
	}

	for range inFlight {
		room <- struct{}{}
	}
	go func() {
		select {
		case <-p.ended:
			out.send(anEnd, []byte(p.why))
			conn.Close()
		case <-ctx.Done():
		}
	}()
	go p.listen(ctx, out)
	go p.arrange(ctx.Done(), func() [2]int {
		mu.Lock()
		defer mu.Unlock()

		return phone
	}, film)
	go func() {
		if err := p.film(ctx, out, sizes, room); err != nil && ctx.Err() == nil {
			select {
			case <-p.ended: // the application is gone, and its screen with it: the phone is being told
				return
			case <-time.After(5 * time.Second):
				log.Printf("the film stops: %v", err)
			}
		}
		stop()
		conn.Close()
	}()

	for {
		conn.SetReadDeadline(time.Now().Add(time.Minute)) // a phone says something every twenty seconds at least
		kind, body, err := receive(in)
		if err != nil {
			return
		}

		switch {
		case kind == got:
			select {
			case room <- struct{}{}:
			default:
			}
		case kind == newSize && len(body) == 4:
			w, h := int(binary.BigEndian.Uint16(body))&^1, int(binary.BigEndian.Uint16(body[2:]))&^1

			if w >= least && h >= least && w <= largest && h <= largest {
				mu.Lock()
				phone = [2]int{w, h}
				mu.Unlock()
				film(w, h)
			}
		case kind == copying:
			if text := p.keys.copied(p); text != "" {
				out.send(aText, []byte(text))
			}
		default:
			p.keys.do(p, kind, body)
		}
	}
}

// inFlight is how many pictures may be on their way. The next is only taken when one has arrived: on a slow connection there are fewer of them,
// and each shows what is there now, not what was there two seconds ago.
const inFlight = 4

func (p *play) film(ctx context.Context, out *pipe, sizes chan [2]int, room chan struct{}) error {
	damage, err := p.screen.watch()
	if err != nil {
		return err
	}
	defer p.screen.tell(p.screen.damage, 2, numbers(damage))
	var picture *photo
	var maker *encoder
	defer func() {
		if maker != nil {
			maker.close()
		}

		if picture != nil {
			picture.release()
		}
	}()
	still := time.NewTimer(time.Hour)

	for first := true; ; {
		// A new size, or something that moved, or nothing for a moment.
		if !first {
			select {
			case <-ctx.Done():
				return nil
			case _, open := <-p.screen.changed:
				if !open {
					return errors.New("the screen is gone")
				}
			case size := <-sizes:
				sizes <- size
			case <-still.C:
			}
		}
		first = false

		select {
		case size := <-sizes:
			if maker != nil {
				maker.close()
				picture.release()
			}
			if err := p.resize(size[0], size[1]); err != nil {
				return err
			}

			if picture, err = p.screen.photo(size[0] * size[1] * 4); err != nil {
				return err
			}

			if maker, err = newEncoder(ctx, size[0], size[1]); err != nil {
				return err
			}
			body := binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(nil, uint16(size[0])), uint16(size[1]))

			if err := out.send(aSize, body); err != nil {
				return err
			}
		default:
		}

		select {
		case <-room:
		case <-ctx.Done():
			return nil
		}
		p.screen.seen(damage)

		if err := p.screen.take(picture, p.width, p.height); err != nil {
			return err
		}
		whole, data, err := maker.encode(picture.data)
		if err != nil {
			return err
		}

		if err := out.send(aPicture, []byte{whole}, data); err != nil {
			return err
		}
		still.Reset(time.Hour)
	}
}

// encoder is ffmpeg, given one picture at a time, and which gives each back at once.
type encoder struct {
	command *exec.Cmd
	in      io.WriteCloser
	out     *bufio.Reader
	header  []byte // goes before each picture that needs nothing before it
	stop    context.CancelFunc
}

const card = "/dev/dri/renderD128"

// cardFilms tries it once. A card that can be opened may have no driver here, or one that does not know how to film: the processor then does it.
var cardFilms = sync.OnceValue(func() bool {
	if syscall.Access(card, 2) != nil || os.Getenv("APP_CARD") == "off" {
		return false
	}
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	said, err := exec.CommandContext(ctx, "ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "color=s=256x256", "-vaapi_device", card, "-vf", "format=nv12,hwupload",
		"-c:v", "h264_vaapi", "-bf", "0", "-frames:v", "1", "-f", "null", "-").CombinedOutput()
	if err != nil {
		log.Printf("the graphics card does not film, the processor does it: %s", strings.TrimSpace(string(said)))
	}

	return err == nil
})

func newEncoder(ctx context.Context, width, height int) (*encoder, error) {
	ctx, stop := context.WithCancel(ctx)
	arguments := []string{"-loglevel", "error", "-probesize", "32", "-analyzeduration", "0", "-f", "rawvideo", "-pix_fmt", "bgr0", "-s", fmt.Sprintf("%dx%d", width, height),
		"-framerate", "60", "-i", "pipe:0", "-fps_mode", "passthrough"}

	if cardFilms() {
		arguments = append(arguments, "-vaapi_device", card, "-vf", "format=nv12,hwupload", "-c:v", "h264_vaapi", "-async_depth", "1", "-bf", "0", "-qp", env("APP_QUALITY", "24"))
	} else {
		arguments = append(arguments, "-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-pix_fmt", "yuv420p", "-crf", env("APP_QUALITY", "24"))
	}
	arguments = append(arguments, "-g", "1200", "-flush_packets", "1", "-flvflags", "no_duration_filesize", "-f", "flv", "pipe:1")
	c := exec.CommandContext(ctx, "ffmpeg", arguments...)
	c.Stderr = quiet{}
	in, err := c.StdinPipe()
	if err != nil {
		stop()

		return nil, err
	}
	out, err := c.StdoutPipe()
	if err == nil {
		err = c.Start()
	}
	if err != nil {
		stop()

		return nil, err
	}

	if file, ok := in.(interface{ Fd() uintptr }); ok { // ten megabytes go through it for each picture: by larger pieces
		syscall.Syscall(syscall.SYS_FCNTL, file.Fd(), 1031, 1<<20) // F_SETPIPE_SZ
	}

	return &encoder{command: c, in: in, out: bufio.NewReaderSize(out, 1<<20), stop: stop}, nil
}

func (e *encoder) close() {
	e.stop()
	e.in.Close()
	go e.command.Wait()
}

func (e *encoder) encode(picture []byte) (whole byte, data []byte, err error) {
	written := make(chan error, 1)
	go func() {
		_, err := e.in.Write(picture)
		written <- err
	}()

	for data == nil {
		kind, tag, err := flvTag(e.out)
		if err != nil {
			return 0, nil, err
		}

		if kind != flvVideo || len(tag) < 5 {
			continue
		}

		if tag[1] == 0 {
			e.header = parameters(tag[5:])
			continue
		}

		if data = inFile(tag[5:]); tag[0]>>4 == 1 {
			whole, data = 1, append(append([]byte{}, e.header...), data...)
		}
	}

	return whole, data, <-written
}

// FLV: each piece has its length before it, so that it is known to be whole as soon as it is there.
const flvAudio, flvVideo = 8, 9

func flvTag(in *bufio.Reader) (kind byte, body []byte, err error) {
	if start, err := in.Peek(3); err == nil && string(start) == "FLV" {
		if _, err := in.Discard(13); err != nil {
			return 0, nil, err
		}
	}
	head := make([]byte, 11)

	if _, err := io.ReadFull(in, head); err != nil {
		return 0, nil, err
	}
	size := int(head[1])<<16 | int(head[2])<<8 | int(head[3])
	body = make([]byte, size+4)
	_, err = io.ReadFull(in, body)

	return head[0], body[:size], err
}

var begins = []byte{0, 0, 0, 1}

// parameters takes what the decoder has to know out of an avcC box.
func parameters(box []byte) (out []byte) {
	if len(box) < 7 {
		return nil
	}
	at := 5

	for range 2 { // the sequence, then the pictures
		count := int(box[at] & 31)
		at++

		for ; count > 0 && at+2 <= len(box); count-- {
			size := int(binary.BigEndian.Uint16(box[at:]))

			if at += 2; at+size > len(box) {
				return out
			}
			out = append(append(out, begins...), box[at:at+size]...)
			at += size
		}

		if at >= len(box) {
			break
		}
	}

	return out
}

// inFile puts a mark before each part, in the place of its length.
func inFile(parts []byte) (out []byte) {
	for len(parts) > 4 {
		size := int(binary.BigEndian.Uint32(parts))
		if size > len(parts)-4 {
			break
		}
		out = append(append(out, begins...), parts[4:4+size]...)
		parts = parts[4+size:]
	}

	return out
}

// listen sends what the application plays, except its silences.
func (p *play) listen(ctx context.Context, out *pipe) {
	c := exec.CommandContext(ctx, "ffmpeg", "-loglevel", "error", "-f", "pulse", "-fragment_size", "3840", "-i", "portolan.monitor", "-c:a", "aac", "-b:a", "128k", "-ac", "2", "-ar", "48000",
		"-flush_packets", "1", "-flvflags", "no_duration_filesize", "-f", "flv", "pipe:1")
	c.Stderr, c.Env = quiet{}, p.around
	sound, err := c.StdoutPipe()
	if err == nil {
		err = c.Start()
	}
	if err != nil {
		log.Printf("no sound: %v", err)

		return
	}
	defer c.Wait()
	in := bufio.NewReader(sound)

	for silence := 0; ; {
		kind, tag, err := flvTag(in)
		if err != nil {
			return
		}

		if kind != flvAudio || len(tag) < 3 {
			continue
		}
		what := byte(aSound)

		if tag[1] == 0 {
			what = aSoundKind
		} else if len(tag) < 24 { // nothing to hear fits in a few bytes
			if silence++; silence > 10 {
				continue
			}
		} else {
			silence = 0
		}

		if out.send(what, tag[2:]) != nil {
			return
		}
	}
}

// quiet leaves out what the graphics driver and ffmpeg always say.
type quiet struct{}

func (quiet) Write(text []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimSpace(string(text)), "\n") {
		if line != "" && !strings.Contains(line, "amdgpu") && !strings.Contains(line, "bad things") && !strings.Contains(line, "Broken pipe") && !strings.Contains(line, "Error writing trailer") {
			log.Print("ffmpeg: ", line)
		}
	}

	return len(text), nil
}

func stringReader(text string) io.Reader { return strings.NewReader(text) }
