package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Converter turns videos the phone cannot play, or not at this speed, into H.264 segments made on
// demand: seeking restarts ffmpeg where the phone wants to be.
const (
	segmentTime = 4  // seconds
	ahead       = 15 // segments made before ffmpeg has to wait
	behind      = 10 // segments kept after they were asked
	pauseAfter  = 2 * time.Minute
	forgetAfter = 6 * time.Hour
	renderNode  = "/dev/dri/renderD128"
	// What a file may claim to be. Playlists are left out: they can name other files.
	formats = "matroska,webm,mov,mp4,avi,mpegts,mpeg,asf,flv,ogg,mp3,flac,wav,aac,ac3,eac3,dts,rm,m4a,3gp,3g2,mj2,ape,wv,aiff"
)

type Converter struct {
	dir string
	gpu bool

	mu       sync.Mutex
	sessions map[string]*session
}

type session struct {
	id     string
	from   *Folders // with the right to the protected ones, or not
	at     Folder
	name   string
	secret bool // the file is behind a one-time code
	media  Media
	height int
	audio  int
	dir    string
	decode bool // by the graphics card
	walk   bool // reach a position by decoding all that comes before it

	process *exec.Cmd
	next    int // segment the process is working on
	ended   chan struct{}
	failure error
	stopped bool // SIGSTOP
	wanted  int
	asked   time.Time
}

type Track struct {
	Codec    string `json:"codec"`
	Language string `json:"language,omitempty"`
	Title    string `json:"title,omitempty"`
}

type Media struct {
	Duration float64 `json:"duration"`
	Video    string  `json:"video,omitempty"` // codec, empty for music
	Height   int     `json:"height,omitempty"`
	Audio    []Track `json:"audio"`
}

type Conversion struct {
	ID       string  `json:"id"`
	Duration float64 `json:"duration"`
	Segment  int     `json:"segment"` // seconds in each
	Count    int     `json:"count"`
}

func NewConverter(ctx context.Context, dir string) *Converter {
	os.RemoveAll(dir)
	c := &Converter{dir: dir, gpu: syscall.Access(renderNode, writable) == nil, sessions: map[string]*session{}}
	go func() {
		for ctx.Err() == nil {
			time.Sleep(time.Second)
			c.tend()
		}
	}()

	return c
}

// another is one of its own for the friends.
func (c *Converter) another(ctx context.Context) *Converter {
	if c == nil {
		return nil
	}

	return NewConverter(ctx, c.dir+"-friends")
}

// open gives ffmpeg the file itself rather than its path.
func open(f *Folders, at Folder, name string) (*os.File, error) {
	target, err := f.path(Item{at.Dir, name})
	if err != nil {
		return nil, err
	}

	return f.openFile(at.Root, target)
}

var input = []string{"-protocol_whitelist", "fd", "-format_whitelist", formats, "-fd", "5", "-i", "fd:"}

func (c *Converter) Probe(f *Folders, at Folder, name string) (Media, error) {
	file, err := open(f, at, name)
	if err != nil {
		return Media{}, err
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	command, done, err := confined(ctx, ffprobe, confinement{}, append([]string{"-v", "error", "-of", "json", "-show_format", "-show_streams"}, input...)...)
	if err != nil {
		return Media{}, err
	}
	defer done()
	command.ExtraFiles = append(command.ExtraFiles, file)
	out, err := said(command, 4<<20)
	var found struct {
		Format  struct{ Duration string }
		Streams []struct {
			Type        string `json:"codec_type"`
			Codec       string `json:"codec_name"`
			Height      int
			Tags        struct{ Language, Title string }
			Disposition struct {
				Picture int `json:"attached_pic"`
			}
		}
	}
	if err != nil || json.Unmarshal(out, &found) != nil {
		return Media{}, errors.New("this file is neither a video nor music that can be read")
	}
	m := Media{Audio: []Track{}}
	m.Duration, _ = strconv.ParseFloat(found.Format.Duration, 64)

	for _, s := range found.Streams {
		switch {
		case s.Type == "video" && s.Disposition.Picture == 0 && m.Video == "":
			m.Video, m.Height = s.Codec, s.Height
		case s.Type == "audio":
			m.Audio = append(m.Audio, Track{s.Codec, s.Tags.Language, s.Tags.Title})
		}
	}

	return m, nil
}

// said is what a program prints, up to a limit.
func said(command *exec.Cmd, limit int64) ([]byte, error) {
	out, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(out, limit))
	if int64(len(data)) == limit {
		command.Process.Kill()
	}

	return data, errors.Join(err, command.Wait())
}

