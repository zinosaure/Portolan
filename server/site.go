package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// YouTube and other platforms have their own ways to send a video, which yt-dlp knows. It is a large
// program that reads what sites send, and it updates itself: it runs confined to the folder it fills, and
// its only way out is a proxy of ours that refuses the internal network, as every download does.
const python = "/usr/bin/python3"

var (
	errNoTool   = errors.New("the tool for this site is still being installed, try again in a minute")
	errSitesOff = permanent("videos of this site are switched off on this server")
)

// gate is that proxy, for one run.
func (m *Manager) gate(ctx context.Context) (*http.Server, int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, 0, err
	}
	transport := m.out(ctx).Transport.(*http.Transport)
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			if !r.URL.IsAbs() {
				http.Error(w, "proxy only", http.StatusBadRequest)

				return
			}
			r.Header.Del("Proxy-Connection")
			response, err := transport.RoundTrip(r)
			if err != nil {
				http.Error(w, "unreachable", http.StatusBadGateway)

				return
			}
			defer response.Body.Close()

			for name, values := range response.Header {
				w.Header()[name] = values
			}
			w.WriteHeader(response.StatusCode)
			io.Copy(w, response.Body)

			return
		}
		site, err := transport.DialContext(r.Context(), "tcp", r.Host)
		if err != nil {
			http.Error(w, "unreachable", http.StatusBadGateway)

			return
		}
		defer site.Close()
		ours, buffered, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer ours.Close()

		if _, err := io.WriteString(ours, "HTTP/1.1 200 OK\r\n\r\n"); err != nil {
			return
		}
		go func() {
			io.Copy(site, buffered)
			closeWrite(site)
		}()
		io.Copy(ours, site)
	})}
	go server.Serve(listener)

	return server, listener.Addr().(*net.TCPAddr).Port, nil
}

// ytdlp prepares a run in this folder, where it keeps its temporary files too.
func (m *Manager) ytdlp(ctx context.Context, target *os.Root, dir, absolute string, arguments ...string) (run func(lines func(string)) error, done func(), err error) {
	if !m.sites {
		return nil, nil, errSitesOff
	}
	tool := m.tools.Folder()
	if tool == "" {
		return nil, nil, errNoTool
	}
	proxy, port, err := m.gate(ctx)
	if err != nil {
		return nil, nil, err
	}
	command, finished, err := confined(ctx, python, confinement{target: target, to: dir}, append([]string{"-P", "-B", "-m", "yt_dlp", "--ignore-config", "--no-plugin-dirs",
		"--no-cache-dir", "--no-playlist", "--playlist-items", "1", "--socket-timeout", "30", "--proxy", "http://127.0.0.1:" + strconv.Itoa(port)}, arguments...)...)
	if err != nil {
		proxy.Close()

		return nil, nil, err
	}
	command.Env = append(command.Env, "PATH=/usr/bin", "PYTHONPATH="+tool, "HOME="+absolute, "TMPDIR="+absolute, "DENO_DIR="+absolute+"/deno",
		"DENO_NO_UPDATE_CHECK=1", confinedTools+"="+tool, confinedPort+"="+strconv.Itoa(port))
	// It starts others, which have to go with it.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = 5 * time.Second
	run = func(lines func(string)) error {
		var complaints tail
		command.Stderr = &complaints
		out, err := command.StdoutPipe()
		if err != nil {
			return err
		}
		if err := command.Start(); err != nil {
			return err
		}
		release := func() {}

		if target != nil {
			release = held(command, target)
		}
		reader := bufio.NewReaderSize(io.LimitReader(out, 64<<20), 1<<20)

		for {
			line, err := reader.ReadString('\n')
			if line = strings.TrimSpace(line); line != "" {
				lines(line)
			}
			if err != nil {
				break
			}
		}
		release()

		if err := command.Wait(); err != nil {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}

			return siteError(complaints.String())
		}

		return nil
	}

	return run, func() { finished(); proxy.Close() }, nil
}

// siteError keeps the last thing yt-dlp complained about, in words for the phone when they are known.
func siteError(complaints string) error {
	last := ""

	for line := range strings.Lines(complaints) {
		if text, found := strings.CutPrefix(line, "ERROR: "); found {
			last = strings.TrimSpace(text)
		}
	}

	for part, text := range map[string]string{
		"DRM": string(errProtected), "Unsupported URL": "no video recognised on this page",
		"not a bot": "the site asks to prove you are not a robot, try again later", "Private video": "private video",
		"Video unavailable": "video unavailable", "members-only": "video for members only", "confirm your age": "video for signed-in adults only",
		"No video formats": "no video recognised on this page", "is not available in your country": "video blocked in this country",
		"No space left": "not enough space left on this disk", "live event will begin": "the live broadcast has not started",
	} {
		if strings.Contains(last, part) {
			return permanent(text)
		}
	}

	return fmt.Errorf("the video cannot be fetched (%.200s)", last)
}

var vimeo = regexp.MustCompile(`^https?://(?:www\.)?vimeo\.com/(?:[a-z]+/[\w-]+/(?:videos?/)?)?(\d+)(?:/([0-9a-f]+))?`)

// readable is the address yt-dlp is given. The pages of Vimeo ask to log in, its player does not.
func readable(address string) string {
	if found := vimeo.FindStringSubmatch(address); found != nil {
		address = "https://player.vimeo.com/video/" + found[1]

		if found[2] != "" {
			address += "?h=" + found[2]
		}
	}

	return address
}

// Offer is what a video can be had as.
type Offer struct {
	Title   string `json:"title"`
	Heights []int  `json:"heights"` // the best first
}

