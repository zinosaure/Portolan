package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const appsKey = "0123456789abcdef"

// fakeAgent shows what it is told to, and says again what it hears.
func fakeAgent(t *testing.T) (*httptest.Server, chan string) {
	t.Helper()
	heard := make(chan string, 10)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != appsKey {
			http.Error(w, "refused", 401)

			return
		}

		if r.URL.Path != "/stream" {
			if heard <- r.Method + " " + r.URL.RequestURI(); r.Method == "GET" {
				io.WriteString(w, `{"holds":"appimage","programs":[{"id":"Editor 2.AppImage","name":"Editor","kind":"code","running":true}]}`)
			}

			return
		}
		heard <- r.URL.RawQuery
		conn, both, _ := http.NewResponseController(w).Hijack()
		defer conn.Close()
		io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: portolan\r\n\r\n")
		picture := bytes.Repeat([]byte("picture "), 20_000)
		conn.Write(append(binary.BigEndian.AppendUint32([]byte{1}, uint32(len(picture))), picture...))

		for {
			head := make([]byte, 5)

			if _, err := io.ReadFull(both.Reader, head); err != nil {
				return
			}
			body := make([]byte, binary.BigEndian.Uint32(head[1:]))
			io.ReadFull(both.Reader, body)
			heard <- string(head[:1]) + string(body)

			if string(body) == "leave" {
				conn.Write(append(binary.BigEndian.AppendUint32([]byte{appEnd}, 5), "ended"...))

				return
			}
		}
	}))
	t.Cleanup(s.Close)

	return s, heard
}

// viewer is a phone that looks, with a WebSocket of its own.
type viewer struct {
	net.Conn
	in       *bufio.Reader
	down, up *sealed
}

func (p phone) look(t *testing.T, app string, at time.Time, id string) (*viewer, int) {
	t.Helper()
	plain, _ := json.Marshal(map[string]any{"id": id, "time": at.UnixMilli(), "app": app, "width": 1080, "height": 2340, "scale": 2, "lang": "fr"})
	conn, err := net.Dial("tcp", strings.TrimPrefix(p.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(20 * time.Second))
	r, _ := http.NewRequest("GET", p.url+"/stream", nil)
	r.Header = http.Header{"X-Device": {p.id}, "X-Order": {base64.StdEncoding.EncodeToString(seal(p.key, plain, "stream|"+p.id))}, "Upgrade": {"websocket"},
		"Connection": {"Upgrade"}, "Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="}}
	r.Write(conn)
	in := bufio.NewReader(conn)
	response, err := http.ReadResponse(in, r)
	if err != nil {
		t.Fatal(err)
	}

	if response.StatusCode == 101 && response.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" { // the example of the standard
		t.Error("wrong answer ", response.Header)
	}

	return &viewer{conn, in, oneWay(p.key, id, "to the phone"), oneWay(p.key, id, "from the phone")}, response.StatusCode
}

func (v *viewer) say(kind, first byte, message []byte) {
	mask := make([]byte, 4)
	rand.Read(mask)
	head := binary.BigEndian.AppendUint16([]byte{first | kind, 128 | 126}, uint16(len(message)))
	head = append(head, mask...)

	for i, b := range message {
		head = append(head, b^mask[i&3])
	}
	v.Write(head)
}

func (v *viewer) hear(t *testing.T) (kind byte, message []byte) {
	t.Helper()
	head := make([]byte, 2)

	if _, err := io.ReadFull(v.in, head); err != nil {
		return 0, nil
	}
	size := uint64(head[1])

	if size == 126 {
		long := make([]byte, 2)
		io.ReadFull(v.in, long)
		size = uint64(binary.BigEndian.Uint16(long))
	} else if size == 127 {
		long := make([]byte, 8)
		io.ReadFull(v.in, long)
		size = binary.BigEndian.Uint64(long)
	}
	message = make([]byte, size)
	io.ReadFull(v.in, message)

	return head[0] & 15, message
}

