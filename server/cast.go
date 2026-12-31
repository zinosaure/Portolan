package main

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A television is given an address, and fetches the film by itself: it has no key, and seals nothing. So a paired phone asks for
// a ticket, an address nobody can guess, good for one film, for a few hours, inside the local network only.
const (
	castLife = 12 * time.Hour
	mostCast = 20
)

type Casts struct {
	folders   *Folders
	converter *Converter

	mu  sync.Mutex
	all map[string]*ticket
}

type ticket struct {
	at         Folder
	name       string
	kind       string // what the television is told it is
	until      time.Time
	conversion *Conversion // when it cannot read the file itself
	subtitles  []Item
}

// Cast is what the phone tells the television.
type Cast struct {
	Ticket    string   `json:"ticket"`
	Path      string   `json:"path"` // after the local address of this server
	Type      string   `json:"type"`
	Duration  float64  `json:"duration"`
	Converted bool     `json:"converted"`
	Subtitles []string `json:"subtitles"` // their paths, in the order they were given
}

// castable says how every Chromecast can play a file as it is, or nothing. The later ones know more: they get a conversion all
// the same, since nothing tells them apart from here.
func castable(name string, media Media) string {
	sound := ""

	if len(media.Audio) > 0 {
		sound = media.Audio[0].Codec
	}

	switch extension := strings.ToLower(path.Ext(name)); {
	case media.Video == "h264" && slices.Contains([]string{".mp4", ".m4v", ".mov"}, extension) && slices.Contains([]string{"", "aac", "mp3"}, sound):
		return "video/mp4"
	case media.Video == "vp8" && extension == ".webm" && slices.Contains([]string{"", "vorbis", "opus"}, sound):
		return "video/webm"
	case media.Video != "":
		return ""
	case extension == ".mp3" && sound == "mp3":
		return "audio/mpeg"
	case slices.Contains([]string{".m4a", ".mp4", ".aac"}, extension) && sound == "aac":
		return "audio/mp4"
	case extension == ".flac" && sound == "flac":
		return "audio/flac"
	case extension == ".wav" && strings.HasPrefix(sound, "pcm_"):
		return "audio/wav"
	case slices.Contains([]string{".ogg", ".opus"}, extension) && slices.Contains([]string{"vorbis", "opus"}, sound):
		return "audio/ogg"
	}

	return ""
}

// Open gives a ticket. A height asks for a conversion even if the file would do.
func (c *Casts) Open(f *Folders, at Folder, name string, height, audio int, subtitles []Item) (Cast, error) {
	target, err := f.path(Item{at.Dir, name})
	if err != nil {
		return Cast{}, err
	}
	secret, err := f.protected(at.Root, target)
	if err != nil {
		return Cast{}, err
	}

	if secret { // the code would no longer mean anything
		return Cast{}, errors.New("what is behind a code is not sent to a television")
	}
	media, err := c.converter.Probe(f, at, name)
	if err != nil {
		return Cast{}, err
	}
	t := &ticket{at: at, name: name, kind: castable(name, media), until: time.Now().Add(castLife)}

	if t.kind == "" || height > 0 || audio > 0 {
		conversion, err := c.converter.Start(f, at, name, cmp.Or(height, 1080), audio)
		if err != nil {
			return Cast{}, err
		}
		t.conversion, t.kind = &conversion, "application/x-mpegURL"
	}

	for _, one := range subtitles {
		if _, err := f.path(one); err != nil || !subtitleName.MatchString(one.Name) {
			return Cast{}, errors.New("invalid name")
		}
		t.subtitles = append(t.subtitles, one)
	}
	id := rand.Text()
	c.mu.Lock()
	defer c.mu.Unlock()

	for old, other := range c.all {
		if time.Now().After(other.until) || len(c.all) >= mostCast {
			c.drop(old)
		}
	}
	c.all[id] = t
	cast := Cast{Ticket: id, Path: "/cast/" + id + "/film", Type: t.kind, Duration: media.Duration, Converted: t.conversion != nil, Subtitles: []string{}}

	if t.conversion != nil {
		cast.Path = "/cast/" + id + "/film.m3u8"
	}

	for i := range t.subtitles {
		cast.Subtitles = append(cast.Subtitles, fmt.Sprintf("/cast/%s/%d.vtt", id, i))
	}

	return cast, nil
}

