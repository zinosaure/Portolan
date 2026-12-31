package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Many sites send a video as a list of small pieces (HLS) instead of one file. The pieces are fetched
// here, like any download: same checks of the address, same headers, and kept until the last one so that
// a stop loses nothing. ffmpeg then joins them, without the network and without converting anything.
const (
	streaming  = "video"
	sounding   = "sound"
	atOnce     = 4         // pieces fetched together
	maxPiece   = 512 << 20 // far more than any real one
	maxPieces  = 100_000
	maxChoices = 1000     // versions of one video
	maxNames   = 32 << 20 // bytes of addresses in one list
)

var (
	errProtected = permanent("video under a digital lock (DRM): it cannot be downloaded")
	errLive      = permanent("live broadcast: it has no end and cannot be downloaded")

	attribute = regexp.MustCompile(`([A-Z0-9-]+)=("[^"]*"|[^,]*)`)
)

// playlist is either a choice of versions, or the pieces of one.
type playlist struct {
	versions []version
	sounds   map[string]string // kept apart from the picture: group -> its list
	pieces   []piece
}

type version struct {
	address, sound string
	height, rate   int
}

type piece struct {
	address  string
	from, to int64 // of the file at this address; to is 0 for all of it
	key      string
	iv       []byte
}

func (p playlist) heights() []int {
	heights := []int{}

	for _, v := range p.versions {
		if v.height > 0 && !slices.Contains(heights, v.height) {
			heights = append(heights, v.height)
		}
	}

	return heights
}

// choose picks the best version no higher than asked for, 0 being the best of all.
func (p playlist) choose(height int) version {
	for _, v := range p.versions {
		if height == 0 || v.height <= height {
			return v
		}
	}

	return p.versions[len(p.versions)-1]
}

func attributes(line string) map[string]string {
	found := map[string]string{}

	for _, one := range attribute.FindAllStringSubmatch(line, -1) {
		found[one[1]] = strings.Trim(one[2], `"`)
	}

	return found
}

