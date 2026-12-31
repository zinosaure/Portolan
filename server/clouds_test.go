package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeDrive answers as the API of Infomaniak does: by numbers, page after page.
type fakeDrive struct {
	*httptest.Server
	mu       sync.Mutex
	files    map[int64]*fakeFile
	next     int64
	sessions map[string]*fakeSession
	marks    map[string]int64 // of the uploads in one go
	asked    []string
	page     int
	host     string // of the uploads in pieces

	fail  func(r *http.Request) int // a status instead of the answer, or 0
	cut   int                       // downloads to end too early
	lose  string                    // the end of an address whose next answer does not come
	alone bool                      // only the private folder at the top
	most  int                       // uploads in pieces at once, or 0
}

type fakeFile struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Size     int64  `json:"size"`
	Modified int64  `json:"last_modified_at"`
	Status   string `json:"status,omitempty"`
	Path     string `json:"path,omitempty"`
	in       int64
	data     []byte
}

type fakeSession struct {
	order struct {
		Directory int64  `json:"directory_id"`
		Name      string `json:"file_name"`
		Conflict  string `json:"conflict"`
		Size      int64  `json:"total_size"`
		Pieces    int    `json:"total_chunks"`
		Modified  int64  `json:"last_modified_at"`
	}
	pieces map[int][]byte
}

const goodToken = "secret-of-the-drive"

func newFakeDrive(t *testing.T) *fakeDrive {
	t.Helper()
	d := &fakeDrive{files: map[int64]*fakeFile{}, next: 10, sessions: map[string]*fakeSession{}, marks: map[string]int64{}, page: 2, alone: true}
	d.files[1] = &fakeFile{ID: 1, Type: "dir"}
	d.files[5] = &fakeFile{ID: 5, Name: "Private", Type: "dir", in: 1}
	d.Server = httptest.NewServer(d)
	t.Cleanup(d.Close)
	before := kDriveAPI
	kDriveAPI = d.URL
	t.Cleanup(func() { kDriveAPI = before })

	return d
}

// put makes a file with all the folders above it, from the top.
func (d *fakeDrive) put(name, data string) *fakeFile {
	d.mu.Lock()
	defer d.mu.Unlock()
	in := int64(1)
	parts := strings.Split(name, "/")

	for _, part := range parts[:len(parts)-1] {
		if found := d.child(in, part); found != nil {
			in = found.ID
		} else {
			in = d.add(in, part, "dir", nil, 1_700_000_000).ID
		}
	}

	return d.add(in, parts[len(parts)-1], "file", []byte(data), 1_700_000_000)
}

func (d *fakeDrive) child(in int64, name string) *fakeFile {
	for _, f := range d.files {
		if f.in == in && f.Name == name && f.Status == "" {
			return f
		}
	}

	return nil
}

func (d *fakeDrive) add(in int64, name, kind string, data []byte, modified int64) *fakeFile {
	d.next++
	f := &fakeFile{ID: d.next, Name: name, Type: kind, Size: int64(len(data)), Modified: modified, in: in, data: data}
	d.files[f.ID] = f

	return f
}

func (d *fakeDrive) path(f *fakeFile) string {
	if f.in == 0 {
		return ""
	}

	return d.path(d.files[f.in]) + "/" + f.Name
}

// shown is all that is there, "folder/file=content" by "folder/file=content".
func (d *fakeDrive) shown() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	all := []string{}

	for _, f := range d.files {
		gone := false

		for at := f; at != nil; at = d.files[at.in] {
			gone = gone || at.Status != ""
		}

		if !gone && f.Type == "file" {
			content := string(f.data)
			if len(content) > 20 {
				content = fmt.Sprint(len(content))
			}
			all = append(all, strings.TrimPrefix(d.path(f), "/")+"="+content)
		} else if !gone && !slices.ContainsFunc(slices.Collect(maps.Values(d.files)), func(other *fakeFile) bool { return other.in == f.ID && other.Status == "" }) {
			all = append(all, strings.TrimPrefix(d.path(f), "/")+"/")
		}
	}
	slices.Sort(all)

	return strings.Join(all, " ")
}

func (d *fakeDrive) free(in int64, name string) string {
	return free(name, func(name string) bool { return d.child(in, name) != nil })
}