var subtitleName = regexp.MustCompile(`(?i)\.(srt|vtt)$`)

// drop runs with the lock held.
func (c *Casts) drop(id string) {
	if t := c.all[id]; t != nil {
		if t.conversion != nil {
			c.converter.Stop(t.conversion.ID)
		}
		delete(c.all, id)
	}
}

func (c *Casts) Close(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drop(id)
}

func (c *Casts) serve(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	t := c.all[r.PathValue("ticket")]
	c.mu.Unlock()

	if t == nil || time.Now().After(t.until) {
		http.NotFound(w, r)

		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(castLife)) // a film on pause keeps its connection
	// Televisions run a web page, which reads lists and subtitles only when it is told that it may.
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges")
	w.Header().Set("Cache-Control", "private, no-store")
	what := r.PathValue("what")
	name, extension, _ := strings.Cut(what, ".")
	number, err := strconv.Atoi(name)

	switch {
	case what == "film" && t.conversion == nil:
		c.send(w, r, t, t.name, t.kind)
	case what == "film.m3u8" && t.conversion != nil:
		w.Header().Set("Content-Type", t.kind)
		io.WriteString(w, t.conversion.list())
	case extension == "ts" && err == nil && t.conversion != nil:
		piece, err := c.converter.Segment(t.conversion.ID, number)
		if err != nil {
			http.Error(w, "no more", http.StatusNotFound)

			return
		}
		w.Header().Set("Content-Type", "video/mp2t")
		w.Write(piece.data)
	case extension == "vtt" && err == nil && number >= 0 && number < len(t.subtitles):
		file, err := open(c.folders, Folder{t.at.Root, t.subtitles[number].Dir}, t.subtitles[number].Name)
		if err != nil {
			http.NotFound(w, r)

			return
		}
		defer file.Close()
		text, _ := io.ReadAll(io.LimitReader(file, 4<<20))
		w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
		w.Write(webVTT(text))
	default:
		http.NotFound(w, r)
	}
}

// send checks once more that the file may be read: the ticket only has its name.
func (c *Casts) send(w http.ResponseWriter, r *http.Request, t *ticket, name, kind string) {
	file, err := open(c.folders, t.at, name)
	if err != nil {
		http.NotFound(w, r)

		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		http.NotFound(w, r)

		return
	}
	w.Header().Set("Content-Type", kind)
	http.ServeContent(w, r, "", info.ModTime(), file)
}

func (v Conversion) list() string {
	var list strings.Builder
	fmt.Fprintf(&list, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-TARGETDURATION:%d\n", v.Segment)

	for i := range v.Count {
		fmt.Fprintf(&list, "#EXTINF:%.3f,\n%d.ts\n", min(float64(v.Segment), v.Duration-float64(i*v.Segment)), i)
	}
	list.WriteString("#EXT-X-ENDLIST\n")

	return list.String()
}

var stamp = regexp.MustCompile(`(\d\d:\d\d:\d\d),(\d{3})`)

// webVTT is what browsers read. The other kind only writes its times with a comma. Old files are not in UTF-8.
func webVTT(text []byte) []byte {
	text = bytes.TrimPrefix(text, []byte("\ufeff"))

	if !bytes.Equal(bytes.ToValidUTF8(text, nil), text) { // Latin-1, then
		wide := make([]rune, len(text))

		for i, b := range text {
			wide[i] = rune(b)
		}
		text = []byte(string(wide))
	}

	if bytes.HasPrefix(text, []byte("WEBVTT")) {
		return text
	}

	return append([]byte("WEBVTT\n\n"), stamp.ReplaceAll(text, []byte("$1.$2"))...)
}