func parsePlaylist(text, from string) (playlist, error) {
	base, err := url.Parse(from)
	if err != nil {
		return playlist{}, permanent("invalid address")
	}

	if strings.Contains(text, "<MPD") {
		return playlist{}, permanent("DASH format, not supported yet")
	}

	if !strings.HasPrefix(strings.TrimPrefix(text, "\ufeff"), "#EXTM3U") {
		return playlist{}, permanent("this video is not recognised")
	}
	named := 0
	resolve := func(address string) string {
		if to, err := base.Parse(address); err == nil && (to.Scheme == "http" || to.Scheme == "https") {
			whole := to.String()
			named += len(whole)

			return whole
		}

		return ""
	}
	p := playlist{sounds: map[string]string{}}
	var next version
	var one piece
	var head string // the start every piece needs, written once
	key, iv, sequence, ended, ranged := "", []byte(nil), uint64(0), false, false
	last := map[string]int64{} // where the previous range of an address stopped

	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		tag, rest, _ := strings.Cut(line, ":")

		// Here rather than at the end: a list made for it would fill the memory first.
		if len(p.pieces) > maxPieces || len(p.versions)+len(p.sounds) > maxChoices || named > maxNames || len(line) > 16<<10 {
			return playlist{}, permanent("this video is not recognised")
		}

		switch {
		case line == "":
		case tag == "#EXT-X-KEY" || tag == "#EXT-X-SESSION-KEY":
			a := attributes(rest)
			// AES-128 with its key at a plain address is part of the format. The rest is there to keep out.
			switch format := a["KEYFORMAT"]; {
			case a["METHOD"] == "NONE":
				key = ""
			case a["METHOD"] != "AES-128" || format != "" && format != "identity" || resolve(a["URI"]) == "":
				return playlist{}, errProtected
			default:
				key = resolve(a["URI"])
				iv, _ = hex.DecodeString(strings.TrimPrefix(strings.ToLower(a["IV"]), "0x"))
			}
		case tag == "#EXT-X-STREAM-INF":
			a := attributes(rest)
			next = version{sound: a["AUDIO"]}
			next.rate, _ = strconv.Atoi(a["BANDWIDTH"])

			if width, height, found := strings.Cut(a["RESOLUTION"], "x"); found {
				w, _ := strconv.Atoi(width)
				h, _ := strconv.Atoi(height)
				next.height = min(w, h) // a video filmed upright
			}
		case tag == "#EXT-X-MEDIA":
			if a := attributes(rest); a["TYPE"] == "AUDIO" && a["URI"] != "" {
				if _, known := p.sounds[a["GROUP-ID"]]; !known || a["DEFAULT"] == "YES" {
					p.sounds[a["GROUP-ID"]] = resolve(a["URI"])
				}
			}
		case tag == "#EXT-X-MEDIA-SEQUENCE":
			sequence, _ = strconv.ParseUint(rest, 10, 64)
		case tag == "#EXT-X-MAP":
			a := attributes(rest)
			if start := a["URI"] + a["BYTERANGE"]; start != head {
				head = start
				begin := piece{address: resolve(a["URI"]), key: key, iv: iv}

				if a["BYTERANGE"] != "" {
					begin.from, begin.to = byteRange(a["BYTERANGE"], 0)
				}
				p.pieces = append(p.pieces, begin)
			}
		case tag == "#EXT-X-BYTERANGE":
			ranged = true
			one.from, one.to = byteRange(rest, -1)
		case tag == "#EXT-X-ENDLIST":
			ended = true
		case strings.HasPrefix(line, "#"):
		case next.rate > 0 || next.height > 0:
			next.address = resolve(line)
			p.versions = append(p.versions, next)
			next = version{}
		default:
			one.address = resolve(line)

			if ranged {
				if one.from < 0 { // right after the previous one
					one.to += last[one.address] - one.from
					one.from = last[one.address]
				}
				last[one.address] = one.to
			}

			if one.key = key; key != "" {
				if one.iv = iv; len(iv) != aes.BlockSize {
					one.iv = binary.BigEndian.AppendUint64(make([]byte, 8), sequence)
				}
			}
			p.pieces = append(p.pieces, one)
			one, ranged = piece{}, false
			sequence++
		}
	}

	for _, v := range p.versions {
		if v.address == "" {
			return playlist{}, permanent("this video is not recognised")
		}
	}

	for _, one := range p.pieces {
		if one.address == "" {
			return playlist{}, permanent("this video is not recognised")
		}
	}

	switch {
	case len(p.versions) == 0 && len(p.pieces) == 0:
		return playlist{}, permanent("this video is not recognised")
	case len(p.versions) == 0 && !ended:
		return playlist{}, errLive
	}
	slices.SortStableFunc(p.versions, func(a, b version) int {
		if a.height != b.height {
			return b.height - a.height
		}

		return b.rate - a.rate
	})

	return p, nil
}

// byteRange reads "length@start". Without a start, `missing` takes its place and `to` counts from there.
func byteRange(text string, missing int64) (from, to int64) {
	length, start, found := strings.Cut(text, "@")
	size, _ := strconv.ParseInt(length, 10, 64)

	if from = missing; found {
		from, _ = strconv.ParseInt(start, 10, 64)
	}

	return from, from + size
}

// source is where a video comes from, and what its site needs to recognise the phone.
type source struct {
	url     *url.URL
	headers map[string]string
}

func newSource(address string, headers map[string]string) (source, error) {
	u, err := url.Parse(address)
	if err != nil {
		return source{}, permanent("invalid address")
	}

	return source{u, headers}, nil
}

// request asks for an address that a list named. The list may come from anyone, so the cookies only go back to the
// site they are for, and never in clear when it was not.
func (s source) request(ctx context.Context, address string) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, permanent("invalid address")
	}

	for name, value := range s.headers {
		request.Header.Set(name, value)
	}

	if to := request.URL; !strings.EqualFold(to.Host, s.url.Host) || to.Scheme != "https" && s.url.Scheme == "https" {
		request.Header.Del("Cookie")
	}

	return request, nil
}

