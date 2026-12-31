package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const (
	firstScreen = 99 // each program has its own

	largest = 4096 // of its sides: it is made that large, then cut to what the phone has
	least   = 200
)

// stage is the application with all that it needs around it. It is set up when a phone first looks, and taken down when it is closed, when the
// application ends, or when nobody has looked for long.
type stage struct {
	ctx           context.Context
	number        int // of its screen
	name, command string
	program       program
	idle          time.Duration

	mu      sync.Mutex
	playing *play
	viewer  net.Conn // only one phone at a time: the last one that came
	left    *time.Timer
}

// play is one run of the application.
type play struct {
	screen        *display
	around        []string // what is told to all that runs there: its screen, its sound, the size of the letters
	stop          context.CancelFunc
	ended         chan struct{}
	why           string
	mu            sync.Mutex
	width, height int
	keys          *keyboard
}

func (s *stage) close() {
	s.mu.Lock()
	p := s.playing
	s.mu.Unlock()

	if p == nil {
		return
	}

	// First as if its cross was touched: it can then keep what it wants to find again.
	(&windows{d: p.screen, atoms: map[string]uint32{}}).leave()

	select {
	case <-p.ended:
	case <-time.After(4 * time.Second):
		p.stop()
		<-p.ended
	}
}

func side(text string) (int, error) {
	n, err := strconv.Atoi(text)
	if err != nil || n < least || n > largest {
		return 0, errors.New("no such size")
	}

	return n &^ 1, nil // the film is made of pairs
}

// serve shows the application to a phone, through the server.
func (s *stage) serve(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	width, err := side(query.Get("width"))
	height, bad := side(query.Get("height"))
	scale, worse := strconv.ParseFloat(query.Get("scale"), 64)

	if err != nil || bad != nil || worse != nil || scale < 0.5 || scale > 4 {
		http.Error(w, "no such size", http.StatusBadRequest)

		return
	}
	p, err := s.begin(width, height, scale)
	if err != nil {
		log.Printf("not started: %v", err)
		http.Error(w, "the application does not start", http.StatusInternalServerError)

		return
	}
	conn, both, err := http.NewResponseController(w).Hijack()
	if err != nil {
		log.Print(err)

		return
	}
	defer conn.Close()
	conn.SetDeadline(time.Time{})
	fmt.Fprint(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: portolan\r\n\r\n")
	s.arrive(conn)
	defer s.leave(conn)
	p.show(conn, both.Reader, width, height)
}

func (s *stage) arrive(conn net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.viewer != nil {
		s.viewer.Close()
	}

	if s.viewer = conn; s.left != nil {
		s.left.Stop()
	}
}

func (s *stage) leave(conn net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.viewer != conn {
		return
	}

	if s.viewer = nil; s.idle > 0 {
		s.left = time.AfterFunc(s.idle, s.close)
	}
}

func (s *stage) begin(width, height int, scale float64) (*play, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.playing != nil {
		return s.playing, nil
	}
	ctx, stop := context.WithCancel(s.ctx)
	dots, whole := int(96*scale), math.Max(1, math.Round(scale))
	p := &play{stop: stop, ended: make(chan struct{}), around: append(os.Environ(), fmt.Sprintf("DISPLAY=:%d", s.number), fmt.Sprintf("PULSE_RUNTIME_PATH=/tmp/sound-%d", s.number),
		"PULSE_SINK=portolan", "APP_PROGRAM="+s.program.path, "APP_ID="+s.program.id, fmt.Sprintf("APP_SCALE=%.2f", scale), fmt.Sprintf("APP_DPI=%d", dots),
		// Qt and GTK have their own ways to be told. That of GTK only knows whole numbers: its letters make up for the rest.
		fmt.Sprintf("QT_SCALE_FACTOR=%.2f", scale), "QT_FONT_DPI=96", fmt.Sprintf("GDK_SCALE=%.0f", whole), fmt.Sprintf("GDK_DPI_SCALE=%.3f", 1/whole))}

	// Each leads a group of its own, so that what it started goes with it.
	run := func(name string, arguments ...string) (*exec.Cmd, error) {
		c := exec.CommandContext(ctx, name, arguments...)
		c.Env = p.around
		c.Stderr = os.Stderr
		c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGTERM) }
		c.WaitDelay = 5 * time.Second

		return c, c.Start()
	}
	os.Remove(fmt.Sprintf("/tmp/.X%d-lock", s.number))
	screen, err := run("Xvfb", fmt.Sprintf(":%d", s.number), "-screen", "0", fmt.Sprintf("%dx%dx24", largest, largest), "-nolisten", "tcp", "-noreset", "+extension", "RANDR")
	if err != nil {
		stop()

		return nil, err
	}

	for tried := 0; ; tried++ {
		if p.screen, err = connect(s.number); err == nil {
			break
		}

		if tried == 100 {
			stop()
			screen.Wait()

			return nil, err
		}
		time.Sleep(50 * time.Millisecond)
	}

	if err = p.resize(width, height); err == nil {
		p.keys, err = newKeyboard(p.screen)
	}
	if err != nil {
		stop()
		screen.Wait()

		return nil, err
	}
	resources := exec.CommandContext(ctx, "xrdb", "-merge")
	resources.Env, resources.Stdin = p.around, stringReader(fmt.Sprintf("Xft.dpi: %d\nXcursor.size: %d\n", dots, dots/4))

	if err := resources.Run(); err != nil {
		log.Printf("the size of the letters: %v", err)
	}

	for _, helper := range [][]string{{"openbox", "--config-file", "/etc/portolan/openbox.xml"}, {"pulseaudio", "--exit-idle-time=-1", "--disallow-exit", "-n",
		"-L", "module-native-protocol-unix", "-L", "module-null-sink sink_name=portolan rate=48000", "-L", "module-always-sink"}} {
		c, err := run(helper[0], helper[1:]...)
		if err != nil {
			log.Printf("%s: %v", helper[0], err)
			continue
		}
		go c.Wait()
	}
	application, err := run("sh", "-c", "exec "+s.command)
	if err != nil {
		stop()
		screen.Wait()

		return nil, err
	}
	s.playing = p
	log.Printf("%s begins, %dx%d", s.name, width, height)
	go func() {
		begun := time.Now()
		err := application.Wait()

		if ctx.Err() == nil {
			if p.why = "ended"; err != nil && time.Since(begun) < 20*time.Second {
				p.why = "failed" // the phone says so, rather than to close as if one had wanted it
			}
			log.Printf("%s has ended: %v", s.name, err)
		}
		stop()
		p.screen.conn.Close()
		screen.Wait()
		s.mu.Lock()
		s.playing = nil

		if s.left != nil {
			s.left.Stop()
		}
		s.mu.Unlock()
		close(p.ended)
	}()

	return p, nil
}

// resize cuts the screen to what the phone has. Xvfb has no list of sizes: each is described, once.
func (p *play) resize(width, height int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.width == width && p.height == height {
		return nil
	}
	name := fmt.Sprintf("%dx%d", width, height)
	xrandr := func(arguments ...string) error {
		c := exec.Command("xrandr", arguments...)
		c.Env = p.around
		out, err := c.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}

		return nil
	}
	w, h := strconv.Itoa(width), strconv.Itoa(height)
	xrandr("--newmode", name, "60", w, w, w, w, h, h, h, h) // it may be there already
	xrandr("--addmode", "screen", name)

	if err := xrandr("--output", "screen", "--mode", name); err != nil {
		return err
	}
	p.width, p.height = width, height

	return nil
}