func (c *Converter) Start(f *Folders, at Folder, name string, height, audio int) (Conversion, error) {
	media, err := c.Probe(f, at, name)
	if err != nil {
		return Conversion{}, err
	}

	if media.Duration <= 0 || media.Duration > 48*3600 || (media.Video == "" && len(media.Audio) == 0) {
		return Conversion{}, errors.New("unknown duration, it cannot be converted")
	}

	if audio < 0 || audio >= len(media.Audio) {
		audio = 0
	}

	switch height {
	case 1080, 720, 480, 360:
	default:
		height = 1080
	}
	s := &session{id: newID(), from: f, at: at, name: name, media: media, height: height, audio: audio, asked: time.Now()}

	if s.secret, err = f.protected(at.Root, path.Join(clean(at.Dir), name)); err != nil {
		return Conversion{}, err
	}

	switch media.Video {
	case "h264", "hevc", "vp9", "av1": // not every profile of them: Segment falls back when one fails
		s.decode = c.gpu
	}
	s.dir = filepath.Join(c.dir, s.id)
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return Conversion{}, errors.New("it cannot be converted: no space left")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessions[s.id] = s

	return Conversion{s.id, media.Duration, segmentTime, s.count()}, nil
}

func (s *session) count() int { return int(math.Ceil(s.media.Duration / segmentTime)) }

func (s *session) segment(n int) string { return filepath.Join(s.dir, strconv.Itoa(n)+".ts") }

func (s *session) running() bool {
	if s.process == nil {
		return false
	}

	select {
	case <-s.ended:
		return false
	default:
		return true
	}
}

// advance notes what the process has finished. Segments may be deleted after that.
func (s *session) advance() int {
	for {
		if _, err := os.Stat(s.segment(s.next)); err != nil {
			return s.next
		}
		s.next++
	}
}

func (s *session) signal(stop bool) {
	if s.running() && s.stopped != stop {
		signal := syscall.SIGCONT

		if stop {
			signal = syscall.SIGSTOP
		}
		s.process.Process.Signal(signal)
		s.stopped = stop
	}
}

func (s *session) kill() {
	if s.running() {
		s.process.Process.Kill()
		<-s.ended
	}
	s.process = nil
}

func (c *Converter) Segment(id string, n int) (Chunk, error) {
	unknown := errors.New("the conversion has ended, start playing again")

	for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		c.mu.Lock()
		s := c.sessions[id]
		if s == nil || n < 0 || n >= s.count() {
			c.mu.Unlock()

			return Chunk{}, unknown
		}
		s.asked, s.wanted = time.Now(), n
		data, err := os.ReadFile(s.segment(n))
		if err == nil {
			c.mu.Unlock()

			return Chunk{Size: int64(len(data)), data: data}, nil
		}

		if !errors.Is(err, fs.ErrNotExist) {
			c.mu.Unlock()

			return Chunk{}, errors.New("unreadable conversion")
		}
		next := s.advance()
		covered := s.process != nil && n >= next && n <= next+ahead // to come, not made and cleared since

		switch {
		case s.running() && covered:
			s.signal(false)
		case covered && s.failure == nil:
			c.mu.Unlock()

			return Chunk{}, nil // the file is a little shorter than it claims
		case covered && s.decode:
			s.decode, s.process = false, nil // the processor may do better
		case covered && !s.walk && n > 0:
			s.walk, s.process = true, nil // some recordings have a single key frame, and seeking lands on nothing
		case covered:
			failure := s.failure
			s.process = nil // another request may try again
			c.mu.Unlock()

			return Chunk{}, failure
		default:
			if err := c.launch(s, n); err != nil {
				c.mu.Unlock()

				return Chunk{}, err
			}
		}
		c.mu.Unlock()
	}

	return Chunk{}, errors.New("the conversion is too slow")
}

