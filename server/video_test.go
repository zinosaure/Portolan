package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// videoSite serves a folder of videos in pieces, to those with the right cookie.
type videoSite struct {
	*httptest.Server
	dir  string
	hits atomic.Int64
	slow atomic.Bool

	mu   sync.Mutex
	fail map[string]int // how many times to answer 503 to a piece
}

func newVideoSite(t *testing.T) *videoSite {
	t.Helper()

	if _, err := os.Stat(ffmpeg); err != nil {
		t.Skip("no ffmpeg here")
	}
	s := &videoSite{dir: t.TempDir(), fail: map[string]int{}}
	files := http.FileServer(http.Dir(s.dir))
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)

		if r.Header.Get("Cookie") != "member=yes" {
			http.Error(w, "members only", http.StatusForbidden)

			return
		}
		s.mu.Lock()
		failing := s.fail[r.URL.Path] > 0
		s.fail[r.URL.Path]--
		s.mu.Unlock()

		if failing {
			http.Error(w, "busy", http.StatusServiceUnavailable)

			return
		}

		if s.slow.Load() && !strings.HasSuffix(r.URL.Path, ".m3u8") {
			time.Sleep(50 * time.Millisecond)
		}
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)

	return s
}

func (s *videoSite) make(t *testing.T, folder string, arguments ...string) {
	t.Helper()
	os.MkdirAll(s.dir+"/"+folder, 0o755)
	command := exec.Command("ffmpeg", append([]string{"-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=s=640x360:r=25:d=20", "-f", "lavfi", "-i", "sine=d=20",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-c:a", "aac"}, arguments...)...)
	command.Dir = s.dir + "/" + folder
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
}

func (s *videoSite) order(address, name string) Order {
	return Order{URL: s.URL + address, Name: name, Stream: true, Headers: map[string]string{"Cookie": "member=yes", "X-Other": "x"}}
}

func (b *bench) checkVideo(t *testing.T, name, height string) {
	t.Helper()
	out, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type,height:format=duration", "-of", "csv=p=0",
		b.dir+"/roots/Downloads/"+name).CombinedOutput()

	if got := strings.Fields(string(out)); len(got) != 3 || got[0] != "video,"+height || got[1] != "audio" || !strings.HasPrefix(got[2], "20.0") {
		t.Errorf("%s: %q", name, got)
	}
}

func TestVideoInPieces(t *testing.T) {
	s := newVideoSite(t)
	os.WriteFile(s.dir+"/key", []byte("0123456789abcdef"), 0o644)
	os.WriteFile(s.dir+"/keyinfo", []byte("/key\n"+s.dir+"/key\n"), 0o644)
	hls := []string{"-hls_playlist_type", "vod", "-hls_time", "1"}
	s.make(t, "plain", append(slices.Clone(hls), "list.m3u8")...)
	s.make(t, "locked", append(slices.Clone(hls), "-hls_key_info_file", s.dir+"/keyinfo", "list.m3u8")...)
	s.make(t, "ranges", append(slices.Clone(hls), "-hls_segment_type", "fmp4", "-hls_flags", "single_file", "list.m3u8")...)
	s.make(t, "choice", append([]string{"-map", "0:v", "-map", "0:v", "-map", "1:a", "-s:v:0", "320x180", "-s:v:1", "640x360", "-hls_segment_type", "fmp4",
		"-var_stream_map", "v:0,agroup:sound v:1,agroup:sound a:0,agroup:sound", "-master_pl_name", "all.m3u8"}, append(slices.Clone(hls), "%v.m3u8")...)...)
	s.fail["/plain/list3.ts"] = 2

	b := newBench(t, t.TempDir(), anywhere)

	for address, want := range map[string]string{"/plain/list.m3u8": "360", "/locked/list.m3u8": "360", "/ranges/list.m3u8": "360", "/choice/all.m3u8": "360"} {
		id := b.add(t, s.order(address, "film"+want+strings.ReplaceAll(address, "/", "-")))
		done := b.until(t, id, is(Done))
		if done.Received != done.Size || done.Size == 0 {
			t.Errorf("%+v", done)
		}
		b.checkVideo(t, done.Name, want)
	}
	job, err := b.Add(b.folders, s.order("/choice/all.m3u8", "petit"), Folder{"Downloads", ""}, 200)
	if err != nil {
		t.Fatal(err)
	}
	b.until(t, job.ID, is(Done))
	b.checkVideo(t, "petit.mp4", "180")

	if left, _ := filepath.Glob(b.dir + "/roots/Downloads/*.part"); left != nil {
		t.Error("left behind:", left)
	}
	// Its sound alone, kept apart by the site or not.
	for _, address := range []string{"/choice/all.m3u8", "/locked/list.m3u8"} {
		o := s.order(address, "musique")
		o.Sound = true
		done := b.until(t, b.add(t, o), is(Done))
		out, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type:format=duration", "-of", "csv=p=0",
			b.dir+"/roots/Downloads/"+done.Name).CombinedOutput()

		if got := strings.Fields(string(out)); done.Kind != sounding || !strings.HasSuffix(done.Name, ".m4a") || len(got) != 2 || got[0] != "audio" || !strings.HasPrefix(got[1], "20.") {
			t.Errorf("%s: %q", done.Name, got)
		}
	}

	if heights, err := b.Heights(s.order("/choice/all.m3u8", "")); err != nil || !slices.Equal(heights, []int{360, 180}) {
		t.Error(heights, err)
	}

	if _, err := b.Heights(Order{URL: s.URL + "/plain/list.m3u8"}); err == nil || !strings.Contains(err.Error(), "403") {
		t.Error("without the cookie:", err)
	}
}

func TestSoundOfAFile(t *testing.T) {
	s := newVideoSite(t)
	s.make(t, "whole", "film.mp4")
	s.make(t, "mute", "-an", "film.mp4")
	b := newBench(t, t.TempDir(), anywhere)
	o := s.order("/whole/film.mp4", "Concert.mp4")
	o.Stream, o.Sound = false, true
	b.until(t, b.add(t, o), is(Done))

	if b.files() != "Concert.m4a" {
		t.Error(b.files())
	}
	o.URL = s.URL + "/mute/film.mp4"
	if failed := b.until(t, b.add(t, o), is(Failed)); !strings.Contains(failed.Error, "no sound") {
		t.Error(failed.Error)
	}
}

func TestVideoGoesOnAfterAStop(t *testing.T) {
	s := newVideoSite(t)
	s.make(t, "plain", "-hls_playlist_type", "vod", "-hls_time", "1", "list.m3u8")
	s.slow.Store(true)
	dir := t.TempDir()
	b := newBench(t, dir, anywhere)
	id := b.add(t, s.order("/plain/list.m3u8", "film"))
	b.until(t, id, func(j Job) bool { return j.Received > 0 })
	b.stop()
	before := s.hits.Load()
	b = newBench(t, dir, anywhere)
	b.until(t, id, is(Done))
	b.checkVideo(t, "film.mp4", "360")

	if again := s.hits.Load() - before; again > 20 {
		t.Errorf("%d requests to finish 20 pieces already begun", again)
	}
	// Taken off the list, it leaves nothing.
	id = b.add(t, s.order("/plain/list.m3u8", "autre"))
	b.until(t, id, func(j Job) bool { return j.Received > 0 })
	b.Remove(id)

	for deadline := time.Now().Add(5 * time.Second); b.files() != "film.mp4"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(b.files())
		}
	}
}