func TestAppIsShown(t *testing.T) {
	agent, heard := fakeAgent(t)
	h := newHouse(t, "Attic", "")

	if status, answer := h.do(t, "apps", nil); status != 200 || !strings.Contains(answer, `"apps":[]`) {
		t.Error(status, answer)
	}
	h.apps(agent.URL+"/, http://127.0.0.1:1", appsKey)

	if names := NewApps(" editor,,http://10.0.0.1:1/", appsKey); !slices.Equal(names.address, []string{"http://editor:8090", "http://10.0.0.1:1"}) {
		t.Fatal(names.address)
	}

	if _, answer := h.do(t, "apps", map[string]any{"lang": "fr"}); !strings.Contains(answer, `"id":"0/Editor 2.AppImage","name":"Editor","kind":"code","running":true,"watched":false,"added":true`) ||
		!strings.Contains(answer, `"id":"1/","name":"127.0.0.1"`) || !strings.Contains(answer, "ne répond pas") || strings.Contains(answer, appsKey) {
		t.Error(answer)
	}
	<-heard
	id := newID()
	v, status := h.look(t, "0/Editor 2.AppImage", time.Now(), id)

	if status != 101 || <-heard != "height=2340&scale=2.00&width=1080&program=Editor+2.AppImage" {
		t.Fatal(status)
	}
	kind, message := v.hear(t)
	picture, err := v.down.open(message)

	if kind != socketBytes || err != nil || picture[0] != 1 || len(picture) != 160_001 || bytes.Contains(message, []byte("picture")) {
		t.Fatal(kind, err, len(message))
	}

	// In two parts, with a sign of life in between.
	whole := v.up.seal([]byte("\x03hello"))
	v.say(socketBytes, 0, whole[:4])
	v.say(socketPing, socketWhole, []byte("?"))
	v.say(socketMore, socketWhole, whole[4:])

	if got := <-heard; got != "\x03hello" {
		t.Errorf("%q", got)
	}

	if kind, message := v.hear(t); kind != socketPong || string(message) != "?" {
		t.Error(kind, message)
	}
	v.say(socketBytes, socketWhole, v.up.seal([]byte("\x03leave")))
	<-heard
	_, message = v.hear(t)

	if plain, err := v.down.open(message); err != nil || string(plain) != "\x06ended" {
		t.Error(plain, err)
	}

	if _, answer := h.do(t, "closeapp", map[string]any{"app": "0/Editor 2.AppImage"}); strings.Contains(answer, "error") || <-heard != "POST /close?program=Editor+2.AppImage" {
		t.Error(answer)
	}

	if _, answer := h.do(t, "removeapp", map[string]any{"app": "0/Editor 2.AppImage"}); strings.Contains(answer, "error") || <-heard != "POST /remove?program=Editor+2.AppImage" {
		t.Error(answer)
	}

	// Seen once, too old, for another door, by a stranger.
	if _, status := h.look(t, "0", time.Now(), id); status != 401 {
		t.Error("twice: ", status)
	}

	if _, status := h.look(t, "0", time.Now().Add(-time.Hour), newID()); status != 401 {
		t.Error("old: ", status)
	}
	stranger := h.phone
	stranger.key = newDevice("x").Key

	if _, status := stranger.look(t, "0", time.Now(), newID()); status != 401 {
		t.Error("stranger: ", status)
	}
}

// What was recorded cannot be said again, nor in another order.
func TestStreamKeepsItsOrder(t *testing.T) {
	agent, heard := fakeAgent(t)
	h := newHouse(t, "Attic", "")
	h.apps(agent.URL, appsKey)
	v, _ := h.look(t, "0", time.Now(), newID())
	<-heard
	first := v.up.seal([]byte("\x03one"))
	v.say(socketBytes, socketWhole, first)

	if got := <-heard; got != "\x03one" {
		t.Errorf("%q", got)
	}
	v.say(socketBytes, socketWhole, first)
	v.say(socketBytes, socketWhole, v.up.seal([]byte("\x03two")))

	for kind := byte(1); kind != 0; {
		kind, _ = v.hear(t)
	}

	select {
	case got := <-heard:
		t.Errorf("heard %q", got)
	default:
	}
}

// The phone shows the reason as it comes, so in its own language, and never what the network said.
func TestAppThatIsNotThere(t *testing.T) {
	h := newHouse(t, "Attic", "")
	silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, _ := http.NewResponseController(w).Hijack()
		conn.Close()
	}))
	t.Cleanup(silent.Close)
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "the application does not start", http.StatusInternalServerError)
	}))
	t.Cleanup(broken.Close)
	h.apps("http://127.0.0.1:1,"+silent.URL+","+broken.URL, appsKey)

	for app, want := range map[string]string{"0": "cette application ne répond pas", "1": "cette application ne répond pas", "2": "cette application ne démarre pas", "7": "application inconnue"} {
		v, status := h.look(t, app, time.Now(), newID())
		_, message := v.hear(t)

		if plain, err := v.down.open(message); status != 101 || err != nil || string(plain[1:]) != want {
			t.Error(app, status, string(plain), err)
		}
	}
}

