package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func newConverter(t *testing.T) (*Converter, string) {
	t.Helper()

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg here")
	}
	dir := t.TempDir()
	os.MkdirAll(dir+"/A", 0o755)
	out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=s=640x360:r=25:d=61", "-f", "lavfi", "-i",
		"sine=d=61", "-f", "lavfi", "-i", "sine=440:d=61", "-map", "0", "-map", "1", "-map", "2", "-c:v", "mpeg4", "-c:a", "ac3",
		"-metadata:s:a:0", "language=fre", "-metadata:s:a:1", "language=eng", dir+"/A/film.mkv").CombinedOutput()
	if err != nil {
		t.Fatal(string(out))
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := NewConverter(ctx, dir+"/work")
	t.Cleanup(func() {
		cancel()

		for id := range c.sessions {
			c.Stop(id)
		}
	})

	return c, dir
}

// startOf says where a segment sits in the film, and whether it begins with a key frame.
func startOf(t *testing.T, chunk Chunk) (time float64, key bool) {
	t.Helper()
	name := t.TempDir() + "/s.ts"
	os.WriteFile(name, chunk.data, 0o644)
	out, err := exec.Command("ffprobe", "-v", "error", "-of", "json", "-select_streams", "v", "-show_entries", "packet=pts_time,flags",
		"-read_intervals", "%+#1", name).Output()
	var found struct {
		Packets []struct {
			Time  float64 `json:"pts_time,string"`
			Flags string
		}
	}
	if err != nil || json.Unmarshal(out, &found) != nil || len(found.Packets) == 0 {
		t.Fatalf("%v %s", err, out)
	}

	return found.Packets[0].Time, strings.HasPrefix(found.Packets[0].Flags, "K")
}

func TestConversion(t *testing.T) {
	c, dir := newConverter(t)
	at := Folder{"A", ""}
	media, err := c.Probe(&Folders{base: dir}, at, "film.mkv")
	if err != nil || media.Video != "mpeg4" || media.Height != 360 || len(media.Audio) != 2 || media.Audio[1].Language != "eng" {
		t.Fatalf("%+v %v", media, err)
	}
	conversion, err := c.Start(&Folders{base: dir}, at, "film.mkv", 480, 1)
	if err != nil || conversion.Count != 16 {
		t.Fatalf("%+v %v", conversion, err)
	}
	// In order, then a jump forward, one back, and the end.
	base := 0.0

	for i, n := range []int{0, 1, 2, 12, 5, 6, 15} {
		chunk, err := c.Segment(conversion.ID, n)
		if err != nil || len(chunk.data) == 0 {
			t.Fatal(n, err)
		}
		begins, key := startOf(t, chunk)

		if i == 0 {
			base = begins
		}

		if gap := begins - base - float64(n*segmentTime); gap < -0.1 || gap > 0.1 || !key {
			t.Errorf("segment %d begins at %.2f, key frame: %v", n, begins-base, key)
		}
	}
	// Going back to what was cleared makes it again.
	c.tend()
	c.mu.Lock()
	os.Remove(c.sessions[conversion.ID].segment(13))
	c.mu.Unlock()

	if chunk, err := c.Segment(conversion.ID, 13); err != nil || len(chunk.data) == 0 {
		t.Error("cleared segment", err)
	}

	if _, err := c.Segment(conversion.ID, 16); err == nil {
		t.Error("past the end")
	}
	// The slow way to a position lands on the same time.
	c.mu.Lock()
	c.sessions[conversion.ID].walk = true
	os.Remove(c.sessions[conversion.ID].segment(9))
	c.sessions[conversion.ID].kill()
	c.mu.Unlock()

	if chunk, err := c.Segment(conversion.ID, 9); err != nil {
		t.Error(err)
	} else if begins, key := startOf(t, chunk); begins-base < 35.9 || begins-base > 36.1 || !key {
		t.Errorf("walked to %.2f, key frame: %v", begins-base, key)
	}
	c.Stop(conversion.ID)

	if _, err := c.Segment(conversion.ID, 0); err == nil {
		t.Error("still there")
	}
}

// Formats the graphics card may refuse, each from the start and from the middle.
func TestConversionOfManyFormats(t *testing.T) {
	c, dir := newConverter(t)

	for name, how := range map[string][]string{
		"hi10.mkv":  {"-c:v", "libx264", "-pix_fmt", "yuv420p10le"},
		"422.mkv":   {"-c:v", "libx264", "-pix_fmt", "yuv422p"},
		"hevc.mkv":  {"-c:v", "libx265", "-pix_fmt", "yuv420p10le", "-x265-params", "log-level=none"},
		"vp8.webm":  {"-c:v", "libvpx", "-deadline", "realtime"},
		"odd.avi":   {"-c:v", "mpeg4", "-vf", "scale=641:361:force_original_aspect_ratio=disable,format=yuv420p"},
		"mpeg2.mpg": {"-c:v", "mpeg2video"},
	} {
		arguments := append([]string{"-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=s=640x360:r=25:d=30"}, how...)
		if out, err := exec.Command("ffmpeg", append(arguments, dir+"/A/"+name)...).CombinedOutput(); err != nil {
			t.Fatal(name, string(out))
		}
		conversion, err := c.Start(&Folders{base: dir}, Folder{"A", ""}, name, 360, 0)
		if err != nil {
			t.Fatal(name, err)
		}

		for _, n := range []int{0, 4, 2} {
			if chunk, err := c.Segment(conversion.ID, n); err != nil || len(chunk.data) == 0 {
				t.Errorf("%s, segment %d: %d bytes, %v", name, n, len(chunk.data), err)
			}
		}
		c.Stop(conversion.ID)
	}
}

func TestConversionDoesNotRunAhead(t *testing.T) {
	c, dir := newConverter(t)
	conversion, _ := c.Start(&Folders{base: dir}, Folder{"A", ""}, "film.mkv", 360, 0)
	c.Segment(conversion.ID, 0)
	c.mu.Lock()
	s := c.sessions[conversion.ID]
	s.asked = time.Now().Add(-pauseAfter - time.Second)
	c.mu.Unlock()
	time.Sleep(1500 * time.Millisecond)
	c.mu.Lock()
	running := s.running()
	c.mu.Unlock()

	if running {
		t.Fatal("nobody watches, yet it goes on")
	}

	if chunk, err := c.Segment(conversion.ID, 14); err != nil || len(chunk.data) == 0 {
		t.Fatal("did not start again", err)
	}
}

func TestConversionRefusesTraps(t *testing.T) {
	c, dir := newConverter(t)
	files(t, dir, map[string]string{
		"A/list.m3u8": "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4,\n/etc/passwd\n#EXT-X-ENDLIST\n",
		"A/list.mkv":  "ffconcat version 1.0\nfile /etc/passwd\n",
		"A/text.mp4":  "not a film",
	})

	for _, name := range []string{"list.m3u8", "list.mkv", "text.mp4", "../A/film.mkv", "nope", ""} {
		if media, err := c.Probe(&Folders{base: dir}, Folder{"A", ""}, name); err == nil {
			t.Errorf("%s: %+v", name, media)
		}
	}
}