func TestVideosRefused(t *testing.T) {
	for text, want := range map[string]error{
		"#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"skd://x\"\n#EXTINF:1,\na.ts\n#EXT-X-ENDLIST":                             errProtected,
		"#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,KEYFORMAT=\"com.widevine\",URI=\"https://a/k\"\n#EXTINF:1,\na.ts\n#EXT-X-ENDLIST": errProtected,
		"#EXTM3U\n#EXTINF:1,\na.ts\n":                             errLive,
		"#EXTM3U\n#EXTINF:1,\nfile:///etc/passwd\n#EXT-X-ENDLIST": permanent("this video is not recognised"),
		"<html>": permanent("this video is not recognised"),
	} {
		if _, err := parsePlaylist(text, "https://site/dir/list.m3u8"); !errors.Is(err, want) {
			t.Errorf("%.60q: %v", text, err)
		}
	}
	// The pieces are fetched like any download: never from inside.
	s := newVideoSite(t)
	s.make(t, "plain", "-hls_playlist_type", "vod", "-hls_time", "1", "list.m3u8")
	b := newBench(t, t.TempDir(), publicAddress)
	if failed := b.until(t, b.add(t, s.order("/plain/list.m3u8", "film")), is(Failed)); !strings.Contains(failed.Error, "internal") {
		t.Error(failed.Error)
	}

	if s.hits.Load() != 0 {
		t.Error("the internal network was reached")
	}
}