// launch runs with the lock held.
func (c *Converter) launch(s *session, n int) error {
	s.kill()

	for _, other := range c.sessions { // one film at a time: the phone plays only one
		if other != s {
			other.kill()
		}
	}
	file, err := open(s.from, s.at, s.name)
	if err != nil {
		return err
	}
	defer file.Close()
	start := strconv.Itoa(n * segmentTime)
	rate := map[int]string{1080: "6M", 720: "3M", 480: "1200k", 360: "700k"}[s.height]
	arguments := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}

	if c.gpu && s.media.Video != "" {
		arguments = append(arguments, "-init_hw_device", "vaapi=gpu:"+renderNode, "-filter_hw_device", "gpu")

		if s.decode {
			arguments = append(arguments, "-hwaccel", "vaapi", "-hwaccel_device", "gpu", "-hwaccel_output_format", "vaapi")
		}
	}

	if s.walk {
		arguments = append(append(arguments, input...), "-ss", start)
	} else {
		arguments = append(append(arguments, "-ss", start), input...)
	}

	if s.media.Video != "" {
		size := fmt.Sprintf(`w=-2:h=min(%d\,ih)`, s.height)
		arguments = append(arguments, "-map", "0:v:0")

		if c.gpu { // frames the card could not decode arrive in memory and are sent to it here
			arguments = append(arguments, "-vf", "format=nv12|vaapi,hwupload,scale_vaapi="+size+":format=nv12", "-c:v", "h264_vaapi")
		} else {
			arguments = append(arguments, "-vf", "scale="+size+",format=yuv420p", "-c:v", "libx264", "-preset", "veryfast")
		}
		arguments = append(arguments, "-b:v", rate, "-maxrate", rate, "-bufsize", rate, "-bf", "0", "-g", "600",
			"-force_key_frames", fmt.Sprintf("expr:gte(t,n_forced*%d)", segmentTime))
	}

	if len(s.media.Audio) > 0 {
		arguments = append(arguments, "-map", fmt.Sprintf("0:a:%d", s.audio), "-c:a", "aac", "-ac", "2", "-b:a", "160k")
	}
	arguments = append(arguments, "-sn", "-dn", "-map_metadata", "-1", "-output_ts_offset", start,
		"-f", "hls", "-hls_time", strconv.Itoa(segmentTime), "-hls_list_size", "0", "-hls_segment_type", "mpegts",
		"-hls_flags", "temp_file", "-start_number", strconv.Itoa(n),
		"-hls_segment_filename", "%d.ts", "run.m3u8")
	target, err := os.OpenRoot(s.dir)
	if err != nil {
		return errors.New("this server cannot convert")
	}
	defer target.Close()
	process, done, err := confined(context.Background(), ffmpeg, confinement{target: target, to: ".", graph: c.gpu && s.media.Video != ""}, arguments...)
	if err != nil {
		return errors.New("this server cannot convert")
	}
	defer done()
	var complaints tail
	process.ExtraFiles = append(process.ExtraFiles, file)
	process.Stderr = &complaints
	if err := process.Start(); err != nil {
		return errors.New("this server cannot convert")
	}
	ended := make(chan struct{})
	s.process, s.next, s.ended, s.failure, s.stopped = process, n, ended, nil, false
	go func() {
		err := process.Wait()
		if err != nil && process.ProcessState.Exited() { // not killed by us
			log.Printf("ffmpeg: %v: %.500s", err, complaints.String())
			s.failure = errors.New("this server does not know how to convert this file")
		}
		close(ended)
	}()

	return nil
}

// Secret says whether a conversion shows a protected file: a code is asked for again when the last one is forgotten.
func (c *Converter) Secret(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sessions[id]

	return s != nil && s.secret
}

func (c *Converter) Stop(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if s := c.sessions[id]; s != nil {
		s.kill()
		os.RemoveAll(s.dir)
		delete(c.sessions, id)
	}
}

// tend holds back a conversion too far ahead, and clears what is no longer needed.
func (c *Converter) tend() {
	c.mu.Lock()
	defer c.mu.Unlock()

	for id, s := range c.sessions {
		s.advance() // before anything is deleted
		idle := time.Since(s.asked)

		switch {
		case idle > forgetAfter:
			s.kill()
			os.RemoveAll(s.dir)
			delete(c.sessions, id)
			continue
		case idle > pauseAfter:
			s.kill() // asking for a segment starts it again
		default:
			s.signal(s.advance() > s.wanted+ahead)
		}
		made, _ := filepath.Glob(filepath.Join(s.dir, "*.ts"))

		for _, name := range made {
			n, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(name), ".ts"))
			if err == nil && (n < s.wanted-behind || n > s.wanted+3*ahead) {
				os.Remove(name)
			}
		}
	}
}
