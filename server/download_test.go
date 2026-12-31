package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

var content = bytes.Repeat([]byte("0123456789abcdef"), 64<<10) // 1 MiB

// site serves content at /file and records the requests it got.
type site struct {
	*httptest.Server
	mu       sync.Mutex
	requests []*http.Request
	etag     string
	cut      int           // connections to drop halfway
	wait     chan struct{} // when set, stops halfway until closed
}

func newSite(t *testing.T) *site {
	s := &site{etag: `"v1"`}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)

	return s
}

func (s *site) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r)
	cut, wait := s.cut > 0, s.wait
	s.cut--
	w.Header().Set("ETag", s.etag)
	s.mu.Unlock()

	if r.URL.Path != "/file" {
		http.Error(w, "no", http.StatusForbidden)

		return
	}

	if !cut && wait == nil {
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))

		return
	}
	w.Header().Set("Content-Length", fmt.Sprint(len(content)))
	w.Write(content[:len(content)/2])
	w.(http.Flusher).Flush()

	if cut {
		panic(http.ErrAbortHandler)
	}

	select {
	case <-wait:
	case <-r.Context().Done():
	}
}

func (s *site) header(i int, name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.requests[i].Header.Get(name)
}

type bench struct {
	*Manager
	dir  string
	stop func()
}

func anywhere(netip.Addr) bool { return true }

func newBench(t *testing.T, dir string, allowed func(netip.Addr) bool) *bench {
	t.Helper()
	os.MkdirAll(dir+"/roots/Downloads", 0o755)
	ctx, cancel := context.WithCancel(context.Background())
	m, err := NewManager(ctx, dir+"/jobs.json", &Folders{base: dir + "/roots", readOnly: dir + "/ro"}, NewClient(allowed))
	if err != nil {
		t.Fatal(err)
	}
	m.backoff = time.Millisecond
	m.Begin()
	stop := func() { cancel(); m.Wait() }
	t.Cleanup(stop)

	return &bench{m, dir, stop}
}

func (b *bench) add(t *testing.T, o Order) string {
	t.Helper()
	job, err := b.Add(b.folders, o, Folder{"Downloads", ""}, 0)
	if err != nil {
		t.Fatal(err)
	}

	return job.ID
}

func (b *bench) until(t *testing.T, id string, ready func(Job) bool) Job {
	t.Helper()
	var last Job

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		for _, last = range b.Jobs(false) {
			if last.ID == id && ready(last) {
				return last
			}
		}
	}
	t.Fatalf("still %+v", last)

	return last
}

func is(s State) func(Job) bool { return func(j Job) bool { return j.State == s } }

func halfway(j Job) bool { return j.Received == int64(len(content)/2) }

func (b *bench) files() string {
	entries, _ := os.ReadDir(b.dir + "/roots/Downloads")
	var names []string

	for _, e := range entries {
		names = append(names, e.Name())
	}

	return strings.Join(names, ",")
}

func (b *bench) checkContent(t *testing.T, name string) {
	t.Helper()

	if got, err := os.ReadFile(b.dir + "/roots/Downloads/" + name); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("%s: %d bytes, %v", name, len(got), err)
	}
}

func TestDownload(t *testing.T) {
	s, b := newSite(t), newBench(t, t.TempDir(), anywhere)
	order := Order{URL: s.URL + "/file", Disposition: `attachment; filename*=UTF-8''%C3%A9t%C3%A9.zip`,
		Headers: map[string]string{"cookie": "session=secret", "Host": "evil"}}
	b.until(t, b.add(t, order), is(Done))
	second := b.until(t, b.add(t, order), is(Done))
	if b.files() != "été (2).zip,été.zip" || second.Name != "été (2).zip" {
		t.Fatalf("files %s, name %s", b.files(), second.Name)
	}
	b.checkContent(t, "été.zip")

	if s.header(0, "Cookie") != "session=secret" {
		t.Fatal("cookies not sent")
	}
	saved, _ := os.ReadFile(b.dir + "/jobs.json")
	if strings.Contains(string(saved), "secret") {
		t.Fatal("cookies kept after the download")
	}

	if info, _ := os.Stat(b.dir + "/jobs.json"); info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}
}