func TestProgramIsAdded(t *testing.T) {
	agent, heard := fakeAgent(t)
	h := newHouse(t, "Attic", "")

	for name, content := range map[string]string{"Krita/bin/krita.exe": "program", "Krita/readme.txt": "words", "krita.AppImage": "image", "top.exe": "program"} {
		file := filepath.Join(h.dir, "roots/Downloads", name)
		os.MkdirAll(filepath.Dir(file), 0o755)
		os.WriteFile(file, []byte(content), 0o644)
	}
	ask := func(dir, name string, whole bool) string {
		t.Helper()
		_, answer := h.do(t, "addapp", map[string]any{"root": "Downloads", "dir": dir, "name": name, "whole": whole})

		return answer
	}

	if answer := ask("", "krita.AppImage", false); !strings.Contains(answer, "not turned on") {
		t.Error(answer)
	}
	h.apps(agent.URL, appsKey)

	for _, one := range []struct {
		dir, name string
		whole     bool
		want      string
	}{
		{"Krita", "readme.txt", false, "only a .AppImage"},
		{"Krita/bin", "krita.exe", false, "not turned on"}, // this container has no Wine
		{"", "top.exe", true, "a folder of its own"},
		{"", "none.AppImage", false, "error"},
		{"..", "krita.AppImage", false, "error"},
	} {
		if answer := ask(one.dir, one.name, one.whole); !strings.Contains(answer, one.want) {
			t.Error(one, answer)
		}
	}

	if job := h.wait(t, ask("", "krita.AppImage", false)); job.State != Done || job.Kind != installing {
		t.Fatal(job)
	}
	shelf := filepath.Join(h.dir, "apps", "127.0.0.1", "program")

	if found, err := os.ReadFile(filepath.Join(shelf, "krita.AppImage")); string(found) != "image" {
		t.Error(string(found), err)
	}

	if left, _ := os.ReadDir(shelf); len(left) != 1 {
		t.Error(left)
	}

	for len(heard) > 0 {
		<-heard
	}
}