func (d *fakeDrive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	d.mu.Lock()

	if d.lose != "" && strings.HasSuffix(r.URL.Path, d.lose) {
		d.lose = ""
		d.mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(body))
		d.ServeHTTP(httptest.NewRecorder(), r)
		w.WriteHeader(502)

		return
	}
	defer d.mu.Unlock()
	d.asked = append(d.asked, r.Method+" "+r.URL.Path)
	refuse := func(status int, code string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"result":"error","error":{"code":%q,"description":"In the words of the cloud"}}`, code)
	}
	tell := func(data any, more map[string]any) {
		answer := map[string]any{"result": "success", "data": data}
		maps.Copy(answer, more)
		json.NewEncoder(w).Encode(answer)
	}

	if d.fail != nil {
		if status := d.fail(r); status != 0 {
			w.Header().Set("Retry-After", "0")
			refuse(status, "some_error")

			return
		}
	}

	if r.Header.Get("Authorization") != "Bearer "+goodToken {
		refuse(401, "not_authorized")

		return
	}
	parts, query := strings.Split(strings.Trim(r.URL.Path, "/"), "/"), r.URL.Query()
	number := func(i int) int64 {
		if i >= len(parts) {
			return 0
		}
		n, _ := strconv.ParseInt(parts[i], 10, 64)

		return n
	}

	switch what := r.Method + " " + strings.Join(append([]string{}, parts[min(3, len(parts)):]...), "/"); {
	case r.URL.Path == "/1/accounts":
		tell([]map[string]any{{"id": 7}, {"id": 8}}, nil)

		return
	case r.URL.Path == "/2/drive":
		if query.Get("account_id") != "7" {
			refuse(403, "access_denied")

			return
		}
		tell([]map[string]any{{"id": 42, "name": "Home/drive", "size": 1000, "used_size": 10}}, nil)

		return
	case number(2) != 42:
		refuse(403, "access_denied")

		return
	case what == "GET ":
		tell(map[string]any{"id": 42, "name": "Home/drive", "size": 1000, "used_size": 10}, nil)

		return
	case what == "GET files/search":
		found := []fakeFile{}

		for _, f := range d.files {
			if f.in != 0 && strings.Contains(strings.ToLower(f.Name), strings.ToLower(query.Get("query"))) && strings.HasPrefix(d.path(f), d.path(d.files[atoi(query.Get("directory_id"))])+"/") {
				one := *f
				one.Path = d.path(f)
				found = append(found, one)
			}
		}
		tell(found, map[string]any{"has_more": false})

		return
	case what == "POST upload":
		// The rules of its documentation, which it applies to the letter.
		if mark := query.Get("client_token"); !regexp.MustCompile(`^[\w!-]{16,36}$`).MatchString(mark) || len(query.Get("file_name")) > 255 || len(body) > 1_000_000_000 {
			refuse(422, "validation_failed")

			return
		}

		if mark := query.Get("client_token"); d.marks[mark] != 0 {
			tell(d.files[d.marks[mark]], nil)

			return
		}

		if atoi(query.Get("total_size")) != int64(len(body)) || query.Get("conflict") != "rename" {
			refuse(400, "upload_error")

			return
		}
		in := atoi(query.Get("directory_id"))
		made := d.add(in, d.free(in, query.Get("file_name")), "file", body, atoi(query.Get("last_modified_at")))
		d.marks[query.Get("client_token")] = made.ID
		tell(made, nil)

		return
	case what == "POST upload/session/start":
		if d.most > 0 && len(d.sessions) >= d.most {
			refuse(422, "validation_failed")

			return
		}
		d.next++
		s, token := &fakeSession{pieces: map[int][]byte{}}, fmt.Sprintf("session-%d", d.next)
		json.Unmarshal(body, &s.order)

		if s.order.Size < 1 || s.order.Pieces < 0 || s.order.Pieces > 10_000 || len(s.order.Name) > 255 {
			refuse(422, "validation_failed")

			return
		}
		d.sessions[token] = s
		tell(map[string]any{"token": token, "upload_url": d.host}, nil)

		return
	case strings.HasPrefix(what, "DELETE upload/session/"):
		delete(d.sessions, parts[5])
		tell(true, nil)

		return
	case strings.HasPrefix(what, "POST upload/session/"):
		s := d.sessions[parts[5]]

		if s == nil {
			refuse(400, "invalid_upload_token_error")

			return
		}

		if parts[6] == "chunk" {
			if atoi(query.Get("chunk_size")) != int64(len(body)) {
				refuse(400, "upload_error")

				return
			}
			s.pieces[int(atoi(query.Get("chunk_number")))] = body
			tell(map[string]any{"status": "ok"}, nil)

			return
		}
		whole := []byte{}

		for i := range s.order.Pieces {
			whole = append(whole, s.pieces[i+1]...)
		}

		if int64(len(whole)) != s.order.Size || len(s.pieces) != s.order.Pieces {
			refuse(400, "upload_not_terminated_error")

			return
		}
		delete(d.sessions, parts[5])
		tell(map[string]any{"file": d.add(s.order.Directory, d.free(s.order.Directory, s.order.Name), "file", whole, s.order.Modified)}, nil)

		return
	}
	file := d.files[number(4)]

	if file == nil || file.Status != "" {
		refuse(404, "object_not_found")

		return
	}
	var order struct{ Name, Conflict string }
	json.Unmarshal(body, &order)

	switch what := r.Method + " " + strings.Join(parts[5:], "/"); {
	case what == "GET files":
		all := []*fakeFile{}

		for _, id := range slices.Sorted(maps.Keys(d.files)) {
			if f := d.files[id]; f.in == file.ID && f.Status == "" {
				all = append(all, f)
			}
		}
		from := atoi(query.Get("cursor"))
		to := min(int(from)+d.page, len(all))
		tell(all[from:to], map[string]any{"cursor": strconv.Itoa(to), "has_more": to < len(all)})
	case what == "GET download":
		data, from := file.data, int64(0)

		if fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from); from >= int64(len(data)) && from > 0 {
			refuse(416, "range_not_satisfiable_error")

			return
		} else if from > 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(data)-1, len(data)))
			w.Header().Set("Content-Length", strconv.Itoa(len(data)-int(from)))
			w.WriteHeader(206)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		}

		cut := d.cut > 0
		d.cut = max(0, d.cut-1)
		d.mu.Unlock() // it lasts as long as someone reads
		defer d.mu.Lock()

		if cut {
			w.Write(data[from : from+(int64(len(data))-from)/2])
			panic(http.ErrAbortHandler)
		}
		w.Write(data[from:])
	case what == "GET sizes" || what == "GET count":
		size, files, folders := 0, 0, 0

		for _, f := range d.files {
			if strings.HasPrefix(d.path(f), d.path(file)+"/") {
				if size += len(f.data); f.Type == "dir" {
					folders++
				} else {
					files++
				}
			}
		}
		tell(map[string]any{"size": size, "files": files, "directories": folders, "count": files + folders}, nil)
	case what == "POST directory":
		if d.child(file.ID, order.Name) != nil {
			refuse(409, "conflict_error")

			return
		}
		tell(d.add(file.ID, order.Name, "dir", nil, 1_700_000_000), nil)
	case what == "POST rename":
		if d.child(file.in, order.Name) != nil {
			refuse(409, "conflict_error")

			return
		}
		file.Name = order.Name
		tell(true, nil)
	case what == "DELETE ":
		file.Status = "trashed"
		tell(map[string]any{"cancel_id": "x"}, nil)
	case strings.HasPrefix(what, "POST move/"):
		in := number(6)
		file.Name, file.in = d.free(in, file.Name), in
		tell(map[string]any{"cancel_id": "x"}, nil)
	case strings.HasPrefix(what, "POST copy/"):
		in := number(6)
		tell(d.add(in, d.free(in, file.Name), file.Type, file.data, file.Modified), nil)
	default:
		refuse(404, "unknown")
	}
}

func atoi(text string) int64 {
	n, _ := strconv.ParseInt(text, 10, 64)

	return n
}

// withCloud is a server whose phone gave it the drive.
func withCloud(t *testing.T) (*house, *fakeDrive) {
	t.Helper()
	d := newFakeDrive(t)
	d.put("Private/Photos/2025/beach.jpg", "sand")
	d.put("Private/Photos/2025/forest.jpg", "trees")
	d.put("Private/Photos/mountain.jpg", "snow")
	d.put("Private/notes.txt", "remember the milk")
	h := newHouse(t, "Attic", "")
	h.clouds.client = d.Client()

	if problem := h.tell(t, "cloudadd", map[string]any{"token": goodToken, "drive": 42, "name": "My kDrive"}, nil); problem != "" {
		t.Fatal(problem)
	}

	return h, d
}

const mine = "@/My kDrive"

func TestCloudIsAdded(t *testing.T) {
	d := newFakeDrive(t)
	h := newHouse(t, "Attic", "")
	h.clouds.client = d.Client()
	var found struct{ Drives []kSpace }

	if problem := h.tell(t, "cloudlook", map[string]any{"token": " " + goodToken + "\n"}, &found); problem != "" || len(found.Drives) != 1 || found.Drives[0].ID != 42 || found.Drives[0].Total != 1000 {
		t.Error(problem, found)
	}

	for _, wrong := range []string{"", "not this one", "é"} {
		if problem := h.tell(t, "cloudlook", map[string]any{"token": wrong}, nil); problem != errCloudToken.Error() {
			t.Error(wrong, problem)
		}
	}
	d.fail = func(r *http.Request) int { // a token for the files only does not say whose it is
		if r.URL.Path == "/1/accounts" {
			return 403
		}

		return 0
	}

	if problem := h.tell(t, "cloudlook", map[string]any{"token": goodToken}, &found); problem != "" || len(found.Drives) != 0 {
		t.Error(problem, found)
	}

	if problem := h.tell(t, "cloudadd", map[string]any{"token": goodToken, "drive": 41}, nil); problem != errCloudToken.Error() {
		t.Error(problem)
	}

	if problem := h.tell(t, "cloudadd", map[string]any{"token": goodToken, "drive": 42}, nil); problem != "" {
		t.Error(problem)
	}
	var list struct {
		Clouds []struct {
			ID, Name, Kind, Error, Token string
			Total, Used                  uint64
			Online                       bool
		}
	}
	h.tell(t, "clouds", nil, &list)

	if len(list.Clouds) != 1 || list.Clouds[0].Name != "Home-drive" || !list.Clouds[0].Online || list.Clouds[0].Total != 1000 || list.Clouds[0].Token != "" {
		t.Errorf("%+v", list)
	}
	status, all := h.do(t, "clouds", nil)

	if journal, _ := os.ReadFile(h.state + "/journal.log"); status != 200 || strings.Contains(all, goodToken) || strings.Contains(string(journal), goodToken) {
		t.Error("the token came out")
	}

	if info, _ := os.Stat(h.state + "/clouds.json"); info.Mode().Perm() != 0o600 {
		t.Error(info.Mode())
	}

	// The token was taken back at Infomaniak. The same drive then only gets another one.
	editJSON(h.state+"/clouds.json", func(all *[]Cloud) error { (*all)[0].Token = "old"; return nil })
	h.clouds.again(list.Clouds[0].ID)
	h.tell(t, "clouds", map[string]any{"lang": "fr"}, &list)

	if list.Clouds[0].Online || list.Clouds[0].Error != french[errCloudToken.Error()] {
		t.Errorf("%+v", list)
	}
	h.tell(t, "cloudadd", map[string]any{"token": goodToken, "drive": 42, "name": "Another name"}, nil)
	h.tell(t, "clouds", nil, &list)

	if len(list.Clouds) != 1 || list.Clouds[0].Name != "Home-drive" || !list.Clouds[0].Online {
		t.Errorf("%+v", list)
	}

	if problem := h.tell(t, "cloudremove", map[string]any{"cloud": list.Clouds[0].ID}, nil); problem != "" {
		t.Error(problem)
	}

	if kept, _ := os.ReadFile(h.state + "/clouds.json"); strings.Contains(string(kept), goodToken) {
		t.Error("the token stayed")
	}

	if got := h.names(t, "@/Home-drive", ""); got != "! unknown cloud" {
		t.Error(got)
	}
}

func TestCloudIsLookedAt(t *testing.T) {
	h, d := withCloud(t)
	d.put("Private/.hidden", "no")
	d.add(5, "bad/name", "file", nil, 0)

	for dir, want := range map[string]string{"": "Photos,notes.txt", "Photos": "2025,mountain.jpg", "Photos/2025": "beach.jpg,forest.jpg", "nowhere": "! not found",
		"notes.txt": "! unreadable folder", "../Photos": "! unknown folder", ".hidden": "! unknown folder"} {
		if got := h.names(t, mine, dir); got != want {
			t.Errorf("%q: %s", dir, got)
		}
	}
	var page Page
	h.tell(t, "browse", map[string]any{"root": mine, "sort": "size", "desc": true, "limit": 1, "offset": 1}, &page)

	if page.Total != 2 || len(page.Entries) != 1 || page.Entries[0].Name != "notes.txt" {
		t.Errorf("%+v", page)
	}
	h.tell(t, "search", map[string]any{"root": mine, "dir": "Photos", "query": "ORES"}, &page)

	if len(page.Entries) != 1 || page.Entries[0].Dir != "Photos/2025" || page.Entries[0].Name != "forest.jpg" || page.Entries[0].Size != 5 {
		t.Errorf("%+v", page)
	}
	var p Properties
	h.tell(t, "info", map[string]any{"root": mine, "items": []Item{{"", "Photos"}}}, &p)

	if !p.Folder || p.Size != 13 || p.Files != 3 || p.Folders != 1 || p.Modified.Unix() != 1_700_000_000 {
		t.Errorf("%+v", p)
	}
	h.tell(t, "info", map[string]any{"root": mine, "items": []Item{{"", "Photos"}, {"", "notes.txt"}}}, &p)

	if p.Size != 30 || p.Files != 4 || p.Folders != 2 {
		t.Errorf("%+v", p)
	}

	for op, want := range map[string]string{"probe": "a film in a cloud cannot be converted: copy it to your server first", "protect": "not possible with files that are elsewhere: copy them to your server first"} {
		if got := h.tell(t, op, map[string]any{"root": mine, "dir": "", "name": "notes.txt"}, nil); got != want {
			t.Error(op, got)
		}
	}
	// A drive for several people has more than one folder at its top.
	d.put("Common documents/plan.pdf", "plan")
	h.clouds.again(h.clouds.List()[0].ID)

	if got := h.names(t, mine, ""); got != "Common documents,Private" {
		t.Error(got)
	}
	h.tell(t, "search", map[string]any{"root": mine, "query": "beach"}, &page)

	if len(page.Entries) != 1 || page.Entries[0].Dir != "Private/Photos/2025" {
		t.Errorf("%+v", page)
	}
}

func TestCloudIsChanged(t *testing.T) {
	h, d := withCloud(t)
	ask := func(op string, more map[string]any) string {
		t.Helper()
		var out Outcome
		more["root"] = mine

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
		{"mkdir", "", map[string]any{"dir": "New/deep"}}, // it is there
		{"mkdir", "unknown folder", map[string]any{"dir": ".secret"}},
		{"rename", "", map[string]any{"name": "notes.txt", "to": "list.txt"}},
		{"rename", "this name already exists", map[string]any{"name": "list.txt", "to": "Photos"}},
		{"rename", "not found", map[string]any{"name": "notes.txt", "to": "x"}},
		{"move", "", map[string]any{"items": []Item{{"", "list.txt"}}, "toRoot": mine, "toDir": "New/deep"}},
		{"move", "Photos: a folder cannot go inside itself", map[string]any{"items": []Item{{"", "Photos"}}, "toRoot": mine, "toDir": "Photos/2025"}},
		{"copy", "", map[string]any{"items": []Item{{"Photos", "mountain.jpg"}, {"Photos/2025", "beach.jpg"}}, "toRoot": mine, "toDir": "New"}},
		{"trash", "gone.txt: not found", map[string]any{"items": []Item{{"Photos/2025", "beach.jpg"}, {"", "gone.txt"}}}},
	} {
		if got := ask(one.op, one.more); got != one.want {
			t.Errorf("%s %v: %s", one.op, one.more, got)
		}
	}

	if got, want := d.shown(), "Private/New/beach.jpg=sand Private/New/deep/er/ Private/New/deep/list.txt=remember the milk Private/New/mountain.jpg=snow"+
		" Private/Photos/2025/forest.jpg=trees Private/Photos/mountain.jpg=snow"; got != want {
		t.Error(got)
	}

	if got := h.names(t, mine, "New/deep"); got != "er,list.txt" {
		t.Error(got)
	}

	// Many at once do not read the same folder each time.
	for i := range 20 {
		d.put(fmt.Sprintf("Private/many/%d", i), "x")
	}
	items := make([]Item, 20)

	for i := range items {
		items[i] = Item{"many", strconv.Itoa(i)}
	}
	d.asked = nil

	if got := ask("trash", map[string]any{"items": items}); got != "" || len(d.asked) > 20+12+4 {
		t.Error(got, len(d.asked))
	}
	journal, _ := os.ReadFile(h.state + "/journal.log")

	if !strings.Contains(string(journal), "trash") || !strings.Contains(string(journal), "My kDrive/many/7") {
		t.Error(string(journal))
	}
}

func (h *house) read(t *testing.T, root, dir, name string, offset int64, version string) (string, Chunk, string) {
	t.Helper()
	_, answer := h.do(t, "read", map[string]any{"root": root, "dir": dir, "name": name, "offset": offset, "version": version})
	size := int(answer[2])<<8 | int(answer[3])
	var said struct {
		Error string
		Data  Chunk
	}
	json.Unmarshal([]byte(answer[4:4+size]), &said)

	return answer[4+size:], said.Data, said.Error
}

func TestCloudIsRead(t *testing.T) {
	h, d := withCloud(t)
	film := strings.Repeat("0123456789abcdef", 700_000) // three pieces
	d.put("Private/film.mkv", film)
	d.asked = nil
	got, version := "", ""

	for int64(len(got)) < int64(len(film)) {
		piece, chunk, problem := h.read(t, mine, "", "film.mkv", int64(len(got)), version)
		if problem != "" || piece == "" {
			t.Fatal(problem, len(got))
		}
		got, version = got+piece, chunk.Version
	}
	downloads := func() (n int) {
		d.mu.Lock()
		defer d.mu.Unlock()

		for _, one := range d.asked {
			if strings.HasSuffix(one, "/download") {
				n++
			}
		}

		return n
	}

	if got != film || downloads() != 1 {
		t.Error(len(got), downloads())
	}

	// From the middle, as when a film is moved forward.
	if piece, _, problem := h.read(t, mine, "", "film.mkv", 9_000_007, version); problem != "" || piece != film[9_000_007:] {
		t.Error(problem, len(piece))
	}
	d.cut = 1 // in the middle of the second piece

	for i, want := range []string{"", errCloudSilent.Error(), ""} {
		if _, _, problem := h.read(t, mine, "", "film.mkv", int64(min(i, 1)*maxChunk), version); problem != want {
			t.Error(i, problem)
		}
	}

	// Another file under the same name.
	d.mu.Lock()
	for _, f := range d.files {
		if f.Name == "film.mkv" {
			f.data, f.Size, f.Modified = []byte("shorter"), 7, 1_800_000_000
		}
	}
	d.mu.Unlock()

	if _, _, problem := h.read(t, mine, "", "film.mkv", 16, version); problem != "the file has changed" {
		t.Error(problem)
	}

	if piece, _, problem := h.read(t, mine, "", "film.mkv", 0, ""); problem != "" || piece != "shorter" {
		t.Error(problem, piece)
	}
}

func TestCopiesWithACloud(t *testing.T) {
	h, d := withCloud(t)
	long := strings.Repeat("0123456789", 7_000_000) // 70 MB, three pieces of an upload
	d.put("Private/Photos/2025/film.mkv", long)
	copied := func(from, dir, name, to, toDir string) Job {
		t.Helper()
		var out Outcome

		if problem := h.tell(t, "copy", map[string]any{"root": from, "items": []Item{{dir, name}}, "toRoot": to, "toDir": toDir}, &out); problem != "" || len(out.Jobs) != 1 {
			t.Fatal(problem, out)
		}

		return h.until(t, out.Jobs[0], func(j Job) bool { return j.State == Done || j.State == Failed })
	}
	d.cut = 2 // and it goes on by itself

	if done := copied(mine, "", "Photos", "Downloads", "from the cloud"); done.State != Done || done.Received != done.Size || done.Size != int64(len(long)+13) {
		t.Errorf("%+v", done)
	}
	here := h.dir + "/roots/Downloads/from the cloud/Photos"
	has(t, here, map[string]string{"2025/beach.jpg": "sand", "2025/film.mkv": long, "mountain.jpg": "snow"})

	if info, _ := os.Stat(here + "/2025/beach.jpg"); info.ModTime().Unix() != 1_700_000_000 {
		t.Error("another date")
	}

	// The other way, with a cloud that says no once in a while.
	files(t, h.dir+"/roots/Downloads", map[string]string{"gift/card.txt": "for you", "gift/empty": "", "gift/.hidden": "no", "gift/more/big.bin": long})
	d.host = d.URL
	tried := 0
	d.fail = func(r *http.Request) int {
		if tried++; tried%5 == 0 {
			return []int{503, 429}[tried/5%2]
		}

		return 0
	}
	before := time.Now()

	if done := copied("Downloads", "", "gift", mine, "In/deep"); done.State != Done || done.Received != done.Size || done.Size != int64(len(long)+7) {
		t.Errorf("%+v", done)
	}
	t.Log("sent in ", time.Since(before))
	d.fail = nil
	want := "Private/In/deep/gift/card.txt=for you Private/In/deep/gift/empty= Private/In/deep/gift/more/big.bin=70000000"

	if got := d.shown(); !strings.HasPrefix(got, want) {
		t.Error(got)
	}
	sent := d.child(d.child(d.child(d.child(d.child(5, "In").ID, "deep").ID, "gift").ID, "more").ID, "big.bin")
	was, _ := os.Stat(h.dir + "/roots/Downloads/gift/more/big.bin")

	if !bytes.Equal(sent.data, []byte(long)) || sent.Modified != was.ModTime().Unix() {
		t.Error("another file")
	}

	// Once more brings nothing new, and another file of the same name goes beside.
	files(t, h.dir+"/roots/Downloads", map[string]string{"gift/card.txt": "for me"})

	if done := copied("Downloads", "", "gift", mine, "In/deep"); done.State != Done || done.Received != done.Size {
		t.Errorf("%+v", done)
	}

	if got := d.shown(); !strings.HasPrefix(got, "Private/In/deep/gift/card.txt (2)=for me "+want) {
		t.Error(got)
	}

	if problem := h.tell(t, "copy", map[string]any{"root": mine, "items": []Item{{"", "Photos"}}, "toRoot": "@Somebody/x"}, nil); problem != "" {
		t.Error(problem) // told for each
	}
}

// A pause in the middle of a large file does not lose what was sent. An upload that the cloud forgot begins again.
func TestSendingGoesOn(t *testing.T) {
	h, d := withCloud(t)
	long := strings.Repeat("0123456789", 10_000_000)
	files(t, h.dir+"/roots/Downloads", map[string]string{"big.bin": long})
	pieces, refusing := 0, true
	d.fail = func(r *http.Request) int {
		if !strings.HasSuffix(r.URL.Path, "/chunk") {
			return 0
		}

		if pieces++; pieces > 2 && refusing {
			return 503
		}

		return 0
	}
	var out Outcome
	h.tell(t, "copy", map[string]any{"root": "Downloads", "items": []Item{{"", "big.bin"}}, "toRoot": mine}, &out)

	if failed := h.until(t, out.Jobs[0], is(Failed)); failed.Error != errCloudSilent.Error() {
		t.Error(failed.Error)
	}
	d.mu.Lock()
	refusing, pieces = false, 0
	d.mu.Unlock()
	h.Resume(out.Jobs[0])
	done := h.until(t, out.Jobs[0], is(Done))

	if d.mu.Lock(); pieces != 1 || done.Received != done.Size { // of three
		t.Error(pieces, done)
	}
	refusing, pieces = true, 0
	d.mu.Unlock()
	os.WriteFile(h.dir+"/roots/Downloads/other.bin", []byte(long[1:]), 0o644)
	h.tell(t, "copy", map[string]any{"root": "Downloads", "items": []Item{{"", "other.bin"}}, "toRoot": mine}, &out)
	h.until(t, out.Jobs[0], is(Failed))
	d.mu.Lock()
	refusing = false
	clear(d.sessions)
	d.mu.Unlock()
	h.Resume(out.Jobs[0])

	if done := h.until(t, out.Jobs[0], is(Done)); done.Received != done.Size {
		t.Errorf("%+v", done)
	}

	if got := d.shown(); !strings.Contains(got, "Private/big.bin=100000000") || !strings.Contains(got, "Private/other.bin=99999999") {
		t.Error(got)
	}
}

// The file is there, and only its last answer was lost: it does not go twice.
func TestLostAnswers(t *testing.T) {
	h, d := withCloud(t)
	files(t, h.dir+"/roots/Downloads", map[string]string{"big.bin": strings.Repeat("x", smallFile+1), "small.bin": "x"})

	for name, end := range map[string]string{"big.bin": "/finish", "small.bin": "/upload"} {
		d.mu.Lock()
		d.lose = end
		d.mu.Unlock()
		var out Outcome
		h.tell(t, "copy", map[string]any{"root": "Downloads", "items": []Item{{"", name}}, "toRoot": mine}, &out)

		if done := h.until(t, out.Jobs[0], is(Done)); done.Received != done.Size || done.Name != name {
			t.Errorf("%+v", done)
		}
	}

	if got := d.shown(); strings.Contains(got, "(2)") || !strings.Contains(got, "Private/big.bin=") || !strings.Contains(got, "Private/small.bin=x") {
		t.Error(got)
	}
}

// What the browser finds goes to the cloud, through a folder that nobody sees and that is empty afterwards.
// The cloud keeps an upload for hours: a copy that stops leaves none open.
func TestNoUploadStaysOpen(t *testing.T) {
	h, d := withCloud(t)
	copied := func(folder string, names ...string) string {
		t.Helper()

		for _, name := range names {
			file := h.dir + "/roots/Downloads/" + folder + "/" + name
			os.MkdirAll(filepath.Dir(file), 0o755)
			os.WriteFile(file, nil, 0o644)
			os.Truncate(file, smallFile+10)
		}
		var out Outcome
		h.tell(t, "copy", map[string]any{"root": "Downloads", "items": []Item{{"", folder}}, "toRoot": mine}, &out)

		return out.Jobs[0]
	}
	ended := func(j Job) bool { return j.State == Done || j.State == Failed }
	open := func() int {
		d.mu.Lock()
		defer d.mu.Unlock()

		return len(d.sessions)
	}
	d.most = 1

	if job := h.until(t, copied("four", "a.bin", "b.bin"), ended); job.State != Failed || !strings.HasPrefix(job.Error, "the cloud refuses") || open() != 0 {
		t.Errorf("%+v, %d left open", job, open())
	}
	d.most = 0
	h.backoff = time.Hour // the pieces are refused, and wait
	var pieces atomic.Int32
	d.fail = func(r *http.Request) int {
		if strings.HasSuffix(r.URL.Path, "/chunk") {
			pieces.Add(1)

			return 503
		}

		return 0
	}
	id := copied("five", "a.bin")

	for tries := 0; pieces.Load() == 0 && tries < 5000; tries++ {
		time.Sleep(time.Millisecond)
	}

	if err := h.Remove(id); err != nil {
		t.Fatal(err)
	}

	for tries := 0; open() != 0 && tries < 10_000; tries++ {
		time.Sleep(time.Millisecond)
	}

	if open() != 0 {
		t.Error("a copy that was removed leaves its upload open")
	}
}

func TestDownloadsForACloud(t *testing.T) {
	h, d := withCloud(t)
	site := newSite(t)
	site.cut = 1
	os.MkdirAll(h.dir+"/roots/Other", 0o755)
	hidden := func() (all []string) {
		for _, place := range []string{"Downloads", "Other"} {
			found, _ := filepath.Glob(h.dir + "/roots/" + place + "/.*")
			all = append(all, found...)
		}

		return all
	}
	var job Job

	if problem := h.tell(t, "add", map[string]any{"root": mine, "dir": "From the web/2026", "url": site.URL + "/file", "name": "film.mkv", "headers": map[string]string{"Cookie": "session=secret"}}, &job); problem != "" {
		t.Fatal(problem)
	}

	if done := h.until(t, job.ID, is(Done)); done.Root != mine || done.Dir != "From the web/2026" || done.Name != "film.mkv" || done.Received != int64(len(content)) || done.Sending {
		t.Errorf("%+v", done)
	}
	made := d.child(d.child(d.child(5, "From the web").ID, "2026").ID, "film.mkv")

	if made == nil || !bytes.Equal(made.data, content) || h.files() != "" || len(hidden()) != 0 {
		t.Error("not there, or something is left here: ", h.files(), hidden())
	}

	// The cloud refuses for a while: the file waits here, and is not downloaded twice.
	d.mu.Lock()
	d.fail = func(r *http.Request) int {
		if strings.HasSuffix(r.URL.Path, "/upload") {
			return 503
		}

		return 0
	}
	d.mu.Unlock()
	h.tell(t, "addall", map[string]any{"root": mine, "orders": []Order{{URL: site.URL + "/file", Name: "two.mkv"}}}, nil)
	waiting := h.Jobs(false)[0]

	if failed := h.until(t, waiting.ID, is(Failed)); failed.Error != errCloudSilent.Error() || len(hidden()) != 1 {
		t.Error(failed.Error, hidden())
	}
	count := func() int {
		site.mu.Lock()
		defer site.mu.Unlock()

		return len(site.requests)
	}
	asked := count()
	d.mu.Lock()
	d.fail = nil
	d.mu.Unlock()
	h.Resume(waiting.ID)
	h.until(t, waiting.ID, is(Done))

	if count() != asked || d.child(5, "two.mkv") == nil || len(hidden()) != 0 {
		t.Error(count(), asked, hidden())
	}

	// Given up on the way, nothing stays.
	d.mu.Lock()
	d.fail = func(*http.Request) int { return 503 }
	d.mu.Unlock()
	h.tell(t, "add", map[string]any{"root": mine, "url": site.URL + "/file", "name": "three.mkv"}, &job)
	h.until(t, job.ID, is(Failed))
	h.Remove(job.ID)

	if len(hidden()) != 0 {
		t.Error(hidden())
	}

	if problem := h.tell(t, "add", map[string]any{"root": "@/nothing", "url": site.URL + "/file"}, nil); problem != "unknown cloud" {
		t.Error(problem)
	}

	if problem := h.tell(t, "add", map[string]any{"root": "@Somebody/x", "url": site.URL + "/file"}, nil); problem != "unknown folder" {
		t.Error(problem)
	}
	d.fail = nil
	names := []string{}
	h.tell(t, "folders", map[string]any{"root": mine}, &names)

	if strings.Join(names, ",") != "From the web,Photos" {
		t.Error(names)
	}
}

// The token only goes to Infomaniak, whatever it answers.
func TestTokenStaysWithTheCloud(t *testing.T) {
	h, d := withCloud(t)
	heard := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { heard = true }))
	defer other.Close()
	files(t, h.dir+"/roots/Downloads", map[string]string{"big.bin": strings.Repeat("x", smallFile+1)})

	for _, host := range []string{other.URL, "http://upload.infomaniak.com", "https://infomaniak.com.example.org", "https://evilinfomaniak.com"} {
		d.host = host
		var out Outcome
		h.tell(t, "copy", map[string]any{"root": "Downloads", "items": []Item{{"", "big.bin"}}, "toRoot": mine}, &out)

		if failed := h.until(t, out.Jobs[0], is(Failed)); heard || !strings.HasPrefix(failed.Error, "the cloud refuses: ") {
			t.Error(host, failed.Error)
		}
	}
}

// What a phone sends goes on in pieces, whatever is cut.
func TestAPhoneSendsToACloud(t *testing.T) {
	h, d := withCloud(t)
	long := strings.Repeat("0123456789", 1_000_000)
	send := func(id, name, data string, offset int64, piece string) (Received, string) {
		t.Helper()
		status, answer := h.send(t, h.request(newID(), "write", time.Now(), map[string]any{"root": mine, "dir": "Phone", "name": name, "upload": id,
			"size": len(data), "modified": 1_700_000_123_456, "offset": offset}, []byte(piece)...))
		if status != 200 {
			t.Fatal(status)
		}
		var said struct {
			Error string
			Data  Received
		}
		json.Unmarshal([]byte(answer), &said)

		return said.Data, said.Error
	}

	for name, data := range map[string]string{"empty": "", "small.txt": "a few words", "large.bin": long, "exact.bin": long[:2*maxChunk]} {
		id := newID()
		at, failed := int64(0), false

		for {
			if name == "large.bin" && at == maxChunk && !failed {
				failed = true
				d.fail = func(*http.Request) int { return 503 }

				if _, problem := send(id, name, data, at, data[at:min(int64(len(data)), at+maxChunk)]); problem != errCloudSilent.Error() {
					t.Error(problem)
				}
				d.fail = nil
			}

			if where, _ := send(id, name, data, -1, ""); where.Received != at {
				t.Fatal(name, where, at)
			}
			got, problem := send(id, name, data, at, data[at:min(int64(len(data)), at+maxChunk)])
			if problem != "" {
				t.Fatal(name, problem)
			}

			if got.Name != "" {
				if again, _ := send(id, name, data, at, ""); again.Name != name { // the answer was lost
					t.Error(again)
				}

				break
			}

			if got.Received <= at {
				t.Fatal(name, got, at)
			}
			at = got.Received
		}
		folder := d.child(5, "Phone")

		if made := d.child(folder.ID, name); made == nil || string(made.data) != data || made.Modified != 1_700_000_123 {
			t.Errorf("%s: %v", name, made != nil)
		}
	}

	if got := h.names(t, mine, "Phone"); got != "empty,exact.bin,large.bin,small.txt" {
		t.Error(got)
	}
}