// load writes one address whole, or a part of it. It goes straight to its file: held in memory, a few large pieces
// would fill it.
func (m *Manager) load(ctx context.Context, s source, address string, from, to, limit int64, out io.Writer) error {
	ctx, stop := context.WithTimeout(ctx, 10*time.Minute)
	defer stop()
	request, err := s.request(ctx, address)
	if err != nil {
		return err
	}

	if to > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, to-1))
	}
	response, err := m.out(ctx).Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	switch code := response.StatusCode; {
	case code == http.StatusTooManyRequests || code == http.StatusRequestTimeout || code >= 500:
		return fmt.Errorf("the site answers %s", response.Status)
	case code != http.StatusOK && code != http.StatusPartialContent:
		return permanent("the site refuses the video: " + response.Status)
	}
	silence := time.AfterFunc(m.stall, stop) // a site that says nothing more is given up
	defer silence.Stop()
	body := io.Reader(counted{ctx, response.Body, func(int64) error {
		silence.Reset(m.stall)

		return nil
	}})

	if to > 0 && response.StatusCode == http.StatusOK { // the site sent all of it
		if _, err := io.CopyN(io.Discard, body, from); err != nil {
			return io.ErrUnexpectedEOF
		}
		body = io.LimitReader(body, to-from)
	}
	n, err := io.Copy(out, io.LimitReader(body, limit+1))
	if err != nil {
		return err
	}

	if n > limit {
		return permanent("this video is not recognised")
	}

	if to > 0 && n != to-from {
		return io.ErrUnexpectedEOF
	}

	return nil
}

// insist tries again after a failure that may pass. Each try starts from nothing.
func (m *Manager) insist(ctx context.Context, try func() error) error {
	for failures := 1; ; failures++ {
		err := try()
		var final permanent
		if errors.As(err, &final) {
			return final
		}

		if err == nil || ctx.Err() != nil {
			return err
		}

		if failures >= tries {
			return fmt.Errorf("connection lost: %w", err)
		}

		select {
		case <-ctx.Done():
		case <-time.After(m.backoff << failures):
		}
	}
}

// small loads something that fits in memory.
func (m *Manager) small(ctx context.Context, s source, address string, limit int64) ([]byte, error) {
	var out bytes.Buffer
	err := m.insist(ctx, func() error {
		out.Reset()

		return m.load(ctx, s, address, 0, 0, limit, &out)
	})

	return out.Bytes(), err
}

func (m *Manager) playlist(ctx context.Context, s source, address string) (playlist, error) {
	text, err := m.small(ctx, s, address, 16<<20)
	if err != nil {
		return playlist{}, err
	}

	return parsePlaylist(string(text), address)
}

// Heights says at once whether a video can be downloaded, and the versions to choose from.
func (m *Manager) Heights(o Order) ([]int, error) {
	ctx, stop := context.WithTimeout(m.through(m.ctx, o.Exit, o.Way), 15*time.Second)
	defer stop()
	from, err := newSource(o.URL, kept(o.Headers))
	if err != nil {
		return nil, err
	}
	p, err := m.playlist(ctx, from, o.URL)
	if err != nil {
		return nil, err
	}

	if len(p.versions) > 0 { // the locks show in the lists of the pieces only
		if _, err := m.playlist(ctx, from, p.choose(0).address); err != nil {
			return nil, err
		}
	}

	return p.heights(), nil
}

// video fetches the pieces that are not there yet, then joins them.
func (m *Manager) video(ctx context.Context, r *record) (string, error) {
	target, err := m.goal(r)
	if err != nil {
		return "", err
	}
	defer target.Close()
	if err := target.Mkdir(r.part(), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", explain(err)
	}
	from, err := newSource(r.URL, r.Headers)
	if err != nil {
		return "", err
	}
	p, err := m.playlist(ctx, from, r.URL)
	if err != nil {
		return "", err
	}
	tracks := [][]piece{p.pieces}

	if len(p.versions) > 0 {
		v := p.choose(r.Height)

		if r.Sound {
			v = p.versions[len(p.versions)-1] // the same sound with less around it
		}
		addresses := []string{v.address}

		if sound := p.sounds[v.sound]; sound != "" && sound != v.address {
			addresses = append(addresses, sound)

			if r.Sound {
				addresses = addresses[1:]
			}
		}
		tracks = nil

		for _, address := range addresses {
			one, err := m.playlist(ctx, from, address)
			if err != nil {
				return "", err
			}

			if len(one.pieces) == 0 {
				return "", permanent("this video is not recognised")
			}
			tracks = append(tracks, one.pieces)
		}
	}
	if err := m.collect(ctx, r, from, target, tracks); err != nil {
		return "", explain(err)
	}
	whole := r.received.Load()

	if !r.Sound { // read once to join it, and again to put its index at the beginning
		whole *= 2
	}

	if err := join(ctx, target, r.part(), tracks, r.Sound, r.joins(whole)); err != nil {
		return "", explain(err)
	}

	return m.joined(target, r)
}