func TestNameFromTheSite(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="film.mkv"`)
		w.Write(content)
	}))
	defer s.Close()
	b := newBench(t, t.TempDir(), anywhere)
	b.until(t, b.add(t, Order{URL: s.URL + "/get?id=1"}), is(Done))
	b.until(t, b.add(t, Order{URL: s.URL + "/get?id=1", Name: "mine.mkv"}), is(Done))

	if b.files() != "film.mkv,mine.mkv" {
		t.Fatal(b.files())
	}
}

func TestResumesAfterACut(t *testing.T) {
	s, b := newSite(t), newBench(t, t.TempDir(), anywhere)
	s.cut = 1
	b.until(t, b.add(t, Order{URL: s.URL + "/file"}), is(Done))
	b.checkContent(t, "file")

	if got := s.header(1, "Range"); got != fmt.Sprintf("bytes=%d-", len(content)/2) {
		t.Fatalf("Range %q", got)
	}
}

func TestResumesAfterSilence(t *testing.T) {
	s, b := newSite(t), newBench(t, t.TempDir(), anywhere)
	b.stall = 200 * time.Millisecond
	s.wait = make(chan struct{})
	id := b.add(t, Order{URL: s.URL + "/file"})
	b.until(t, id, halfway)
	s.mu.Lock()
	s.wait = nil
	s.mu.Unlock()
	b.until(t, id, is(Done))
	b.checkContent(t, "file")
}

func TestResumesAfterARestart(t *testing.T) {
	s, dir := newSite(t), t.TempDir()
	s.wait = make(chan struct{})
	b := newBench(t, dir, anywhere)
	id := b.add(t, Order{URL: s.URL + "/file", Headers: map[string]string{"Cookie": "a=b"}})
	b.until(t, id, halfway)
	b.stop()
	s.mu.Lock()
	s.wait = nil
	s.mu.Unlock()

	b = newBench(t, dir, anywhere)
	b.until(t, id, is(Done))
	b.checkContent(t, "file")

	if s.header(1, "Range") == "" || s.header(1, "Cookie") != "a=b" {
		t.Fatal("started over, or without its cookies")
	}
}

// What waited when the server stopped goes on when it starts again. This is the real start: a job once began before the clouds, the friends and the other way out
// were there, and took the server down each time, or failed.
func TestQueueOfAServerThatStarts(t *testing.T) {
	h, d := withCloud(t)
	friend, web := newHouse(t, "Cellar", ""), newSite(t)
	files(t, friend.dir+"/roots", map[string]string{"Films/one.mkv": "first film"})
	files(t, h.dir+"/roots", map[string]string{"Downloads/letter.txt": "to keep"})
	meet(t, friend, h, shareList{{"root": "Films", "right": "read"}}, nil)
	vpn := newFakeGluetun(t, web.URL)
	h.stop() // what is asked for from here on waits for the next start

	for _, one := range []struct {
		op   string
		more map[string]any
	}{
		{"copy", map[string]any{"root": "Downloads", "items": []Item{{"", "letter.txt"}}, "toRoot": mine}},
		{"copy", map[string]any{"root": mine, "items": []Item{{"", "notes.txt"}}, "toRoot": "Downloads"}},
		{"copy", map[string]any{"root": "@Cellar/Films", "items": []Item{{"", "one.mkv"}}, "toRoot": "Downloads"}},
		{"add", map[string]any{"root": "Downloads", "url": "http://files.example/file", "name": "through the VPN", "exit": true}},
		{"add", map[string]any{"root": mine, "url": web.URL + "/file", "name": "sent on.bin"}},
	} {
		if problem := h.tell(t, one.op, one.more, nil); problem != "" {
			t.Fatal(one, problem)
		}
	}
	if err := os.Rename(h.dir+"/jobs.json", h.state+"/jobs.json"); err != nil {
		t.Fatal(err)
	}

	for name, value := range map[string]string{"ROOTS": h.dir + "/roots", "READONLY": h.dir + "/none", "TRASH": h.dir + "/none", "LISTEN": "127.0.0.1:0", "PAGE_LISTEN": "127.0.0.1:0",
		"GLUETUN": vpn.control.URL, "GLUETUN_KEY": "the key", "GLUETUN_PROXY": strings.TrimPrefix(vpn.proxy.URL, "http://")} {
		t.Setenv("PORTOLAN_"+name, value)
	}
	before := allowedAddress
	defer func() { allowedAddress = before }()
	allowedAddress = anywhere
	ended := make(chan error, 1)
	go func() {
		ended <- serve(h.state, &Phone{state: h.state}, &Devices{path: h.state + "/devices.json"}, &Codes{path: h.state + "/codes.json", now: time.Now})
	}()
	var jobs []Job

	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		select {
		case err := <-ended:
			t.Fatal("it stopped: ", err)
		case <-time.After(10 * time.Millisecond):
		}
		jobs = nil
		readJSON(h.state+"/jobs.json", &jobs)

		if !slices.ContainsFunc(jobs, func(j Job) bool { return j.State == Queued || j.State == Running }) {
			break
		}
	}
	syscall.Kill(os.Getpid(), syscall.SIGTERM) // as Docker does

	if err := <-ended; err != nil || len(jobs) != 5 {
		t.Error(len(jobs), err)
	}

	for _, job := range jobs {
		if job.State != Done {
			t.Errorf("%+v", job)
		}
	}
	has(t, h.dir+"/roots/Downloads", map[string]string{"notes.txt": "remember the milk", "one.mkv": "first film", "through the VPN": string(content)})

	if there := d.shown(); !strings.Contains(there, "Private/letter.txt=to keep") || !strings.Contains(there, fmt.Sprintf("Private/sent on.bin=%d", len(content))) || vpn.seen() != "CONNECT files.example:80" {
		t.Error(there, vpn.seen())
	}
}

// It is written down as running before it begins: one that takes the server down at once would not be counted otherwise, see TestAJobThatKills.
func TestAJobIsWrittenDownFirst(t *testing.T) {
	dir, found := t.TempDir(), make(chan State, 10)
	site := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		var jobs []Job
		readJSON(dir+"/jobs.json", &jobs)
		found <- jobs[0].State
	}))
	defer site.Close()
	jobs := []*record{{Job: Job{ID: "a", State: Queued, URL: site.URL, Folder: Folder{"Downloads", ""}, Name: "x"}, Part: "x.part"}}

	for range 5000 { // so many that writing them takes longer than beginning
		jobs = append(jobs, &record{Job: Job{ID: newID(), State: Done}})
	}
	writeJSON(dir+"/jobs.json", jobs)
	newBench(t, dir, anywhere)

	if state := <-found; state != Running {
		t.Error(state)
	}
}

// A panic fails the job it is in, and takes neither the server nor the other jobs with it.
func TestAPanicStaysInItsJob(t *testing.T) {
	b := newBench(t, t.TempDir(), anywhere) // without any cloud, as when the queue began before them
	files(t, b.dir+"/roots", map[string]string{"Downloads/letter": "words"})
	job, err := b.Exchange(b.folders, "Downloads", Item{"", "letter"}, Folder{mine, ""})
	if err != nil {
		t.Fatal(err)
	}

	if failed := b.until(t, job.ID, is(Failed)); failed.Error != errBroken.Error() {
		t.Error(failed.Error)
	}
	b.until(t, b.add(t, Order{URL: served(t, "x"), Name: "another"}), is(Done))

	// Nor in what it does side by side, where nobody else would catch it.
	if err := sideBySide(t.Context(), lanes, []int{1, 2, 3}, func(context.Context, int) error { panic("here") }); !errors.Is(err, errBroken) {
		t.Error(err)
	}
}

func TestStartsOverWhenTheFileChanged(t *testing.T) {
	s, b := newSite(t), newBench(t, t.TempDir(), anywhere)
	s.wait = make(chan struct{})
	id := b.add(t, Order{URL: s.URL + "/file"})
	b.until(t, id, halfway)
	b.Pause(id)
	s.mu.Lock()
	s.wait, s.etag = nil, `"v2"`
	s.mu.Unlock()
	b.Resume(id)
	b.until(t, id, is(Done))
	b.checkContent(t, "file") // not half of each version
}

func TestPauseAndRemove(t *testing.T) {
	s, b := newSite(t), newBench(t, t.TempDir(), anywhere)
	s.wait = make(chan struct{})
	id := b.add(t, Order{URL: s.URL + "/file"})
	b.until(t, id, halfway)
	b.Pause(id)
	b.until(t, id, is(Paused))

	if b.files() != "file."+id+".part" {
		t.Fatal(b.files())
	}
	b.Resume(id)
	b.until(t, id, is(Running))
	b.Remove(id)
	b.stop()

	if b.files() != "" || len(b.Jobs(false)) != 0 {
		t.Fatalf("left behind: %s", b.files())
	}
}

func TestRefusals(t *testing.T) {
	s := newSite(t)
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("please log in"))
	}))
	defer page.Close()

	for name, c := range map[string]struct {
		url, want string
		allowed   func(netip.Addr) bool
		reserve   uint64
	}{
		"internal address": {s.URL + "/file", "internal network", publicAddress, 0},
		"internal name":    {strings.Replace(s.URL, "127.0.0.1", "localhost", 1) + "/file", "internal network", publicAddress, 0},
		"forbidden":        {s.URL + "/other", "403", anywhere, 0},
		"login page":       {page.URL, "a page instead of the file", anywhere, 0},
		"full disk":        {s.URL + "/file", "space", anywhere, 1 << 62},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, t.TempDir(), c.allowed)
			b.folders.reserve = c.reserve
			job := b.until(t, b.add(t, Order{URL: c.url, Type: "application/zip"}), is(Failed))
			if !strings.Contains(job.Error, c.want) {
				t.Fatal(job.Error)
			}
		})
	}
	b := newBench(t, t.TempDir(), anywhere)

	for _, u := range []string{"file:///etc/passwd", "ftp://a/b", "http://", "x"} {
		if _, err := b.Add(b.folders, Order{URL: u}, Folder{"Downloads", ""}, 0); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
}

// Two loopback addresses stand for two sites.
func TestRedirectToAnotherSite(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Skip(err)
	}
	other := newSite(t)
	go http.Serve(listener, http.HandlerFunc(other.serve))
	defer listener.Close()
	first := httptest.NewServer(http.RedirectHandler("http://"+listener.Addr().String()+"/file", http.StatusFound))
	defer first.Close()
	order := Order{URL: first.URL, Headers: map[string]string{"Cookie": "session=secret"}}

	b := newBench(t, t.TempDir(), anywhere)
	b.until(t, b.add(t, order), is(Done))

	if got := other.header(0, "Cookie"); got != "" {
		t.Fatalf("the other site got %q", got)
	}
	b = newBench(t, t.TempDir(), func(ip netip.Addr) bool { return ip != netip.MustParseAddr("127.0.0.2") })
	if job := b.until(t, b.add(t, order), is(Failed)); !strings.Contains(job.Error, "internal network") {
		t.Fatal(job.Error)
	}
}

func TestPublicAddress(t *testing.T) {
	for ip, want := range map[string]bool{
		"1.1.1.1": true, "90.92.45.245": true, "2606:4700::1111": true,
		"127.0.0.1": false, "192.168.0.1": false, "172.20.0.6": false, "10.8.0.2": false, "0.0.0.0": false,
		"169.254.169.254": false, "100.64.0.1": false, "224.0.0.1": false, "255.255.255.255": false,
		"::1": false, "::": false, "fe80::1": false, "fd00::1": false, "::ffff:192.168.0.1": false,
		"64:ff9b::c0a8:101": false, "2002:c0a8:101::1": false,
	} {
		if publicAddress(netip.MustParseAddr(ip)) != want {
			t.Errorf("%s should be %v", ip, want)
		}
	}
}

func TestFoldersStayInside(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(dir+"/roots/Downloads/films", 0o755)
	os.Mkdir(dir+"/secret", 0o755)
	os.Symlink(dir+"/secret", dir+"/roots/Downloads/link")
	f := &Folders{base: dir + "/roots"}

	for _, at := range []Folder{{"Downloads", ".."}, {"Downloads", "../../secret"}, {"Downloads", "link"},
		{"Downloads", "films/../../.."}, {"..", ""}, {"", ""}, {".", ""}, {"../secret", ""}, {"nope", ""}} {
		if _, err := f.List(at, View{}); err == nil {
			t.Errorf("listed %+v", at)
		}
		if err := f.Make(Folder{at.Root, at.Dir + "/new"}); err == nil {
			t.Errorf("made %+v/new", at)
		}
	}

	if entries, _ := os.ReadDir(dir + "/secret"); len(entries) != 0 {
		t.Fatal("wrote outside")
	}
	if err := f.Make(Folder{"Downloads", "films/2026"}); err != nil {
		t.Fatal(err)
	}

	if names, _ := f.List(Folder{"Downloads", "films"}, View{}); len(names) != 1 || names[0] != "2026" {
		t.Fatal(names)
	}
}

func TestRootsNotWritable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	base := t.TempDir()
	os.Mkdir(base+"/Films", 0o755)
	os.Mkdir(base+"/Missing", 0o555)

	if roots, err := (&Folders{base: base}).Roots(); err != nil || len(roots) != 1 || roots[0].Name != "Films" {
		t.Fatal(roots, err)
	}
}

func TestFileName(t *testing.T) {
	long := strings.Repeat("é", 300)

	for _, c := range [][4]string{
		{"mon film.mkv", "", "http://a/b", "mon film.mkv"},
		{"", `attachment; filename="a.zip"`, "http://a/b", "a.zip"},
		{"", "", "http://a/x/r%C3%A9sum%C3%A9.pdf?k=1", "résumé.pdf"},
		{"../../etc/passwd", "", "", "passwd"},
		{`..\..\a.exe`, "", "", "a.exe"},
		{"..", "", "", "download"},
		{".bashrc", "", "", "bashrc"},
		{"a\nb\x00:.txt", "", "", "a_b__.txt"},
		{"", "", "http://a/", "download"},
		{long + ".zip", "", "", strings.Repeat("é", 98) + ".zip"},
	} {
		if got := fileName(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("%q: %q", c[0]+c[1]+c[2], got)
		}
	}
}

func TestSeveralAtOnce(t *testing.T) {
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "member=yes" {
			w.WriteHeader(http.StatusForbidden)

			return
		}
		asked.Add(1)
		w.Write([]byte(r.URL.Path))
	}))
	defer server.Close()
	b := newBench(t, t.TempDir(), anywhere)
	orders := []Order{}

	for i := range 30 {
		orders = append(orders, Order{URL: fmt.Sprintf("%s/%d", server.URL, i), Name: fmt.Sprintf("part %02d", i)})
	}
	jobs, err := b.AddAll(b.folders, orders, map[string]string{"Cookie": "member=yes"}, false, "", Folder{"Downloads", "new"})
	if err != nil || len(jobs) != 30 {
		t.Fatal(len(jobs), err)
	}

	for _, id := range jobs {
		b.until(t, id, is(Done))
	}

	if data, _ := os.ReadFile(b.dir + "/roots/Downloads/new/part 07"); string(data) != "/7" || asked.Load() != 30 {
		t.Fatal(string(data), asked.Load())
	}

	// One that is wrong, and none is taken.
	for _, bad := range [][]Order{{}, {orders[0], {URL: "file:///etc/passwd"}}, make([]Order, mostAtOnce+1)} {
		if jobs, err := b.AddAll(b.folders, bad, nil, false, "", Folder{"Downloads", ""}); err == nil || len(jobs) > 0 {
			t.Error("taken: ", len(jobs))
		}
	}

	if all := b.Jobs(false); len(all) != 30 {
		t.Error(len(all))
	}
}

// The folders of a site are made again below the one that was chosen, with names that can lead nowhere else.
func TestFoldersOfASite(t *testing.T) {
	for asked, want := range map[string]string{"": "", "a/b": "a/b", "../../etc": "etc", "/.ssh/./x": "ssh/x", "a//b\x00c": "a/b_c", `a\..\b`: "b"} {
		if got := below(asked); got != want {
			t.Errorf("%q: %q", asked, got)
		}
	}
	s, b := newSite(t), newBench(t, t.TempDir(), anywhere)
	jobs, err := b.AddAll(b.folders, []Order{{URL: s.URL + "/file", Name: "one"}, {URL: s.URL + "/file", Name: "two", Below: "sub/deep"}}, nil, false, "", Folder{"Downloads", "x"})
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range jobs {
		b.until(t, id, is(Done))
	}
	b.checkContent(t, "x/one")
	b.checkContent(t, "x/sub/deep/two")
}
