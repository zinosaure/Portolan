package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Each of these was a way in, found by a review before the first release. They stay closed.

func (p phone) wait(t *testing.T, got string) Job {
	t.Helper()
	var added struct {
		Data struct {
			ID   string
			Jobs []string
		}
	}
	json.Unmarshal([]byte(got), &added)
	id := strings.Join(append(added.Data.Jobs, added.Data.ID), "")

	for deadline := time.Now().Add(20 * time.Second); id != "" && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		_, list := p.do(t, "jobs", nil)
		var all struct{ Data []Job }
		json.Unmarshal([]byte(list), &all)

		for _, j := range all.Data {
			if j.ID == id && (j.State == Done || j.State == Failed) {
				return j
			}
		}
	}

	return Job{Error: "no job: " + got}
}

func (p phone) read(t *testing.T, root, dir, name string) string {
	t.Helper()
	_, got := p.do(t, "read", map[string]any{"root": root, "dir": dir, "name": name})

	return got[4:]
}

func (p phone) upload(t *testing.T, root, name string, data []byte) {
	t.Helper()
	_, got := p.send(t, p.request(newID(), "write", time.Now(), map[string]any{"root": root, "name": name, "upload": newID(), "size": len(data)}, data...))
	if !strings.Contains(got, `"name"`) {
		t.Fatal(got)
	}
}

// linked is a zip holding links, name -> where it leads.
func linked(links ...string) []byte {
	var out bytes.Buffer
	z := zip.NewWriter(&out)

	for i := 0; i < len(links); i += 2 {
		h := &zip.FileHeader{Name: links[i]}
		h.SetMode(os.ModeSymlink | 0o777)
		w, _ := z.CreateHeader(h)
		w.Write([]byte(links[i+1]))
	}
	z.Close()

	return out.Bytes()
}

func served(t *testing.T, content string) string {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(content)) }))
	t.Cleanup(s.Close)

	return s.URL
}

func TestNothingIsWrittenWhereItIsHidden(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"H/.ssh/config": "c", "H/vault/.pinprotected": "", "H/vault/secret": "s"})
	os.Symlink(".ssh", dir+"/H/keys")
	p, before := newPhone(t, &Folders{base: dir}), tree(t, dir)
	address := served(t, `{"id":"aaaaaaaaaaaa","dir":"","name":"../../vault/.pinprotected","size":1}`)

	for op, request := range map[string]map[string]any{
		"add":          {"dir": ".ssh", "name": "authorized_keys", "url": address},
		"addall":       {"dir": ".ssh", "orders": []Order{{URL: address, Name: "authorized_keys"}}},
		"add trash":    {"dir": trash, "name": "aaaaaaaaaaaa.json", "url": address},
		"add link":     {"dir": "keys", "name": "authorized_keys", "url": address},
		"mkdir":        {"dir": "keys/new"},
		"folders":      {"dir": ".ssh"},
		"folders link": {"dir": "keys"},
		"browse":       {"dir": "keys"},
		"read":         {"dir": "keys", "name": "config"},
		"write":        {"dir": "keys", "name": "x", "upload": "0123456789ab"},
		"rename":       {"dir": "keys", "name": "config", "to": "x"},
		"trash":        {"items": []Item{{"keys", "config"}}},
		"copy":         {"items": []Item{{"keys", "config"}}, "toRoot": "H"},
		"info":         {"dir": "keys", "items": []Item{}},
	} {
		request["root"] = "H"
		if _, got := p.do(t, strings.Fields(op)[0], request); !strings.Contains(got, "unknown folder") {
			t.Errorf("%s: %s", op, got)
		}
	}

	if _, got := p.do(t, "browse", map[string]any{"root": "H"}); strings.Contains(got, "keys") {
		t.Error("shows a link to a hidden folder: " + got)
	}
	expect(t, dir, before)

	// A note put there by other means leads nowhere either.
	files(t, dir, map[string]string{"H/" + trash + "/aaaaaaaaaaaa.json": `{"id":"aaaaaaaaaaaa","dir":"","name":"../../vault/.pinprotected","size":1}`,
		"H/" + trash + "/aaaaaaaaaaaa/x": ""})
	p.do(t, "purge", map[string]any{"root": "H", "ids": []string{"aaaaaaaaaaaa"}})

	if _, err := os.Stat(dir + "/H/vault/.pinprotected"); err != nil {
		t.Fatal("the marker is gone")
	}
}

func TestAnotherFieldDoesNotOpen(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/around/vault/.pinprotected": "", "A/around/vault/secret": "s"})
	p, before := newPhone(t, &Folders{base: dir}), tree(t, dir)

	for op, request := range map[string]map[string]any{
		"rename": {"name": "around", "to": "elsewhere"}, "trash": {"items": []Item{{"", "around"}}},
	} {
		request["root"], request["toRoot"] = "A", "x"
		if _, got := p.do(t, op, request); !strings.Contains(got, `"locked":true`) {
			t.Errorf("%s: %s", op, got)
		}
	}
	expect(t, dir, before)
}

