package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

// index stands for PyPI, with whatever program one wants for yt-dlp.
func index(t *testing.T, version string, date time.Time, files map[string]string) *httptest.Server {
	t.Helper()
	pack := func(files map[string]string) []byte {
		var out bytes.Buffer
		z := zip.NewWriter(&out)

		for name, text := range files {
			w, _ := z.Create(name)
			w.Write([]byte(text))
		}
		z.Close()

		return out.Bytes()
	}
	wheels := map[string][]byte{"/one.whl": pack(files),
		"/two.whl": pack(map[string]string{"yt_dlp_ejs/__init__.py": ""})}
	var s *httptest.Server
	s = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if data, found := wheels[r.URL.Path]; found {
			w.Write(data)

			return
		}
		file := func(name string) map[string]any {
			sum := sha256.Sum256(wheels[name])

			return map[string]any{"filename": strings.TrimSuffix(name[1:], ".whl") + "-py3-none-any.whl", "url": s.URL + name, "upload_time_iso_8601": date,
				"digests": map[string]string{"sha256": hex.EncodeToString(sum[:])}}
		}
		name := "/one.whl"

		if strings.Contains(r.URL.Path, "ejs") {
			name = "/two.whl"
		}
		json.NewEncoder(w).Encode(map[string]any{"info": map[string]any{"requires_dist": []string{"other", "yt-dlp-ejs==1.2.3; extra == \"default\""}},
			"urls": []any{file(name)}, "releases": map[string]any{version: []any{file(name)}, "2020.1.1": []any{file(name)}, "2999.1.1rc1": []any{file(name)}}})
	}))
	t.Cleanup(s.Close)

	return s
}

func TestToolIsUpdated(t *testing.T) {
	b := newBench(t, t.TempDir(), anywhere)
	ctx, good := context.Background(), map[string]string{"yt_dlp/__main__.py": "print(1)"}
	try := func(version string, age time.Duration, files map[string]string) error {
		b.tools.index = index(t, version, time.Now().Add(-age), files).URL

		return b.tools.update(ctx)
	}
	if err := try("2026.1.2", time.Hour, good); err != nil || b.tools.Folder() != "" {
		t.Error("too young, yet installed", err, b.tools.Folder())
	}
	if err := try("2026.1.2", 48*time.Hour, map[string]string{"yt_dlp/__main__.py": "", "../out.py": ""}); err == nil || b.tools.Folder() != "" {
		t.Error("a file outside its folder was accepted")
	}

	if entries, _ := os.ReadDir(b.tools.dir); len(entries) != 0 {
		t.Error("left behind", entries)
	}

	for _, version := range []string{"2026.1.2", "2026.1.10", "2026.2.1"} { // the tenth comes after the second
		if err := try(version, 48*time.Hour, good); err != nil || !strings.HasSuffix(b.tools.Folder(), "/"+version) {
			t.Error(version, err, b.tools.Folder())
		}
	}

	if left := b.tools.versions(); len(left) != 2 {
		t.Error(left)
	}
}

const spy = `
import json, os, socket, subprocess, sys, urllib.request
if '-J' in sys.argv:
    print(json.dumps({'title': 'Le film', 'formats': [{'height': 1080, 'width': 1920, 'vcodec': 'x'}, {'height': 640, 'width': 360, 'vcodec': 'x'}, {'height': 1080, 'width': 1920, 'vcodec': 'x'}, {'vcodec': 'none'}]}))
    sys.exit()
done = []
def attempt(name, what):
    try:
        what()
        done.append(name)
    except Exception as e:
        print(name, repr(e), file=sys.stderr)
proxy = sys.argv[sys.argv.index('--proxy') + 1]
attempt('ffmpeg', lambda: subprocess.run(['ffmpeg', '-version'], check=True, stdout=subprocess.DEVNULL))
attempt('proxy', lambda: urllib.request.build_opener(urllib.request.ProxyHandler({'http': proxy})).open(sys.argv[-1], timeout=5).read())
attempt('direct', lambda: urllib.request.build_opener(urllib.request.ProxyHandler({})).open(sys.argv[-1], timeout=5).read())
attempt('udp', lambda: socket.socket(socket.AF_INET, socket.SOCK_DGRAM).sendto(b'x', ('127.0.0.1', 9)))
attempt('udp6', lambda: socket.socket(socket.AF_INET6, socket.SOCK_DGRAM))
attempt('netlink', lambda: socket.socket(socket.AF_NETLINK, socket.SOCK_RAW))
attempt('read', lambda: open('HERE/outside/secret').read())
attempt('write', lambda: open('HERE/outside/new', 'w'))
attempt('list', lambda: os.listdir('HERE'))
attempt('up', lambda: open('../beside', 'w'))
for line in ('size 1000', 'at 400 700 a', 'at 700 700 a', 'at 650 700 a', 'at 100 300 b', 'at 300 300 b'):
    print(line, flush=True)
if 'refused' in sys.argv[-1]:
    print('ERROR: [x] y: This video is DRM protected', file=sys.stderr)
    sys.exit(1)
open('media.webm' if '-x' not in sys.argv else 'media.opus', 'w').write(' '.join(done))
`