func TestPlaylistRanges(t *testing.T) {
	p, err := parsePlaylist("#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:7\n#EXT-X-MAP:URI=\"a.mp4\",BYTERANGE=\"100@0\"\n#EXTINF:1,\n#EXT-X-BYTERANGE:50@100\na.mp4\n"+
		"#EXTINF:1,\n#EXT-X-BYTERANGE:30\na.mp4\n#EXT-X-KEY:METHOD=AES-128,URI=\"/k\"\n#EXTINF:1,\n../b.ts?x=1\n#EXT-X-ENDLIST\n", "https://site/dir/list.m3u8")
	if err != nil || len(p.pieces) != 4 {
		t.Fatal(p, err)
	}

	if a, b, c := p.pieces[0], p.pieces[1], p.pieces[2]; a.from != 0 || a.to != 100 || b.from != 100 || b.to != 150 || c.from != 150 || c.to != 180 {
		t.Errorf("%+v", p.pieces)
	}

	if last := p.pieces[3]; last.address != "https://site/b.ts?x=1" || last.key != "https://site/k" || last.iv[15] != 9 || last.to != 0 {
		t.Errorf("%+v", last)
	}
}

// The pieces are decrypted as they come, in lumps of any size: the result must not depend on them.
func TestUnlocker(t *testing.T) {
	key, iv := []byte("0123456789abcdef"), []byte("fedcba9876543210")
	block, _ := aes.NewCipher(key)

	for _, size := range []int{0, 1, 15, 16, 17, 4096, 100_003} {
		plain := make([]byte, size)

		for i := range plain {
			plain[i] = byte(i * 7)
		}
		padding := aes.BlockSize - size%aes.BlockSize
		sealed := append(bytes.Clone(plain), bytes.Repeat([]byte{byte(padding)}, padding)...)
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(sealed, sealed)

		for _, lump := range []int{1, 7, 16, 33, 32 << 10} {
			var out bytes.Buffer
			u, err := newUnlocker(&out, key, iv)
			if err != nil {
				t.Fatal(err)
			}

			for left := sealed; len(left) > 0; left = left[min(lump, len(left)):] {
				u.Write(bytes.Clone(left[:min(lump, len(left))]))
			}
			if err := u.finish(); err != nil || !bytes.Equal(out.Bytes(), plain) {
				t.Errorf("%d bytes by %d: %v, %d bytes out", size, lump, err, out.Len())
			}
		}
	}
	u, _ := newUnlocker(io.Discard, key, iv)
	u.Write(make([]byte, 20))

	if u.finish() == nil {
		t.Error("a piece cut short was accepted")
	}
}

// A site that ignores the range asked for sends the whole file: only the part wanted is kept.
func TestLoadPart(t *testing.T) {
	whole, honest := []byte("0123456789"), true
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if honest {
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(whole))
		} else {
			w.Write(whole)
		}
	}))
	defer s.Close()
	b := newBench(t, t.TempDir(), anywhere)
	from, _ := newSource(s.URL, nil)

	for _, honest = range []bool{true, false} {
		for _, c := range []struct {
			from, to int64
			want     string
		}{{0, 0, "0123456789"}, {0, 3, "012"}, {3, 7, "3456"}, {7, 10, "789"}} {
			var out bytes.Buffer
			if err := b.load(t.Context(), from, s.URL, c.from, c.to, 100, &out); err != nil || out.String() != c.want {
				t.Errorf("honest %v, %d to %d: %q %v", honest, c.from, c.to, out.String(), err)
			}
		}

		if err := b.load(t.Context(), from, s.URL, 7, 12, 100, io.Discard); err == nil {
			t.Error("a part that is too short was accepted")
		}
	}

	if err := b.load(t.Context(), from, s.URL, 0, 0, 5, io.Discard); err == nil {
		t.Error("the limit was passed")
	}
}

func TestJoiningIsTold(t *testing.T) {
	r := &record{}
	r.speed.Store(9)
	read := r.joins(200)

	for at, want := range map[int64]int32{0: 1, 100: 50, 200: 99, 900: 99} {
		if read(at); r.joining.Load() != want || r.speed.Load() != 0 {
			t.Errorf("%d: %d", at, r.joining.Load())
		}
	}

	if r.joins(0); r.joining.Load() != 1 {
		t.Error("nothing to read")
	}
	os.ReadFile("/proc/self/status")

	if readBy(os.Getpid()) == 0 || readBy(1<<30) != 0 {
		t.Error("what a program reads is not known")
	}
}
