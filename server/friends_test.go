package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// house is a server with a phone.
type house struct {
	*bench
	phone
	state string
	cut   atomic.Bool // its door is closed
	heard atomic.Int32
	apps  func(addresses, key string) // from then on
}

func newHouse(t *testing.T, name, public string) *house {
	t.Helper()
	h := &house{bench: newBench(t, t.TempDir(), anywhere), state: t.TempDir()}
	devices := &Devices{path: h.state + "/devices.json"}
	d := newDevice("phone of " + name)
	if err := devices.add(d); err != nil {
		t.Fatal(err)
	}
	apps := &Apps{}
	h.apps = func(addresses, key string) { *apps = *NewApps(addresses, key) }
	api := NewAPI(devices, h.Manager, h.folders, &Phone{state: h.state, name: name, public: public, apps: apps}, nil, testGuard(), "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.cut.Load() {
			http.Error(w, "closed", http.StatusBadGateway)

			return
		}
		h.heard.Add(1)
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	time.Sleep(2 * time.Millisecond)
	h.phone = phone{server.URL, d.ID, d.Key}

	return h
}

// tell has the phone ask, and reads the answer.
func (h *house) tell(t *testing.T, op string, more map[string]any, value any) string {
	t.Helper()
	status, answer := h.do(t, op, more)
	if status != 200 {
		t.Fatal(op, status)
	}
	var said struct {
		Error string
		Data  json.RawMessage
	}

	if answer[0] == 0 { // with the bytes of a file
		answer = answer[4 : 4+binary.BigEndian.Uint32([]byte(answer))]
	}
	json.Unmarshal([]byte(answer), &said)

	if value != nil && said.Error == "" {
		if err := json.Unmarshal(said.Data, value); err != nil {
			t.Fatal(op, answer)
		}
	}

	return said.Error
}

// has says that these files are there with what they hold. Without content, that they are not.
func has(t *testing.T, dir string, files map[string]string) {
	t.Helper()

	for name, want := range files {
		got, err := os.ReadFile(dir + "/" + name)
		if want == "" && err == nil {
			t.Error(name, " is there")
		} else if want != "" && string(got) != want {
			t.Errorf("%s: %d bytes, %v", name, len(got), err)
		}
	}
}

type shareList = []map[string]string

// meet has the second join the first.
func meet(t *testing.T, a, b *house, gives, back shareList) {
	t.Helper()
	var invitation struct{ Code, Address, Link string }

	if problem := a.tell(t, "invite", map[string]any{"gives": gives}, &invitation); problem != "" || len(invitation.Code) != 6 {
		t.Fatal(problem, invitation)
	}

	if problem := b.tell(t, "join", map[string]any{"address": a.url, "code": invitation.Code[:3] + " " + invitation.Code[3:], "gives": back}, nil); problem != "" {
		t.Fatal(problem)
	}
}

func (h *house) list(t *testing.T) (all []Seen) {
	t.Helper()
	var answer struct{ Friends []Seen }
	h.tell(t, "friends", nil, &answer)

	return answer.Friends
}

func (h *house) names(t *testing.T, root, dir string) string {
	t.Helper()
	var page Page

	if problem := h.tell(t, "browse", map[string]any{"root": root, "dir": dir}, &page); problem != "" {
		return "! " + problem
	}
	names := []string{}

	for _, e := range page.Entries {
		names = append(names, e.Name)
	}

	return strings.Join(names, ",")
}

func twoHouses(t *testing.T) (a, b *house) {
	t.Helper()
	a, b = newHouse(t, "Attic", ""), newHouse(t, "Cellar", "")
	files(t, a.dir+"/roots", map[string]string{"Films/one.mkv": "first film", "Films/Series/s1/e1.mkv": "episode", "Films/Series/s1/e2.mkv": strings.Repeat("long ", 2_000_000),
		"Films/.secret": "hidden", "Films/Private/.pinprotected": "", "Films/Private/diary.txt": "dear diary", "Work/salary.txt": "a lot", "Drop/there.txt": "there"})
	os.Symlink("../../Work", a.dir+"/roots/Films/Series/out")
	os.Symlink("../Series", a.dir+"/roots/Films/Series/round")
	os.Symlink("/etc", a.dir+"/roots/Films/Series/etc")

	return a, b
}