func TestTrashRemembersTheCode(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/vault/.pinprotected": "", "A/vault/old": "s"})
	f := &Folders{base: dir}
	p := newPhone(t, f)
	p.do(t, "unlock", map[string]any{"code": "123456"})
	p.do(t, "trash", map[string]any{"root": "A", "items": []Item{{"vault", "old"}}})
	p.do(t, "rename", map[string]any{"root": "A", "name": "vault", "to": "vault2"})
	p.do(t, "lock", nil)
	all, _ := f.Trashed("A")

	if _, got := p.do(t, "trashed", map[string]any{"root": "A"}); len(all) != 1 || strings.Contains(got, "old") {
		t.Fatal(got)
	}

	if _, got := p.do(t, "restore", map[string]any{"root": "A", "ids": []string{all[0].ID}}); !strings.Contains(got, "one-time code required") {
		t.Fatal(got)
	}
}

func TestLinksOfAnArchive(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"H/.ssh/id_rsa": "KEY", "H/vault/.pinprotected": "", "H/vault/secret": "s"})
	p := newPhone(t, &Folders{base: dir})

	for name, to := range map[string]string{"photos": ".ssh", "films": "vault"} {
		p.upload(t, "H", name+".zip", linked(name, to))
		_, got := p.do(t, "extract", map[string]any{"root": "H", "name": name + ".zip", "toRoot": "H"})
		job := p.wait(t, got)

		if _, err := os.Lstat(dir + "/H/" + name); job.State != Failed || err == nil {
			t.Errorf("%s: %+v", name, job)
		}
	}
}

// Some formats name other files as a part of themselves.
func TestAnArchiveOnlyReadsItself(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/vault/.pinprotected": "", "A/vault/secret.txt": strings.Repeat("TOP SECRET LINE\n", 64),
		"A/.ssh/id_rsa": strings.Repeat("PRIVATE KEY 0123", 64), "A/beside.txt": strings.Repeat("SOMETHING BESIDE", 64), "A/out/x": ""})
	p := newPhone(t, &Folders{base: dir})

	for i, target := range []string{"vault/secret.txt", ".ssh/id_rsa", "beside.txt"} {
		name := fmt.Sprintf("disk%d.vmdk", i)
		p.upload(t, "A", name, []byte("# Disk DescriptorFile\nversion=1\nCID=fffffffe\nparentCID=ffffffff\ncreateType=\"monolithicFlat\"\n\n"+
			"# Extent description\nRW 2 FLAT \""+target+"\" 0\n\n# The Disk Data Base\n#DDB\n\nddb.adapterType = \"ide\"\n"))
		_, got := p.do(t, "extract", map[string]any{"root": "A", "name": name, "toRoot": "A", "toDir": "out"})

		if strings.Contains(got, `"id"`) {
			p.wait(t, got)
		}
	}

	if left := tree(t, dir+"/A/out"); strings.Contains(left, "SECRET") || strings.Contains(left, "PRIVATE") || strings.Contains(left, "BESIDE") {
		t.Fatal(left)
	}
}

// The folder of an order is swapped for a link before the job starts.
func TestAJobLooksAgain(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/vault/.pinprotected": "", "A/vault/x": "SECRET", "A/plain/x": "fine", "A/.ssh/x": "KEY"})
	f := &Folders{base: dir}
	b := newBench(t, t.TempDir(), anywhere)
	b.folders = f

	for _, to := range []string{"vault", ".ssh"} {
		os.Remove(dir + "/A/link")
		os.Symlink("plain", dir+"/A/link")
		var jobs []Job

		for _, order := range []func() (Job, error){
			func() (Job, error) { return b.Transfer(f, "A", Item{"link", "x"}, Folder{"A", "out"}, copying) },
			func() (Job, error) { return b.Compress(f, "A", []Item{{"link", "x"}}, Folder{"A", "out"}, "x", false) },
			func() (Job, error) {
				return b.Add(f, Order{URL: served(t, "written"), Name: "new"}, Folder{"A", "link"}, 0)
			},
		} {
			b.mu.Lock() // before the queue gets to it
			b.jobs = append(b.jobs, &record{active: true}, &record{active: true}, &record{active: true})
			b.mu.Unlock()
			job, err := order()
			if err != nil {
				t.Fatal(err)
			}
			jobs = append(jobs, job)
		}
		os.Remove(dir + "/A/link")
		os.Symlink(to, dir+"/A/link")
		b.mu.Lock()

		for _, r := range b.jobs {
			r.active = r.active && r.ID != ""
		}
		b.schedule()
		b.mu.Unlock()

		for _, job := range jobs {
			if done := b.until(t, job.ID, is(Failed)); done.Error != errLocked.Error() && done.Error != errUnknownFolder.Error() {
				t.Errorf("%+v", done)
			}
		}
	}
	os.Remove(dir + "/A/link")
	expect(t, dir+"/A", ".ssh/ .ssh/x=KEY out/ plain/ plain/x=fine vault/ vault/.pinprotected= vault/x=SECRET")
}

