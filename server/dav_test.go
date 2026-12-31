package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// box is a small WebDAV server: a folder, a name and a password.
type davBox struct {
	*httptest.Server
	dir, begin string
	broken     atomic.Int32 // uploads to cut halfway
	partial    atomic.Bool  // does not know how to begin a file elsewhere than at its first byte
	strict     atomic.Bool  // answers that a folder is a little further, as Apache does, when its address has no "/" at the end
	careless   atomic.Bool  // replaces what has the same name, even when it is asked not to
	halfway    atomic.Bool  // could only do a part of what is asked of a folder
	deaf       atomic.Int32 // moves that it does without saying so
	refused    atomic.Int32 // moves that a proxy refuses
	sent       atomic.Int32 // files that came whole
}

func newDavBox(t *testing.T, begin string) *davBox {
	t.Helper()
	b := &davBox{dir: t.TempDir(), begin: begin}
	b.Server = httptest.NewServer(b)
	t.Cleanup(b.Close)

	return b
}

func (b *davBox) put(name, content string) {
	file := filepath.Join(b.dir, name)
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte(content), 0o644)
	os.Chtimes(file, time.Unix(1_700_000_000, 0), time.Unix(1_700_000_000, 0))
}

func (b *davBox) shown() string {
	all := []string{}
	filepath.WalkDir(b.dir, func(at string, one fs.DirEntry, _ error) error {
		if below, _ := filepath.Rel(b.dir, at); !one.IsDir() {
			content, _ := os.ReadFile(at)
			all = append(all, below+"="+string(content[:min(len(content), 20)]))
		} else if inside, _ := os.ReadDir(at); len(inside) == 0 {
			all = append(all, below+"/")
		}

		return nil
	})

	return strings.Join(all, " ")
}