// shelved is a house with a container for the programs of Windows, and the folder where a phone puts them.
func shelved(t *testing.T) (*house, string) {
	t.Helper()
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"holds":"windows","programs":[]}`) }))
	t.Cleanup(agent.Close)
	h := newHouse(t, "Attic", "")
	h.apps(agent.URL, appsKey)

	return h, h.dir + "/apps/127.0.0.1/program"
}

// addProgram waits for the end of the copy, and gives what went wrong before or during it.
func (h *house) addProgram(t *testing.T, dir, name string, whole bool) (Job, string) {
	t.Helper()
	var job Job

	if problem := h.tell(t, "addapp", map[string]any{"root": "Downloads", "dir": dir, "name": name, "whole": whole}, &job); problem != "" {
		return job, problem
	}
	job = h.until(t, job.ID, func(j Job) bool { return j.State == Done || j.State == Failed })

	return job, job.Error
}

// A program brings its folder, with the files it needs. A note then says to the agent which one was chosen, since there can be several.
func TestProgramWithItsFolder(t *testing.T) {
	h, shelf := shelved(t)
	downloads := h.dir + "/roots/Downloads/"
	files(t, downloads, map[string]string{"Tools/ZoomIt.exe": "zoom", "Tools/procexp.exe": "a larger one", "Castle/Binaries/Win64/Shipping.EXE": "game", "Castle/Data/map": "walls",
		"bin/top.exe": "top", "Trap/trap.exe": "trap"})
	os.Symlink("../ZoomIt/ZoomIt.exe", downloads+"Trap/"+chosenNote) // it would replace the program of another
	os.Symlink("Tools", downloads+"Linked")
	os.Symlink("Tools/ZoomIt.exe", downloads+"latest.exe")

	for _, one := range []struct{ dir, name, called, chosen, holds string }{
		{"Tools", "ZoomIt.exe", "ZoomIt", "ZoomIt.exe", "zoom"},
		{"Tools", "procexp.exe", "procexp", "procexp.exe", "a larger one"},
		{"Tools", "ZoomIt.exe", "ZoomIt (2)", "ZoomIt.exe", "zoom"},
		{"Castle/Binaries/Win64", "Shipping.EXE", "Castle", "Binaries/Win64/Shipping.EXE", "game"}, // what it needs is further up
		{"bin", "top.exe", "top", "top.exe", "top"},                                                // but never as far as the shared place
		{"Trap", "trap.exe", "trap", "trap.exe", "trap"},
	} {
		if job, problem := h.addProgram(t, one.dir, one.name, true); problem != "" || job.Name != one.called {
			t.Error(one, problem, job.Name)
		}
		has(t, shelf+"/"+one.called, map[string]string{one.chosen: one.holds, ".portolan-program": one.chosen}) // the name that the agent looks for
	}
	has(t, shelf, map[string]string{"Castle/Data/map": "walls", "ZoomIt/procexp.exe": "a larger one", "ZoomIt/ZoomIt.exe": "zoom"})

	if job, problem := h.addProgram(t, "Tools", "ZoomIt.exe", false); problem != "" || job.Name != "ZoomIt.exe" {
		t.Error(problem, job.Name)
	}

	// The app announces the same folders, see FilesActivityTest.java.
	for dir, want := range map[string]string{"": ".", "Tools": "Tools", "Castle/Binaries/Win64": "Castle", "a/b/BIN/x86/x64": "a/b", "bin/win32": "bin", "a/bin/b": "a/bin/b", "a/cabin": "a/cabin"} {
		if got := wholeFolder(dir); got != want {
			t.Errorf("%s: %s", dir, got)
		}
	}

	// The copy of a link would lead nowhere.
	for _, one := range []struct {
		dir, name string
		whole     bool
	}{{"Linked", "ZoomIt.exe", true}, {"", "latest.exe", false}} {
		if _, problem := h.addProgram(t, one.dir, one.name, one.whole); !strings.Contains(problem, "only a link") {
			t.Error(one, problem)
		}
	}
}

// A protected folder that would go with a program asks for the code, as it does for a copy. A code given for something else makes a secret of nothing.
func TestProgramBehindACode(t *testing.T) {
	h, shelf := shelved(t)
	files(t, h.dir+"/roots/Downloads", map[string]string{"Halo/bin/halo.exe": "game", "Halo/saves/.pinprotected": "", "Halo/saves/one": "level 9", "plain.exe": "words"})

	if _, answer := h.do(t, "addapp", map[string]any{"root": "Downloads", "dir": "Halo/bin", "name": "halo.exe", "whole": true}); !strings.Contains(answer, `"locked":true`) {
		t.Error(answer)
	}
	h.tell(t, "unlock", map[string]any{"code": "123456"}, nil)

	if _, problem := h.addProgram(t, "Halo/bin", "halo.exe", true); problem != "" {
		t.Error(problem)
	}

	if _, problem := h.addProgram(t, "", "plain.exe", false); problem != "" {
		t.Error(problem)
	}
	has(t, shelf, map[string]string{"Halo/saves/one": "level 9", "plain.exe": "words"})

	if jobs := h.Jobs(false); jobs[0].Name != "plain.exe" || jobs[1].Name != secretName {
		t.Error(jobs[0].Name, jobs[1].Name)
	}
}

func TestAbandonedProgramLeavesNothing(t *testing.T) {
	h, shelf := shelved(t)
	content := map[string]string{"Game/game.exe": "program"}

	for i := range 400 {
		content[fmt.Sprintf("Game/data/%d", i)] = strings.Repeat("x", 200_000)
	}
	files(t, h.dir+"/roots/Downloads", content)
	var job Job
	h.tell(t, "addapp", map[string]any{"root": "Downloads", "dir": "Game", "name": "game.exe", "whole": true}, &job)
	h.until(t, job.ID, func(j Job) bool { return j.Received > 0 })
	h.stop()

	if left, _ := os.ReadDir(shelf); len(left) != 1 || !partial.MatchString(left[0].Name()) {
		t.Fatal("not halfway: ", left)
	}
	h.Remove(job.ID)
	expect(t, shelf, "")
}

// The phone is told what happened, and not always that the key is wrong. An agent may first have to close the program, which takes a moment.
func TestAppIsTakenAway(t *testing.T) {
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("program") {
		case "open":
			time.Sleep(5500 * time.Millisecond)
		case "gone":
			http.Error(w, "no such program", http.StatusNotFound)
		case "stuck":
			http.Error(w, "permission denied", http.StatusInternalServerError)
		case "locked":
			http.Error(w, "refused", http.StatusUnauthorized)
		}
	}))
	defer agent.Close()
	h := newHouse(t, "Attic", "")
	h.apps(agent.URL, appsKey)

	for program, want := range map[string]string{"open": "", "gone": "unknown application", "stuck": "this application could not do it: the journal of its container says why",
		"locked": "this application refuses the key of this server"} {
		if got := h.tell(t, "removeapp", map[string]any{"app": "0/" + program}, nil); got != want {
			t.Errorf("%s: %q", program, got)
		}
	}
}