// Look asks what a page offers, without downloading.
func (m *Manager) Look(o Order) (Offer, error) {
	ctx, stop := context.WithTimeout(m.through(m.ctx, o.Exit, o.Way), 26*time.Second)
	defer stop()

	if !m.sites {
		return Offer{}, errSitesOff
	}

	if m.tools.Folder() == "" {
		return Offer{}, errNoTool
	}
	scratch, err := os.MkdirTemp(m.tools.dir, "look-")
	if err != nil {
		return Offer{}, err
	}
	defer os.RemoveAll(scratch)
	root, err := os.OpenRoot(scratch)
	if err != nil {
		return Offer{}, err
	}
	defer root.Close()
	run, done, err := m.ytdlp(ctx, root, ".", scratch, append(referer(kept(o.Headers)), "-J", "--", readable(o.URL))...)
	if err != nil {
		return Offer{}, err
	}
	defer done()
	var found struct {
		Title   string
		Live    bool `json:"is_live"`
		Formats []struct {
			Height, Width int
			Video         string `json:"vcodec"`
		}
	}
	text := ""
	if err := run(func(line string) { text = line }); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return Offer{}, errors.New("the site takes too long to answer")
		}

		return Offer{}, err
	}

	if json.Unmarshal([]byte(text), &found) != nil {
		return Offer{}, permanent("no video recognised on this page")
	}

	if found.Live {
		return Offer{}, errLive
	}
	offer := Offer{Title: found.Title, Heights: []int{}}

	for _, f := range found.Formats {
		if height := min(f.Height, f.Width); height >= 100 && f.Video != "none" && !slices.Contains(offer.Heights, height) {
			offer.Heights = append(offer.Heights, height)
		}
	}
	slices.SortFunc(offer.Heights, func(a, b int) int { return b - a })

	return offer, nil
}

// referer names the page around the player: some videos only play where they were put.
func referer(headers map[string]string) []string {
	if from := headers["Referer"]; strings.HasPrefix(from, "http") && !strings.ContainsAny(from, "\r\n") {
		return []string{"--add-headers", "Referer:" + from}
	}

	return nil
}

// site has yt-dlp download the video of a page, or only its sound. It goes on where it stopped.
func (m *Manager) site(ctx context.Context, r *record) (string, error) {
	target, err := m.goal(r)
	if err != nil {
		return "", err
	}
	defer target.Close()
	absolute, err := realRoot(target)
	if err != nil {
		return "", err
	}
	if err := target.Mkdir(r.part(), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", explain(err)
	}
	arguments := []string{"--no-simulate", "--progress", "--newline", "--quiet", "--no-warnings", "--concurrent-fragments", "4",
		"--print", "before_dl:size %(filesize,filesize_approx|0)s", "--print", "post_process:join", "--progress-template", "download:at %(progress.downloaded_bytes|0)s %(progress.total_bytes,progress.total_bytes_estimate|0)s %(info.format_id)s",
		"--match-filters", "!is_live", "--no-mtime", "-o", "media.%(ext)s"}

	if r.Sound {
		arguments = append(arguments, "-f", "ba[ext=m4a]/ba/b", "-x")
	} else {
		best := "bv*+ba/b"

		if r.Height > 0 { // the width counts for a video that stands up
			h := strconv.Itoa(r.Height)
			best = "bv*[height<=" + h + "]+ba/bv*[width<=" + h + "]+ba/b[height<=" + h + "]/bv*+ba/b"
		}
		arguments = append(arguments, "-f", best, "-S", "res,ext:mp4:m4a", "--merge-output-format", "mp4")
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	run, done, err := m.ytdlp(ctx, target, r.part(), filepath.Join(absolute, r.part()), append(append(arguments, referer(r.Headers)...), "--", readable(r.URL))...)
	if err != nil {
		return "", err
	}
	defer done()
	progress, before, last, part, told := r.progress(), int64(0), int64(0), "", int64(0)
	err = run(func(line string) {
		words := strings.Fields(line + " 0 0 -")
		value, _ := strconv.ParseFloat(words[1], 64)
		whole, _ := strconv.ParseFloat(words[2], 64)
		at := int64(value)

		switch words[0] {
		case "size":
			told = at
			m.mu.Lock()
			r.Size = at
			m.mu.Unlock()

			if uint64(at) > m.room(r) {
				stop(syscall.ENOSPC)
			}
		case "join": // by a program of its own, out of our sight
			r.speed.Store(0)
			r.joining.Store(-1)
		case "at": // the picture first, then the sound from zero again. Pieces fetched together report out of order.
			if words[3] != part {
				before, last, part = before+last, 0, words[3]
			}

			if at > last {
				progress(at - last)
				last = at
			}
			m.mu.Lock()
			r.Size = max(told, before+int64(whole), before+last)
			m.mu.Unlock()

			if m.room(r) == 0 {
				stop(syscall.ENOSPC)
			}
		}
	})
	if err != nil {
		return "", explain(err)
	}
	entries, err := fs.ReadDir(target.FS(), r.part())
	if err != nil {
		return "", explain(err)
	}

	for _, e := range entries {
		extension := path.Ext(e.Name())
		if e.Name() != "media"+extension || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return "", explain(err)
		}
		m.resize(r, info.Size())
		r.received.Store(info.Size())
		name, err := place(target, path.Join(r.part(), e.Name()), target, strings.TrimSuffix(r.Name, path.Ext(r.Name))+extension)
		if err == nil {
			target.RemoveAll(r.part())
		}

		return name, explain(err)
	}

	return "", errLive // the only one left out on purpose
}