func (b *davBox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if user, password, _ := r.BasicAuth(); user != "me" || password != "open sesame" {
		w.WriteHeader(401)

		return
	}

	if !strings.HasPrefix(r.URL.Path, b.begin) {
		w.WriteHeader(405) // a site answers so to what it does not know

		return
	}
	file := func(at string) string {
		return filepath.Join(b.dir, filepath.FromSlash(path.Clean("/"+strings.TrimPrefix(at, b.begin))))
	}
	here := file(r.URL.Path)
	info, err := os.Stat(here)

	if asks := r.Method != "PROPFIND" && r.Method != "GET"; asks && b.strict.Load() && err == nil && info.IsDir() && !strings.HasSuffix(r.URL.Path, "/") {
		http.Redirect(w, r, r.URL.EscapedPath()+"/", http.StatusMovedPermanently)

		return
	} else if asks && b.halfway.Load() && err == nil && info.IsDir() {
		w.WriteHeader(207)

		return
	}

	switch r.Method {
	case "PROPFIND":
		if err != nil {
			w.WriteHeader(404)

			return
		}
		asked, _ := io.ReadAll(r.Body)
		w.WriteHeader(207)
		fmt.Fprint(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">`)
		tell := func(at string, one fs.FileInfo) {
			href := (&url.URL{Path: at}).EscapedPath()
			about := fmt.Sprintf(`<d:getcontentlength>%d</d:getcontentlength><d:resourcetype/>`, one.Size())

			if one.IsDir() {
				href, about = strings.TrimRight(href, "/")+"/", `<d:resourcetype><d:collection/></d:resourcetype>`
			}

			if bytes.Contains(asked, []byte("quota")) {
				about += `<d:quota-available-bytes>700</d:quota-available-bytes><d:quota-used-bytes>300</d:quota-used-bytes>`
			}
			fmt.Fprint(w, `<d:response><d:href>`)
			xml.EscapeText(w, []byte(href))
			fmt.Fprintf(w, `</d:href><d:propstat><d:prop>%s<d:getlastmodified>%s</d:getlastmodified></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat>
				<d:propstat><d:prop><d:getetag/></d:prop><d:status>HTTP/1.1 404 Not Found</d:status></d:propstat></d:response>`, about, one.ModTime().UTC().Format(http.TimeFormat))
		}
		tell(r.URL.Path, info)

		if inside, _ := os.ReadDir(here); r.Header.Get("Depth") == "1" {
			for _, one := range inside {
				about, _ := one.Info()
				tell(strings.TrimRight(r.URL.Path, "/")+"/"+one.Name(), about)
			}
		}
		fmt.Fprint(w, `</d:multistatus>`)
	case "GET":
		if b.partial.Load() {
			r.Header.Del("Range")
		}
		http.ServeFile(w, r, here)
	case "PUT":
		if strings.HasSuffix(here, ".part") { // Nextcloud keeps these names for itself
			w.WriteHeader(400)

			return
		}

		if b.broken.Add(-1) >= 0 {
			io.CopyN(io.Discard, r.Body, 1000)
			panic(http.ErrAbortHandler)
		}
		out, err := os.Create(here)
		if err != nil {
			w.WriteHeader(409)

			return
		}
		defer out.Close()

		if n, err := io.Copy(out, r.Body); err != nil || n != r.ContentLength {
			os.Remove(here)
			w.WriteHeader(400)

			return
		}
		b.sent.Add(1)
		w.WriteHeader(201)
	case "MKCOL":
		if err == nil {
			w.WriteHeader(405)
		} else if os.Mkdir(here, 0o755) != nil {
			w.WriteHeader(409)
		} else {
			w.WriteHeader(201)
		}
	case "DELETE":
		if err != nil {
			w.WriteHeader(404)

			return
		}
		os.RemoveAll(here)
		w.WriteHeader(204)
	case "MOVE", "COPY":
		to, _ := url.Parse(r.Header.Get("Destination"))

		if _, taken := os.Stat(file(to.Path)); taken == nil && r.Header.Get("Overwrite") == "F" && !b.careless.Load() {
			w.WriteHeader(412)

			return
		}

		if b.refused.Add(-1) >= 0 {
			w.WriteHeader(502)

			return
		}

		if r.Method == "MOVE" {
			err = os.Rename(here, file(to.Path))
		} else if info.IsDir() {
			err = os.CopyFS(file(to.Path), os.DirFS(here))
		} else {
			content, _ := os.ReadFile(here)
			err = os.WriteFile(file(to.Path), content, 0o644)
		}

		if err != nil {
			w.WriteHeader(409)

			return
		}

		if b.deaf.Add(-1) >= 0 {
			w.WriteHeader(504)

			return
		}
		w.WriteHeader(201)
	default:
		w.WriteHeader(405)
	}
}

const theirs = "@/My box"

func withBox(t *testing.T, begin string) (*house, *davBox) {
	t.Helper()
	b := newDavBox(t, begin)
	b.put("Photos/2025/beach.jpg", "sand")
	b.put("Photos/2025/100% été #1.jpg", "sun")
	b.put("Photos/mountain.jpg", "snow")
	b.put("notes.txt", "remember the milk")
	b.put(".hidden", "no")
	h := newHouse(t, "Attic", "")
	h.clouds.near = b.Client()

	if problem := h.tell(t, "clouddav", map[string]any{"address": b.URL, "user": "me", "token": "open sesame", "name": "My box"}, nil); problem != "" {
		t.Fatal(problem)
	}

	return h, b
}

func TestBoxIsAdded(t *testing.T) {
	h, b := withBox(t, "/remote.php/dav/files/me/") // where Nextcloud has it: only the address of the site was given
	var list struct {
		Clouds []struct {
			ID, Name, Kind, About, Error string
			Total, Used                  uint64
			Online                       bool
		}
	}
	h.tell(t, "clouds", nil, &list)

	if len(list.Clouds) != 1 || list.Clouds[0].About != "WebDAV · "+strings.TrimPrefix(b.URL, "http://") || !list.Clouds[0].Online || list.Clouds[0].Total != 1000 || list.Clouds[0].Used != 300 {
		t.Errorf("%+v", list)
	}

	if _, all := h.do(t, "clouds", nil); strings.Contains(all, "sesame") {
		t.Error("the password came out")
	}

	for _, one := range []struct{ address, password, want string }{
		{b.URL, "wrong", errDavLogin.Error()},
		{b.URL + "/remote.php/dav/files/me/notes.txt/nowhere", "open sesame", errDavNot.Error()},
		{"ftp://example.org", "open sesame", "invalid address"},
		{"", "open sesame", "invalid address"},
	} {
		if got := h.tell(t, "clouddav", map[string]any{"address": one.address, "user": "me", "token": one.password}, nil); got != one.want {
			t.Error(one, got)
		}
	}
	h.tell(t, "clouddav", map[string]any{"address": b.URL, "user": "me", "token": "open sesame", "name": "Again"}, nil)

	if all := h.clouds.List(); len(all) != 1 || all[0].Name != "My box" {
		t.Errorf("%+v", all)
	}

	editJSON(h.state+"/webdav.json", func(all *[]Cloud) error { (*all)[0].Token = "changed there"; return nil })

	if problem := h.tell(t, "clouddav", map[string]any{"cloud": list.Clouds[0].ID, "token": "open sesame"}, nil); problem != "" || h.clouds.List()[0].Token != "open sesame" {
		t.Error(problem)
	}

	for address, home := range map[string]bool{"192.168.0.9": true, "10.0.0.1": true, "100.101.1.2": true, "fd00::1": true, "127.0.0.1": false, "::1": false, "169.254.169.254": false,
		"8.8.8.8": false} {
		if atHome(netip.MustParseAddr(address)) != home {
			t.Error(address)
		}
	}
}

func TestBoxIsLookedAtAndChanged(t *testing.T) {
	h, b := withBox(t, "/")

	for dir, want := range map[string]string{"": "Photos,notes.txt", "Photos": "2025,mountain.jpg", "Photos/2025": "100% été #1.jpg,beach.jpg", "nowhere": "! not found",
		"notes.txt": "! unreadable folder", ".hidden": "! unknown folder"} {
		if got := h.names(t, theirs, dir); got != want {
			t.Errorf("%q: %s", dir, got)
		}
	}
	var page Page
	h.tell(t, "search", map[string]any{"root": theirs, "dir": "Photos", "query": "ETE"}, &page)

	if len(page.Entries) != 1 || page.Entries[0].Dir != "Photos/2025" || page.Entries[0].Name != "100% été #1.jpg" || page.More {
		t.Errorf("%+v", page)
	}
	var p Properties
	h.tell(t, "info", map[string]any{"root": theirs, "items": []Item{{"", "Photos"}}}, &p)

	if !p.Folder || p.Size != 11 || p.Files != 3 || p.Folders != 1 {
		t.Errorf("%+v", p)
	}

	for _, partial := range []bool{false, true} {
		b.partial.Store(partial)
		h.clouds.again(h.clouds.List()[0].ID)

		if got, chunk, problem := h.read(t, theirs, "", "notes.txt", 9, ""); got != "the milk" || chunk.Size != 17 {
			t.Error(partial, got, chunk, problem)
		}
	}
	ask := func(op string, more map[string]any) string {
		t.Helper()
		var out Outcome
		more["root"] = theirs

		if problem := h.tell(t, op, more, &out); problem != "" {
			return problem
		}

		return strings.Join(out.Failed, ", ")
	}

	for _, one := range []struct {
		op, want string
		more     map[string]any
	}{
		{"mkdir", "", map[string]any{"dir": "New/deep/er"}},
		{"mkdir", "", map[string]any{"dir": "New/deep"}},
		{"rename", "", map[string]any{"name": "notes.txt", "to": "50% list.txt"}},
		{"rename", "this name already exists", map[string]any{"name": "50% list.txt", "to": "Photos"}},
		{"rename", "", map[string]any{"name": "Photos", "to": "Pictures"}},
		{"copy", "", map[string]any{"items": []Item{{"Pictures", "mountain.jpg"}, {"Pictures", "2025"}}, "toRoot": theirs, "toDir": "New"}}, // found below a folder that has another name
		{"copy", "", map[string]any{"items": []Item{{"Pictures", "mountain.jpg"}}, "toRoot": theirs, "toDir": "New"}},
		{"move", "", map[string]any{"items": []Item{{"", "50% list.txt"}}, "toRoot": theirs, "toDir": "New/deep"}},
		{"trash", "gone.txt: not found", map[string]any{"sure": true, "items": []Item{{"Pictures", "2025"}, {"", "gone.txt"}}}},
	} {
		if got := ask(one.op, one.more); got != one.want {
			t.Errorf("%s %v: %s", one.op, one.more, got)
		}
	}

	if got, want := b.shown(), ".hidden=no New/2025/100% été #1.jpg=sun New/2025/beach.jpg=sand New/deep/50% list.txt=remember the milk New/deep/er/ New/mountain (2).jpg=snow"+
		" New/mountain.jpg=snow Pictures/mountain.jpg=snow"; got != want {
		t.Error(got)
	}

	if got := h.names(t, theirs, "New/deep"); got != "er,50% list.txt" {
		t.Error(got)
	}
}

func TestFilesGoToTheBoxAndBack(t *testing.T) {
	h, b := withBox(t, "/")
	large := make([]byte, smallFile+5000)
	rand.Read(large)
	os.MkdirAll(h.dir+"/roots/Downloads/trip", 0o755)
	os.WriteFile(h.dir+"/roots/Downloads/trip/large.bin", large, 0o644)
	os.WriteFile(h.dir+"/roots/Downloads/trip/small.txt", []byte("small"), 0o644)
	os.WriteFile(h.dir+"/roots/Downloads/trip/empty", nil, 0o644)
	carry := func(from, name, to, dir string) Job {
		t.Helper()
		var out Outcome
		h.tell(t, "copy", map[string]any{"root": from, "items": []Item{{"", name}}, "toRoot": to, "toDir": dir}, &out)

		if len(out.Jobs) != 1 {
			t.Fatalf("%+v", out)
		}

		return h.until(t, out.Jobs[0], func(j Job) bool { return j.State == Done || j.State == Failed })
	}
	b.broken.Store(1) // the first one is cut, and sent again

	if job := carry("Downloads", "trip", theirs, "Photos"); job.State != Done {
		t.Fatalf("%+v", job)
	}

	if got, _ := os.ReadFile(b.dir + "/Photos/trip/large.bin"); !bytes.Equal(got, large) {
		t.Error("wrong content", len(got))
	}

	if left, _ := filepath.Glob(b.dir + "/Photos/trip/*"); len(left) != 3 {
		t.Error(left)
	}

	if left, _ := filepath.Glob(b.dir + "/Photos/trip/.*"); len(left) != 0 {
		t.Error("left there: ", left)
	}
	h.tell(t, "rename", map[string]any{"root": "Downloads", "name": "trip", "to": "before"}, nil)
	var out Outcome
	h.tell(t, "copy", map[string]any{"root": theirs, "items": []Item{{"Photos", "trip"}}, "toRoot": "Downloads"}, &out)
	h.until(t, out.Jobs[0], func(j Job) bool { return j.State == Done })

	if got, _ := os.ReadFile(h.dir + "/roots/Downloads/trip/large.bin"); !bytes.Equal(got, large) {
		t.Error("wrong content on the way back", len(got))
	}
}

// What is told as copied is there, whatever the server on the other side does. The files of someone are deleted here on the word of that.
func TestBoxesThatAreNotCareful(t *testing.T) {
	h, b := withBox(t, "/")
	trip := map[string]string{"roots/Downloads/trip/day/letter.txt": "one", "roots/Downloads/trip/photo.jpg": "two"}
	files(t, h.dir, trip)
	do := func(op string, request map[string]any) string {
		t.Helper()
		var out Outcome
		problem := h.tell(t, op, request, &out)

		for _, id := range out.Jobs {
			if job := h.until(t, id, func(j Job) bool { return j.State == Done || j.State == Failed }); job.State == Failed {
				problem = job.Error
			}
		}

		return strings.Join(append(out.Failed, problem), "")
	}
	send := func(name string) string {
		t.Helper()

		return do("copy", map[string]any{"root": "Downloads", "items": []Item{{"", name}}, "toRoot": theirs})
	}
	there := func(name, want string) {
		t.Helper()

		if got, _ := os.ReadFile(b.dir + "/" + name); string(got) != want {
			t.Errorf("%s is %q, not %q. There: %s", name, got, want, b.shown())
		}
	}

	// Copied, deleted, then copied again before the folder is read again.
	if got := send("trip"); got != "" {
		t.Fatal(got)
	}

	if got := do("trash", map[string]any{"root": theirs, "items": []Item{{"", "trip"}}}); !strings.Contains(got, "update the app first") {
		t.Error("an app that did not ask: ", got)
	}

	if got := do("trash", map[string]any{"root": theirs, "sure": true, "items": []Item{{"", "trip"}}}) + send("trip"); got != "" {
		t.Fatal(got)
	}
	there("trip/day/letter.txt", "one")
	there("trip/photo.jpg", "two")

	// Folders, on a server that wants a "/" at their end, and on one that cannot do all of it.
	b.strict.Store(true)

	if got := do("rename", map[string]any{"root": theirs, "name": "trip", "to": "journey 1.5"}) + do("copy", map[string]any{"root": theirs, "items": []Item{{"", "journey 1.5"}}, "toRoot": theirs, "toDir": "Photos"}) +
		do("copy", map[string]any{"root": theirs, "items": []Item{{"", "journey 1.5"}}, "toRoot": theirs, "toDir": "Photos"}) +
		do("move", map[string]any{"root": theirs, "items": []Item{{"Photos", "2025"}}, "toRoot": theirs, "toDir": "journey 1.5"}); got != "" {
		t.Error(got)
	}
	there("Photos/journey 1.5/photo.jpg", "two")
	there("Photos/journey 1.5 (2)/photo.jpg", "two")
	there("journey 1.5/2025/beach.jpg", "sand")
	b.halfway.Store(true)

	if got := do("copy", map[string]any{"root": theirs, "items": []Item{{"", "journey 1.5"}}, "toRoot": theirs, "toDir": "Photos"}); !strings.Contains(got, "only do a part") {
		t.Error("told as done: ", got)
	}
	b.halfway.Store(false)

	// Another file of the same name, on a server that replaces.
	b.careless.Store(true)
	files(t, h.dir, map[string]string{"roots/Downloads/notes.txt": "buy bread"})

	if got := send("notes.txt") + do("rename", map[string]any{"root": theirs, "name": "notes (2).txt", "to": "notes.txt"}); got != errNameExists.Error() {
		t.Error(got)
	}
	there("notes.txt", "remember the milk")
	there("notes (2).txt", "buy bread")

	// The version of last week is put back: the same size, an older date.
	os.WriteFile(h.dir+"/roots/Downloads/save", []byte("level 9"), 0o644)
	send("save")
	os.WriteFile(h.dir+"/roots/Downloads/save", []byte("level 2"), 0o644)
	os.Chtimes(h.dir+"/roots/Downloads/save", time.Unix(1_600_000_000, 0), time.Unix(1_600_000_000, 0))
	os.Chtimes(b.dir+"/save", time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)) // it came before that
	h.clouds.again(h.clouds.List()[0].ID)

	if got := send("save"); got != "" {
		t.Error(got)
	}
	there("save (2)", "level 2")

	// The last step, whose answer is lost, or that a proxy refuses for good: the file is sent once, and leaves nothing behind.
	files(t, h.dir, map[string]string{"roots/Downloads/film.mkv": "film", "roots/Downloads/other.mkv": "other"})
	b.sent.Store(0)
	b.deaf.Store(1)

	if got := send("film.mkv"); got != "" || b.sent.Load() != 1 {
		t.Error(got, b.sent.Load())
	}
	b.refused.Store(100)

	if got := send("other.mkv"); !strings.Contains(got, "does not give it its name") || b.sent.Load() != 2 {
		t.Error(got, b.sent.Load())
	}
	b.refused.Store(0)

	if left, _ := filepath.Glob(b.dir + "/.portolan*"); len(left) != 0 || strings.Contains(b.shown(), "film (2)") {
		t.Error("left there: ", b.shown())
	}
}