func TestFriendsMeet(t *testing.T) {
	a, b := twoHouses(t)
	meet(t, a, b, shareList{{"root": "Films", "right": "read"}, {"root": "Films", "dir": "Series", "right": "read"}, {"root": "Drop", "right": "add"}}, nil)
	seen := b.list(t)

	if len(seen) != 1 || seen[0].Name != "Attic" || !seen[0].Online || len(seen[0].Offers) != 3 || seen[0].Offers[1].Name != "Series" || seen[0].Offers[2].Right != "add" || seen[0].Address != a.url {
		t.Fatalf("%+v", seen)
	}
	// The one who invited has no address to call: the other told none.
	if others := a.list(t); len(others) != 1 || others[0].Name != "Cellar" || others[0].Online || len(others[0].Gives) != 3 {
		t.Fatalf("%+v", others)
	}
	mine, _ := a.friends.Get(a.list(t)[0].ID)
	its, _ := b.friends.Get(seen[0].ID)

	if mine.ID != its.ID || !bytes.Equal(mine.In, its.Out) || !bytes.Equal(mine.Out, its.In) || bytes.Equal(mine.In, mine.Out) {
		t.Error("the keys do not match")
	}

	// The owner types it, and gives the way back.
	if problem := b.tell(t, "friend", map[string]any{"friend": its.ID, "address": a.url, "gives": shareList{{"root": "Downloads", "right": "read"}}}, nil); problem != "" {
		t.Error(problem)
	}

	if problem := a.tell(t, "friend", map[string]any{"friend": mine.ID, "address": b.url, "gives": shareList{{"root": "Films", "right": "read"}}}, nil); problem != "" {
		t.Error(problem)
	}

	if others := a.list(t); !others[0].Online || len(others[0].Offers) != 1 || others[0].Offers[0].Name != "Downloads" {
		t.Errorf("%+v", others)
	}

	if got := b.names(t, "@Attic/Drop", ""); got != "! dossier inconnu" && got != "! unknown folder" {
		t.Error("taken back, and still there: ", got)
	}

	// The same people meet again: two friends, two names.
	meet(t, a, b, nil, nil)

	if seen := b.list(t); len(seen) != 2 || seen[1].Name != "Attic (2)" {
		t.Errorf("%+v", seen)
	}

	// Gone on both sides.
	if problem := b.tell(t, "unfriend", map[string]any{"friend": its.ID}, nil); problem != "" {
		t.Error(problem)
	}

	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, still := a.friends.Get(mine.ID); !still {
			break
		}
	}

	if _, still := a.friends.Get(mine.ID); still || len(b.friends.List()) != 1 {
		t.Error("still friends")
	}
}