// joined puts what ffmpeg made in its place, and clears the rest.
func (m *Manager) joined(target *os.Root, r *record) (string, error) {
	name, err := place(target, path.Join(r.part(), joinedName), target, r.Name)
	if err == nil {
		target.RemoveAll(r.part())
	}

	return name, explain(err)
}

// soundOf keeps the sound of a video that was downloaded whole.
func (m *Manager) soundOf(ctx context.Context, target *os.Root, r *record) (string, error) {
	file, err := target.Open(r.file())
	if err != nil {
		return "", explain(err)
	}
	defer file.Close()
	if err := mux(ctx, target, r.part(), r.joins(r.received.Load()), []string{"-protocol_whitelist", "fd", "-format_whitelist", "mov,matroska,webm,mpegts,ogg,mp3,aac,wav,flac",
		"-fd", "5", "-i", "fd:"}, soundOnly, file); err != nil {
		return "", explain(err)
	}

	return m.joined(target, r)
}

func pieceName(track, i int) string { return fmt.Sprintf("%d-%06d", track, i) }

// collect fetches several pieces at once. Each one is there whole or not at all.
func (m *Manager) collect(ctx context.Context, r *record, from source, target *os.Root, tracks [][]piece) error {
	var workers sync.WaitGroup
	defer workers.Wait() // none may write any more once this returns
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	total, done, received := 0, 0, int64(0)
	keys := map[string][]byte{}
	type want struct {
		piece
		name string
	}
	var wanted []want

	for t, pieces := range tracks {
		total += len(pieces)

		for i, one := range pieces {
			if info, err := target.Lstat(path.Join(r.part(), pieceName(t, i))); err == nil {
				done, received = done+1, received+info.Size()
				continue
			}

			if one.key != "" && keys[one.key] == nil {
				key, err := m.small(ctx, from, one.key, 1024)
				if err != nil {
					return err
				}

				if len(key) != aes.BlockSize {
					return errProtected
				}
				keys[one.key] = key
			}
			wanted = append(wanted, want{one, path.Join(r.part(), pieceName(t, i))})
		}
	}
	progress := r.progress()
	r.received.Store(received)
	todo, results := make(chan want), make(chan int64)
	go func() {
		defer close(todo)

		for _, w := range wanted {
			select {
			case todo <- w:
			case <-ctx.Done():
				return
			}
		}
	}()

	for range atOnce {
		workers.Go(func() {
			for w := range todo {
				size, err := contained(func() (int64, error) { return m.piece(ctx, from, w.piece, keys[w.key], target, w.name) })
				if err != nil {
					stop(err)
				}

				select {
				case results <- size:
				case <-ctx.Done():
					return
				}
			}
		})
	}

	for range wanted {
		select {
		case size := <-results:
			done, received = done+1, received+size
			progress(size)
			m.mu.Lock()
			r.Size = max(received*int64(total)/int64(done), received) // the rest is likely the same
			m.mu.Unlock()

			if left := r.Size - received; uint64(left+r.Size) > m.room(r) { // joining takes as much again
				stop(syscall.ENOSPC)
			}
		case <-ctx.Done():
		}

		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
	}
	m.resize(r, received)

	return nil
}