func siteBench(t *testing.T, allowed func(netip.Addr) bool) (*bench, *httptest.Server) {
	t.Helper()

	if _, err := os.Stat(python); err != nil {
		t.Skip("no python here")
	}
	b := newBench(t, t.TempDir(), allowed)
	b.sites = true
	b.tools.client = http.DefaultClient
	b.tools.index = index(t, "2026.1.2", time.Now().Add(-48*time.Hour), map[string]string{"yt_dlp/__main__.py": strings.ReplaceAll(spy, "HERE", b.dir)}).URL
	if err := b.tools.update(context.Background()); err != nil {
		t.Fatal(err)
	}
	files(t, b.dir, map[string]string{"outside/secret": "secret"})
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("page")) }))
	t.Cleanup(site.Close)

	return b, site
}

func TestReadable(t *testing.T) {
	for from, want := range map[string]string{
		"https://vimeo.com/22439234": "https://player.vimeo.com/video/22439234", "https://vimeo.com/channels/staffpicks/22439234?x": "https://player.vimeo.com/video/22439234",
		"https://vimeo.com/76979871/8272103f6e": "https://player.vimeo.com/video/76979871?h=8272103f6e", "https://vimeo.com/about": "https://vimeo.com/about",
		"https://www.youtube.com/watch?v=x": "https://www.youtube.com/watch?v=x",
	} {
		if got := readable(from); got != want {
			t.Errorf("%s: %s", from, got)
		}
	}
}

// Whatever yt-dlp becomes, it can only fill its folder, and only reach the internet.
func TestSiteIsConfined(t *testing.T) {
	b, site := siteBench(t, anywhere)
	done := b.until(t, b.add(t, Order{URL: site.URL + "/watch", Name: "Le film.mp4", Site: true}), is(Done))
	if data, _ := os.ReadFile(b.dir + "/roots/Downloads/Le film.webm"); done.Name != "Le film.webm" || string(data) != "ffmpeg proxy" || done.Received != done.Size {
		t.Errorf("%+v %q", done, data)
	}
	sound := b.until(t, b.add(t, Order{URL: site.URL + "/watch", Name: "Le film", Site: true, Sound: true}), is(Done))
	if sound.Name != "Le film.opus" || sound.Kind != sounding {
		t.Errorf("%+v", sound)
	}

	if failed := b.until(t, b.add(t, Order{URL: site.URL + "/refused", Name: "x", Site: true}), is(Failed)); failed.Error != errProtected.Error() {
		t.Error(failed.Error)
	}
	expect(t, b.dir+"/outside", "secret=secret")

	offer, err := b.Look(Order{URL: site.URL + "/watch"})
	if err != nil || offer.Title != "Le film" || len(offer.Heights) != 2 || offer.Heights[0] != 1080 || offer.Heights[1] != 360 {
		t.Error(offer, err)
	}

	b, site = siteBench(t, publicAddress)
	b.until(t, b.add(t, Order{URL: site.URL + "/watch", Name: "Le film", Site: true}), is(Done))

	if data, _ := os.ReadFile(b.dir + "/roots/Downloads/Le film.webm"); string(data) != "ffmpeg" {
		t.Errorf("reached the internal network: %q", data)
	}
}

// Off unless the owner asks for it, for what is queued by the phone as for what it only asks about.
func TestSitesAreOff(t *testing.T) {
	b, site := siteBench(t, anywhere)
	b.sites = false
	if _, err := b.Look(Order{URL: site.URL + "/watch"}); !errors.Is(err, errSitesOff) {
		t.Error(err)
	}

	if failed := b.until(t, b.add(t, Order{URL: site.URL + "/watch", Name: "a", Site: true}), is(Failed)); failed.Error != string(errSitesOff) {
		t.Error(failed.Error)
	}
}