func TestPhoneSendsToTheBox(t *testing.T) {
	h, b := withBox(t, "/")
	content := make([]byte, 2*maxChunk+777)
	rand.Read(content)
	send := func(name, upload string) Received {
		t.Helper()
		var at Received

		for tries := 0; at.Name == "" && tries < 20; tries++ {
			piece := content[at.Received:min(at.Received+maxChunk, int64(len(content)))]
			_, answer := h.send(t, h.request(newID(), "write", time.Now(), map[string]any{"root": theirs, "dir": "Photos", "name": name, "upload": upload, "size": len(content),
				"modified": 1_700_000_000_000, "offset": at.Received}, piece...))
			var said struct {
				Error string
				Data  Received
			}
			json.Unmarshal([]byte(answer), &said)

			if at = said.Data; said.Error != "" {
				t.Log(said.Error)
			}
		}

		return at
	}

	if got := send("film.mkv", "0123456789ab"); got.Name != "film.mkv" {
		t.Fatalf("%+v", got)
	}

	if got, _ := os.ReadFile(b.dir + "/Photos/film.mkv"); !bytes.Equal(got, content) {
		t.Error("wrong content", len(got))
	}
	os.WriteFile(b.dir+"/Photos/film.mkv", []byte("another film"), 0o644)
	h.clouds.again(h.clouds.List()[0].ID)

	if got := send("film.mkv", "0123456789ef"); got.Name != "film (2).mkv" {
		t.Errorf("%+v", got)
	}
	b.broken.Store(1) // the cloud hangs up: the phone begins again

	if got := send("other.mkv", "0123456789cd"); got.Name != "other.mkv" {
		t.Fatalf("%+v", got)
	}

	if got, _ := os.ReadFile(b.dir + "/Photos/other.mkv"); !bytes.Equal(got, content) {
		t.Error("wrong content after a cut", len(got))
	}

	if left, _ := filepath.Glob(b.dir + "/Photos/.*"); len(left) != 0 {
		t.Error("left there: ", left)
	}
}