func TestJoiningIsRefused(t *testing.T) {
	a, b := twoHouses(t)

	for what, gives := range map[string]shareList{
		"protected": {{"root": "Films", "dir": "Private", "right": "read"}}, "hidden": {{"root": "Films", "dir": ".secret", "right": "read"}}, "above": {{"root": "Films", "dir": "../Work", "right": "read"}},
		"unknown right": {{"root": "Films", "right": "all"}}, "no right": {{"root": "Films"}}, "unknown place": {{"root": "Nowhere", "right": "read"}}, "link out": {{"root": "Films", "dir": "Series/out", "right": "read"}},
	} {
		if problem := a.tell(t, "invite", map[string]any{"gives": gives}, nil); problem == "" {
			t.Error(what, " was given")
		}
	}
	join := func(code string) string {
		return b.tell(t, "join", map[string]any{"address": a.url, "code": code}, nil)
	}

	if problem := join("123456"); !strings.Contains(problem, "new code") {
		t.Error(problem)
	}
	var invitation struct{ Code string }
	a.tell(t, "invite", map[string]any{"gives": shareList{}}, &invitation)
	wrong := "000000"

	if invitation.Code == wrong {
		wrong = "000001"
	}

	for range pairingTries {
		if problem := join(wrong); problem != "wrong code" {
			t.Error(problem)
		}
	}

	if problem := join(invitation.Code); !strings.Contains(problem, "new code") {
		t.Error("still open after ", pairingTries, " wrong codes: ", problem)
	}
	a.tell(t, "invite", nil, &invitation)

	if problem := a.tell(t, "join", map[string]any{"address": a.url, "code": invitation.Code}, nil); problem != "this is your own server" {
		t.Error(problem)
	}

	// A code for friends does not pair a phone, nor the other way round.
	a.tell(t, "invite", nil, &invitation)
	s := pairingServer{Server: &httptest.Server{URL: a.url}}

	if status, _, _ := s.begin(t, invitation.Code); status != 409 {
		t.Error("a phone was let in: ", status)
	}

	for text, want := range map[string]string{"portolan.example.org": "https://portolan.example.org", "192.0.2.4:8096": "http://192.0.2.4:8096", "attic:8096": "http://attic:8096",
		"https://a.example/x/": "https://a.example/x", "ftp://a.example": "", "http://me:secret@a.example": "", "": ""} {
		if got := friendAddress(text); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}

func TestRightsOfAFriend(t *testing.T) {
	a, b := twoHouses(t)
	meet(t, a, b, shareList{{"root": "Films", "right": "read"}, {"root": "Drop", "right": "add"}, {"root": "Work", "right": "change"}, {"root": "Films", "dir": "Series", "right": "read"}}, nil)

	if got := b.names(t, "@Attic/Films", ""); got != "Series,one.mkv" {
		t.Error(got)
	}

	// What leads out of the share, what is hidden and what is protected.
	if got := b.names(t, "@Attic/Series", ""); got != "s1" && got != "round,s1" {
		t.Error(got)
	}

	for _, one := range [][3]string{{"@Attic/Films", "Private", "diary.txt"}, {"@Attic/Films", "", ".secret"}, {"@Attic/Films", "..", "salary.txt"}, {"@Attic/Films", "../Work", "salary.txt"},
		{"@Attic/Films", "Series/out", "salary.txt"}, {"@Attic/Series", "out", "salary.txt"}, {"@Attic/Series", "..", "one.mkv"}, {"@Attic/Series", "etc", "passwd"}, {"@Attic/Downloads", "", "x"},
		{"@Attic", "", "x"}, {"@Attic/", "", "x"}, {"@Nobody/Films", "", "one.mkv"}} {
		for _, op := range []string{"read", "info", "browse"} {
			more := map[string]any{"root": one[0], "dir": one[1], "name": one[2]}

			if op == "info" {
				more["items"] = []Item{{one[1], one[2]}}
			}

			if op == "browse" && one[1] == "" && strings.HasPrefix(one[2], ".") {
				continue // the folder itself is fine
			}

			if problem := b.tell(t, op, more, nil); problem == "" {
				t.Error(op, one, " answered")
			} else if strings.Contains(problem, "one-time") {
				t.Error("tells that it is protected: ", one, problem)
			}
		}
	}
	var found Page

	if b.tell(t, "search", map[string]any{"root": "@Attic/Films", "query": "a"}, &found); slices.ContainsFunc(found.Entries, func(e Entry) bool { return e.Name == "Private" || e.Name == "diary.txt" }) {
		t.Errorf("%+v", found)
	}

	// Only what the right allows.
	refused := func(what, op string, more map[string]any) {
		t.Helper()

		if problem := b.tell(t, op, more, nil); problem == "" {
			t.Error(what, " was allowed")
		}
	}
	allowed := func(what, op string, more map[string]any) {
		t.Helper()

		if problem := b.tell(t, op, more, nil); problem != "" {
			t.Error(what, ": ", problem)
		}
	}
	refused("a folder in what is only read", "mkdir", map[string]any{"root": "@Attic/Films", "dir": "new"})
	refused("deleting where one may add", "trash", map[string]any{"root": "@Attic/Drop", "items": []Item{{"", "there.txt"}}})
	refused("renaming where one may add", "rename", map[string]any{"root": "@Attic/Drop", "name": "there.txt", "to": "here.txt"})
	refused("moving", "move", map[string]any{"root": "@Attic/Work", "items": []Item{{"", "salary.txt"}}, "toRoot": "Downloads"})
	refused("protecting", "protect", map[string]any{"root": "@Attic/Work"})
	refused("extracting", "extract", map[string]any{"root": "@Attic/Work", "name": "salary.txt", "toRoot": "Downloads"})
	refused("a download into it", "add", map[string]any{"root": "@Attic/Drop", "url": "http://example.org/a"})
	allowed("a folder where one may add", "mkdir", map[string]any{"root": "@Attic/Drop", "dir": "new"})
	allowed("renaming where one may change", "rename", map[string]any{"root": "@Attic/Work", "name": "salary.txt", "to": "pay.txt"})
	files(t, a.dir+"/roots", map[string]string{"Work/old/a.txt": "a", "Work/kept/.pinprotected": "", "Work/kept/b.txt": "b"})
	allowed("deleting where one may change", "trash", map[string]any{"root": "@Attic/Work", "items": []Item{{"", "old"}}})
	refused("deleting a protected folder", "trash", map[string]any{"root": "@Attic/Work", "items": []Item{{"", "kept"}}})
	has(t, a.dir+"/roots/Work", map[string]string{"kept/b.txt": "b", "pay.txt": "a lot", "old/a.txt": "", "salary.txt": ""})

	if all, _ := a.folders.Trashed("Work"); len(all) != 1 || all[0].Root != "Work" || all[0].Name != "old" {
		t.Errorf("the owner does not find it: %+v", all)
	}

	// Protected after it was given.
	files(t, a.dir+"/roots", map[string]string{"Work/.pinprotected": ""})

	if got := b.names(t, "@Attic/Work", ""); got != "! unknown folder" {
		t.Error(got)
	}
	journal, _ := os.ReadFile(a.state + "/journal.log")

	if !strings.Contains(string(journal), `"@Cellar" trash "Work/old`) {
		t.Error(string(journal))
	}
}

func TestCopiesBetweenFriends(t *testing.T) {
	a, b := twoHouses(t)
	meet(t, a, b, shareList{{"root": "Films", "right": "read"}, {"root": "Drop", "right": "add"}}, nil)
	copied := func(from, dir, name, to, toDir string) Job {
		t.Helper()
		var out Outcome

		if problem := b.tell(t, "copy", map[string]any{"root": from, "items": []Item{{dir, name}}, "toRoot": to, "toDir": toDir}, &out); problem != "" || len(out.Jobs) != 1 {
			t.Fatal(problem, out)
		}

		return b.until(t, out.Jobs[0], func(j Job) bool { return j.State == Done || j.State == Failed })
	}
	long := strings.Repeat("long ", 2_000_000)

	if done := copied("@Attic/Films", "", "Series", "Downloads", "from Attic"); done.State != Done || done.Received != done.Size || done.Size != int64(len(long)+7) {
		t.Errorf("%+v", done)
	}
	has(t, b.dir+"/roots/Downloads/from Attic/Series", map[string]string{"s1/e1.mkv": "episode", "s1/e2.mkv": long, "round/s1/e1.mkv": "", "out/salary.txt": ""})
	was, _ := os.Stat(a.dir + "/roots/Films/Series/s1/e1.mkv")

	if is, _ := os.Stat(b.dir + "/roots/Downloads/from Attic/Series/s1/e1.mkv"); !is.ModTime().Equal(was.ModTime()) {
		t.Error("another date")
	}

	if done := copied("@Attic/Films", "", "one.mkv", "Downloads", ""); done.State != Done {
		t.Errorf("%+v", done)
	}

	// And the other way, where the friend lets it.
	files(t, b.dir+"/roots/Downloads", map[string]string{"gift/card.txt": "for you", "gift/empty": "", "gift/.hidden": "no", "gift/more/big.bin": long})
	os.Symlink("/etc/passwd", b.dir+"/roots/Downloads/gift/link")

	if done := copied("Downloads", "", "gift", "@Attic/Drop", ""); done.State != Done || done.Received != done.Size {
		t.Errorf("%+v", done)
	}
	has(t, a.dir+"/roots/Drop", map[string]string{"gift/card.txt": "for you", "gift/more/big.bin": long, "there.txt": "there", "gift/.hidden": "", "gift/link": ""})

	if info, err := os.Stat(a.dir + "/roots/Drop/gift/empty"); err != nil || info.Size() != 0 {
		t.Error("the empty file: ", err)
	}

	if done := copied("Downloads", "", "gift", "@Attic/Films", ""); done.State != Failed {
		t.Errorf("%+v", done)
	}

	// The door closes in the middle, and opens again.
	b.backoff = 5 * time.Millisecond
	a.cut.Store(true)
	var out Outcome
	b.tell(t, "copy", map[string]any{"root": "@Attic/Films", "items": []Item{{"Series/s1", "e2.mkv"}}, "toRoot": "Downloads"}, &out)
	time.Sleep(30 * time.Millisecond)
	a.cut.Store(false)

	if done := b.until(t, out.Jobs[0], is(Done)); done.Name != "e2.mkv" {
		t.Errorf("%+v", done)
	}

	if got, _ := os.ReadFile(b.dir + "/roots/Downloads/e2.mkv"); string(got) != long {
		t.Error(len(got))
	}
}

// A file that is not the one of a moment ago is taken from the beginning, and what is there of the same one is kept.
func TestCopyGoesOn(t *testing.T) {
	a, b := twoHouses(t)
	meet(t, a, b, shareList{{"root": "Films", "right": "read"}}, nil)
	info, _ := os.Stat(a.dir + "/roots/Films/Series/s1/e2.mkv")
	version := (func() string {
		c, err := a.folders.Read(Folder{"Films", "Series/s1"}, "e2.mkv", View{Limit: 1})
		if err != nil {
			t.Fatal(err)
		}

		return c.Version
	})()

	for name, one := range map[string]struct {
		validator, begun, want string
	}{
		"the same": {".|" + version, "LONG ", "LONG "}, "another": {".|1-1", "LONG ", "long "}, "unknown": {"", "LONG ", "long "},
	} {
		r := &record{Job: Job{ID: newID(), Kind: copying, Name: "e2.mkv", Folder: Folder{"Downloads", ""}}, From: "@Attic/Films", Source: "Series/s1/e2.mkv", Validator: one.validator}
		r.Part = "e2.mkv." + r.ID + ".part"
		os.WriteFile(b.dir+"/roots/Downloads/"+r.Part, []byte(one.begun), 0o644)
		final, err := b.fromAway(t.Context(), r)
		got, _ := os.ReadFile(b.dir + "/roots/Downloads/" + final)

		if err != nil || int64(len(got)) != info.Size() || string(got[:5]) != one.want {
			t.Error(name, err, len(got), string(got[:min(5, len(got))]))
		}
	}
}

func TestDoorOfTheFriends(t *testing.T) {
	a, b := twoHouses(t)
	meet(t, a, b, shareList{{"root": "Work", "right": "change"}}, shareList{{"root": "Downloads", "right": "change"}})
	files(t, b.dir+"/roots/Downloads", map[string]string{"salary.txt": "not the one"})
	its := b.friends.List()[0]
	knock := func(url, door, id string, key []byte, op string, more map[string]any) (int, string) {
		t.Helper()
		l := phone{url, id, key}.request("n"+newID(), op, time.Now(), more)
		r, _ := http.NewRequest("POST", url+door, bytes.NewReader(l.body))
		r.Header.Set("X-Device", id)
		r.Header.Set("X-Order", l.order)
		response, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		plain, _ := unseal(key, body, "answer|"+l.id)

		return response.StatusCode, string(plain)
	}
	del := map[string]any{"root": "Work", "items": []Item{{"", "salary.txt"}}}

	// What one side asks cannot be sent back to it.
	back := map[string]any{"root": "Downloads", "items": []Item{{"", "salary.txt"}}}

	if status, _ := knock(b.url, "/friends", its.ID, its.Out, "trash", back); status != 401 {
		t.Error("it takes its own requests: ", status)
	}

	// Each key opens its own door.
	if status, _ := knock(a.url, "/api", its.ID, its.Out, "trash", del); status != 401 {
		t.Error("a friend comes in as a phone: ", status)
	}

	if status, _ := knock(a.url, "/friends", a.id, a.key, "trash", del); status != 401 {
		t.Error("a phone comes in as a friend: ", status)
	}

	// And behind this one, only what is meant for friends.
	for _, op := range []string{"home", "status", "places", "storage", "jobs", "add", "exit", "ssh", "friends", "invite", "unlock", "restore", "purge", "trashed", "copy", "move", "compress", "extract", "cast", "protect", "folders"} {
		status, answer := knock(a.url, "/friends", its.ID, its.Out, op, map[string]any{"root": "Work", "code": "123456", "url": "http://example.org"})

		if status != 200 || !strings.Contains(answer, `"error":`) {
			t.Error(op, status, answer)
		}
	}
	expect(t, a.dir+"/roots/Work", "salary.txt=a lot")

	// The same envelope a second time.
	l := phone{a.url, its.ID, its.Out}.request("once", "hello", time.Now(), nil)

	for _, want := range []int{200, 401} {
		r, _ := http.NewRequest("POST", a.url+"/friends", bytes.NewReader(l.body))
		r.Header.Set("X-Device", its.ID)
		r.Header.Set("X-Order", l.order)
		response, _ := http.DefaultClient.Do(r)
		response.Body.Close()

		if response.StatusCode != want {
			t.Error(response.StatusCode)
		}
	}
}

// A friend cannot have this server knock at the doors of its own network by saying that it lives there.
func TestToldAddressIsOnTheInternet(t *testing.T) {
	inside := newHouse(t, "Inside", "")
	a, b := newHouse(t, "Attic", ""), newHouse(t, "Cellar", inside.url)
	a.friends.far = NewClient(publicAddress)
	meet(t, a, b, nil, nil)
	before := inside.heard.Load()

	if seen := a.list(t); len(seen) != 1 || seen[0].Online || seen[0].Address != inside.url {
		t.Errorf("%+v", seen)
	}

	if inside.heard.Load() != before {
		t.Error("it knocked")
	}
	// Unless the owner says so.
	a.tell(t, "friend", map[string]any{"friend": a.friends.List()[0].ID, "address": b.url}, nil)

	if seen := a.list(t); !seen[0].Online {
		t.Errorf("%+v", seen)
	}
}

func TestWhatAFriendSaysIsChecked(t *testing.T) {
	all := []Offered{{"Films", "read"}, {"../x", "read"}, {".hidden", "read"}, {"ok", "all"}, {"line\nbreak", "read"}, {"", "read"}}

	if got := offered(all); len(got) != 1 || got[0].Name != "Films" {
		t.Error(got)
	}

	if got := friendName("@@../Paul/x"); strings.ContainsAny(got, "/@") || got == "" {
		t.Error(got)
	}

	// A listing whose names would lead elsewhere.
	who := Friend{ID: newID(), Name: "Bad", Out: make([]byte, 32)}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sealed, _ := base64.StdEncoding.DecodeString(r.Header.Get("X-Order"))
		order, _ := unseal(who.Out, sealed, "order|"+who.ID)
		var said Announce
		json.Unmarshal(order, &said)
		body, _ := io.ReadAll(r.Body)
		plain, _ := unseal(who.Out, body, "request|"+who.ID+"|"+said.ID)
		var asked Request
		asked.parse(plain)
		answer := `{"data":{"folder":true}}`

		if asked.Op == "browse" {
			answer = `{"data":{"total":4,"entries":[{"name":"../../evil","size":1},{"name":".hidden","size":1},{"name":"a/b","size":1},{"name":"ok.txt","size":-5}]}}`
		}
		w.Write(seal(who.Out, []byte(answer), "answer|"+said.ID))
	}))
	defer bad.Close()
	who.Typed = bad.URL
	h := newHouse(t, "Attic", "")
	nodes, total, err := h.tree(t.Context(), friendly{h.Manager, who}, "x", "y")

	if err != nil || len(nodes) != 1 || total != 0 {
		t.Error(nodes, total, err)
	}
}
