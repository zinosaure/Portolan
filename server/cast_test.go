package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestCastable(t *testing.T) {
	for _, c := range []struct{ name, video, sound, want string }{
		{"a.mp4", "h264", "aac", "video/mp4"}, {"A.MP4", "h264", "", "video/mp4"}, {"a.webm", "vp8", "opus", "video/webm"},
		{"a.mp4", "hevc", "aac", ""}, {"a.mkv", "h264", "aac", ""}, {"a.mp4", "h264", "ac3", ""}, {"a.mp3", "", "mp3", "audio/mpeg"},
		{"a.flac", "", "flac", "audio/flac"}, {"a.wma", "", "wmav2", ""},
	} {
		media := Media{Video: c.video}

		if c.sound != "" {
			media.Audio = []Track{{Codec: c.sound}}
		}

		if got := castable(c.name, media); got != c.want {
			t.Errorf("%s %s %s: %q", c.name, c.video, c.sound, got)
		}
	}
}

func TestCast(t *testing.T) {
	c, dir := newConverter(t)
	files(t, dir, map[string]string{"A/film.srt": "\ufeff1\r\n00:00:01,500 --> 00:00:02,000\r\nd'accord, 1,234\r\n", "A/secret/.pinprotected": "", "A/note.txt": "x"})
	run := func(arguments ...string) {
		t.Helper()

		if out, err := exec.Command("ffmpeg", append([]string{"-loglevel", "error"}, arguments...)...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	run("-f", "lavfi", "-i", "testsrc2=s=320x180:r=10:d=5", "-c:v", "libx264", "-pix_fmt", "yuv420p", dir+"/A/plain.mp4")
	run("-f", "lavfi", "-i", "sine=d=2", dir+"/A/secret/song.mp3")
	f := &Folders{base: dir}
	casts := &Casts{folders: f, converter: c, all: map[string]*ticket{}}
	mux := http.NewServeMux()
	mux.Handle("GET /cast/{ticket}/{what}", nearbyOnly("", http.HandlerFunc(casts.serve)))
	server := httptest.NewServer(mux)
	defer server.Close()
	get := func(path string, headers ...string) (int, string, http.Header) {
		t.Helper()
		r, _ := http.NewRequest("GET", server.URL+path, nil)

		for i := 0; i < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		response, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)

		return response.StatusCode, string(body), response.Header
	}

	// A file it can read: as it is, by parts.
	plain, err := casts.Open(f, Folder{"A", ""}, "plain.mp4", 0, 0, []Item{{"", "film.srt"}})
	if err != nil || plain.Converted || plain.Type != "video/mp4" || len(plain.Subtitles) != 1 {
		t.Fatalf("%+v %v", plain, err)
	}
	whole, _ := os.ReadFile(dir + "/A/plain.mp4")

	if status, got, h := get(plain.Path, "Range", "bytes=10-19"); status != 206 || got != string(whole[10:20]) || h.Get("Content-Type") != "video/mp4" || h.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal(status, h)
	}

	if _, got, _ := get(plain.Subtitles[0]); got != "WEBVTT\n\n1\r\n00:00:01.500 --> 00:00:02.000\r\nd'accord, 1,234\r\n" {
		t.Fatalf("%q", got)
	}

	// Another: converted, as a list of pieces.
	film, err := casts.Open(f, Folder{"A", ""}, "film.mkv", 0, 1, nil)
	if err != nil || !film.Converted || !strings.HasSuffix(film.Path, "/film.m3u8") {
		t.Fatalf("%+v %v", film, err)
	}

	if _, got, _ := get(film.Path); strings.Count(got, "#EXTINF") != 16 || !strings.Contains(got, "#EXTINF:1.0") {
		t.Fatal(got)
	}

	if status, got, _ := get("/cast/" + film.Ticket + "/0.ts"); status != 200 || len(got) < 10000 || got[0] != 0x47 {
		t.Fatal(status, len(got))
	}

	// Nothing else, for nobody else.
	for path, headers := range map[string][]string{
		"/cast/" + plain.Ticket + "/film.m3u8": nil, "/cast/" + plain.Ticket + "/note.txt": nil, "/cast/" + plain.Ticket + "/1.vtt": nil, "/cast/" + plain.Ticket + "/0.ts": nil,
		"/cast/AAAAAAAAAAAAAAAAAAAAAAAAAA/film": nil, plain.Path: {"X-Forwarded-For", "203.0.113.9"},
	} {
		if status, _, _ := get(path, headers...); status != 404 {
			t.Errorf("%s: %d", path, status)
		}
	}

	if _, err := casts.Open(f.as(true), Folder{"A", "secret"}, "song.mp3", 0, 0, nil); err == nil {
		t.Error("what is behind a code was given")
	}

	if _, err := casts.Open(f, Folder{"A", ""}, "plain.mp4", 0, 0, []Item{{"", "note.txt"}}); err == nil {
		t.Error("any file passes for subtitles")
	}

	// It ends with the film, or by itself.
	casts.Close(plain.Ticket)
	casts.all[film.Ticket].until = time.Now().Add(-time.Second)

	for _, path := range []string{plain.Path, film.Path} {
		if status, _, _ := get(path); status != 404 {
			t.Errorf("%s: %d", path, status)
		}
	}
	os.MkdirAll(dir+"/A/later", 0o755)
	os.Rename(dir+"/A/plain.mp4", dir+"/A/later/plain.mp4")
	moved, _ := casts.Open(f, Folder{"A", "later"}, "plain.mp4", 0, 0, nil)
	os.WriteFile(dir+"/A/later/.pinprotected", nil, 0o644)

	if status, _, _ := get(moved.Path); status != 404 {
		t.Error("still shown once behind a code")
	}
}