// Copying a link once wrote through it, over what was there.
func TestCopyOfALink(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/docs/letter": "new", "B/docs/letter": "old", "B/docs/note": "kept"})
	os.Symlink("docs", dir+"/A/link")
	b := newBench(t, t.TempDir(), anywhere)
	b.folders = &Folders{base: dir}

	for _, kind := range []string{copying, moving} {
		job, err := b.Transfer(b.folders, "A", Item{"", "link"}, Folder{"B", ""}, kind)
		if err != nil {
			t.Fatal(err)
		}
		b.until(t, job.ID, is(Done))
	}
	expect(t, dir+"/B", "docs/ docs/letter=old docs/note=kept link@docs link (2)@docs")
	expect(t, dir+"/A", "docs/ docs/letter=new")
}

// The list of a video names a place of its own choosing: the session of the visitor is not for it.
func TestCookiesStayHome(t *testing.T) {
	seen := map[string]string{}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen["other"] += r.Header.Get("Cookie")
		seen["agent"] = r.UserAgent()
		w.WriteHeader(404)
	}))
	defer other.Close()
	var home *httptest.Server
	home = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen["home"] = r.Header.Get("Cookie")
		fmt.Fprintf(w, "#EXTM3U\n#EXTINF:1,\n%s/a.ts\n#EXT-X-ENDLIST\n", other.URL)
	}))
	defer home.Close()
	b := newBench(t, t.TempDir(), anywhere)
	b.until(t, b.add(t, Order{URL: home.URL + "/list.m3u8", Name: "x", Stream: true, Headers: map[string]string{"Cookie": "session=1", "User-Agent": "me"}}), is(Failed))

	if seen["home"] != "session=1" || seen["other"] != "" || seen["agent"] != "me" {
		t.Fatal(seen)
	}
	from, _ := newSource("https://site.example/list", map[string]string{"Cookie": "session=1"})

	for address, want := range map[string]string{"https://site.example/a": "session=1", "http://site.example/a": "", "https://site.example.evil/a": ""} {
		if r, _ := from.request(t.Context(), address); r.Header.Get("Cookie") != want {
			t.Errorf("%s: %q", address, r.Header.Get("Cookie"))
		}
	}
}

func TestHugeLists(t *testing.T) {
	for name, text := range map[string]string{
		"pieces":   "#EXTM3U\n" + strings.Repeat("a\n", 8<<20),
		"versions": "#EXTM3U\n" + strings.Repeat("#EXT-X-STREAM-INF:BANDWIDTH=1\na\n", 1<<18),
		"a line":   "#EXTM3U\n" + strings.Repeat("a", 1<<20),
	} {
		started := time.Now()
		if _, err := parsePlaylist(text, "https://site/"+strings.Repeat("d/", 500)+"list"); err == nil || time.Since(started) > 20*time.Second {
			t.Errorf("%s: %v after %v", name, err, time.Since(started))
		}
	}
}

// A job that was running each time the server died is not tried for ever.
func TestAJobThatKills(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(dir+"/roots/Downloads", 0o755)
	writeJSON(dir+"/jobs.json", []*record{{Job: Job{ID: "a", State: Running, URL: "http://127.0.0.1:1/", Folder: Folder{"Downloads", ""}, Name: "x"}, Part: "x.part", Crashes: maxCrashes - 1}})
	b := newBench(t, dir, anywhere)

	if job := b.Jobs(false)[0]; job.State != Failed || !strings.Contains(job.Error, "several times") {
		t.Fatal(job)
	}
	// A phone can still ask for it.
	b.Resume("a")

	if job := b.Jobs(false)[0]; job.State == Failed {
		t.Fatal(job)
	}
}

// What a code opened is closed again with it: a conversion under way, the names in the queue.
func TestLockClosesEverything(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg here")
	}
	c, dir := newConverter(t)
	files(t, dir, map[string]string{"A/.pinprotected": ""})
	f := &Folders{base: dir}

	if _, err := c.Start(f, Folder{"A", ""}, "film.mkv", 360, 0); err == nil {
		t.Fatal("converted without a code")
	}
	conversion, err := c.Start(f.as(true), Folder{"A", ""}, "film.mkv", 360, 0)
	if err != nil || !c.Secret(conversion.ID) {
		t.Fatal(err, "not known to be secret")
	}
	b := newBench(t, t.TempDir(), anywhere)
	b.folders = f
	job, err := b.Add(f.as(true), Order{URL: served(t, "x"), Name: "private"}, Folder{"A", ""}, 0)
	if err != nil {
		t.Fatal(err)
	}
	b.until(t, job.ID, is(Done))

	if hidden, shown := b.Jobs(false)[0], b.Jobs(true)[0]; hidden.Name != secretName || hidden.URL != "" || shown.Name != "private" || shown.Dir != "" {
		t.Fatal(hidden, shown)
	}
}