// piece fetches one, opens its lock when it has one, and puts it in its place once whole.
func (m *Manager) piece(ctx context.Context, from source, one piece, key []byte, target *os.Root, name string) (int64, error) {
	file, err := exactly(target, name+".tmp", os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	size := int64(0)
	err = m.insist(ctx, func() error {
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := file.Truncate(0); err != nil {
			return err
		}

		if one.key == "" {
			return m.load(ctx, from, one.address, one.from, one.to, maxPiece, file)
		}
		opened, err := newUnlocker(file, key, one.iv)
		if err != nil {
			return err
		}
		if err := m.load(ctx, from, one.address, one.from, one.to, maxPiece, opened); err != nil {
			return err
		}

		return opened.finish()
	})
	if err != nil {
		return 0, err
	}

	if info, err := file.Stat(); err == nil {
		size = info.Size()
	}

	return size, target.Rename(name+".tmp", name)
}

// unlocker decrypts AES-128 in CBC as it comes, keeping back the last block, whose end is only padding.
type unlocker struct {
	out  io.Writer
	mode cipher.BlockMode
	held []byte
}

func newUnlocker(out io.Writer, key, iv []byte) (*unlocker, error) {
	block, err := aes.NewCipher(key)
	if err != nil || len(iv) != aes.BlockSize {
		return nil, permanent("unreadable piece of video")
	}

	return &unlocker{out: out, mode: cipher.NewCBCDecrypter(block, iv)}, nil
}

func (u *unlocker) Write(p []byte) (int, error) {
	u.held = append(u.held, p...)

	if whole := (len(u.held) - 1) / aes.BlockSize * aes.BlockSize; whole > 0 {
		u.mode.CryptBlocks(u.held[:whole], u.held[:whole])

		if _, err := u.out.Write(u.held[:whole]); err != nil {
			return 0, err
		}
		u.held = append(u.held[:0], u.held[whole:]...)
	}

	return len(p), nil
}

func (u *unlocker) finish() error {
	if len(u.held) != aes.BlockSize {
		return permanent("unreadable piece of video")
	}
	u.mode.CryptBlocks(u.held, u.held)
	padding := int(u.held[len(u.held)-1])
	if padding == 0 || padding > aes.BlockSize {
		return permanent("unreadable piece of video")
	}
	_, err := u.out.Write(u.held[:len(u.held)-padding])

	return err
}

// join hands the pieces one after the other to ffmpeg, picture and sound each through its own pipe.
func join(ctx context.Context, target *os.Root, part string, tracks [][]piece, sound bool, read func(int64)) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var arguments []string
	var ends []*os.File
	defer func() {
		for _, end := range ends {
			end.Close()
		}
	}()

	for t, pieces := range tracks {
		out, in, err := os.Pipe()
		if err != nil {
			return err
		}
		ends = append(ends, out)
		go func() {
			defer in.Close()

			for i := range pieces {
				file, err := target.Open(path.Join(part, pieceName(t, i)))
				if err != nil {
					stop()

					return
				}
				_, err = io.Copy(in, file)
				file.Close()
				if err != nil { // ffmpeg is gone, and says why
					return
				}
			}
		}()
		arguments = append(arguments, "-protocol_whitelist", "pipe", "-format_whitelist", "mpegts,mov,aac,mp3,ac3,eac3",
			"-i", "pipe:"+strconv.Itoa(5+t))
	}
	maps := []string{"-map", "0:v:0?", "-map", strconv.Itoa(len(tracks)-1) + ":a:0?"}

	if sound {
		maps = soundOnly
	}

	return mux(ctx, target, part, read, arguments, maps, ends...)
}

// readBy is how many bytes a program has read so far, from files and pipes alike.
func readBy(pid int) (read int64) {
	if file, err := os.Open("/proc/" + strconv.Itoa(pid) + "/io"); err == nil {
		defer file.Close()
		fmt.Fscanf(file, "rchar: %d", &read)
	}

	return read
}

const joinedName = "joined.mp4"

var soundOnly = []string{"-map", "0:a:0", "-vn"}

// mux runs ffmpeg on files already open, given from descriptor 5 on.
func mux(ctx context.Context, target *os.Root, part string, read func(int64), input, maps []string, files ...*os.File) error {
	arguments := append([]string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y"}, input...)
	arguments = append(append(arguments, maps...), "-c", "copy", "-movflags", "+faststart", "-f", "mp4", joinedName)
	command, done, err := confined(ctx, ffmpeg, confinement{target: target, to: part}, arguments...)
	if err != nil {
		return err
	}
	defer done()
	command.ExtraFiles = append(command.ExtraFiles, files...)
	var complaints tail
	command.Stderr = &complaints
	if err := command.Start(); err != nil {
		return err
	}
	release, ended := held(command, target), make(chan struct{})
	go func() {
		for {
			select {
			case <-ended:
				return
			case <-time.After(500 * time.Millisecond):
				read(readBy(command.Process.Pid))
			}
		}
	}()
	err = command.Wait()
	close(ended)
	release()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		switch said := complaints.String(); {
		case strings.Contains(said, "No space left"):
			return syscall.ENOSPC
		case strings.Contains(said, "matches no streams"):
			return permanent("this video has no sound")
		}

		return fmt.Errorf("the video cannot be put together (%.200s)", strings.TrimSpace(complaints.String()))
	}

	return nil
}
