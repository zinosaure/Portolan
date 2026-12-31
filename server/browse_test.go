package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// newDisk has a writable place, a read-only one, and a secret next to them.
func newDisk(t *testing.T) (*Folders, string) {
	dir := t.TempDir()

	for _, d := range []string{"/rw/Films/Été", "/rw/Films/.portolan-trash", "/ro/Photos/2026", "/ro/Films", "/secret"} {
		os.MkdirAll(dir+d, 0o755)
	}

	for name, size := range map[string]int{
		"/rw/Films/b.mkv": 10, "/rw/Films/A.mkv": 30, "/rw/Films/Été/plage.mkv": 20, "/rw/Films/.hidden": 1,
		"/rw/Films/.portolan-trash/plage.mkv": 1, "/rw/Films/c.zip.0123456789ab.part": 5,
		"/ro/Photos/2026/chat.jpg": 7, "/ro/Films/shadowed": 1, "/secret/key": 3,
	} {
		os.WriteFile(dir+name, bytes.Repeat([]byte("x"), size), 0o644)
	}
	os.Symlink(dir+"/secret", dir+"/rw/Films/out")
	os.Symlink(dir+"/secret/key", dir+"/rw/Films/key")
	os.Symlink("Été", dir+"/rw/Films/inside")
	syscall.Mkfifo(dir+"/rw/Films/pipe", 0o644)

	return &Folders{base: dir + "/rw", readOnly: dir + "/ro"}, dir
}

func names(p Page) string {
	var all []string

	for _, e := range p.Entries {
		all = append(all, strings.TrimPrefix(e.Dir+"/"+e.Name, "/"))
	}

	return strings.Join(all, " ")
}

func TestPlaces(t *testing.T) {
	f, _ := newDisk(t)
	places, err := f.Places()
	if err != nil || len(places) != 2 || places[0].Name != "Films" || places[0].ReadOnly || !places[1].ReadOnly {
		t.Fatalf("%+v %v", places, err)
	}
	f.readOnly = "/does/not/exist"
	if places, err := f.Places(); err != nil || len(places) != 1 {
		t.Fatal(places, err)
	}
}

func TestBrowse(t *testing.T) {
	f, dir := newDisk(t)
	os.Chtimes(dir+"/rw/Films/A.mkv", time.Time{}, time.Now().Add(-time.Hour))

	for _, c := range []struct {
		view View
		want string
	}{
		{View{}, "Été inside A.mkv b.mkv c.zip.0123456789ab.part"},
		{View{Desc: true}, "inside Été c.zip.0123456789ab.part b.mkv A.mkv"},
		{View{Sort: "size"}, "Été inside c.zip.0123456789ab.part b.mkv A.mkv"},
		{View{Offset: 1, Limit: 2}, "inside A.mkv"},
		{View{Offset: 99}, ""},
		{View{Offset: -5, Limit: 1}, "Été"},
	} {
		page, err := f.Browse(Folder{"Films", ""}, c.view)
		if err != nil || names(page) != c.want || page.Total != 5 {
			t.Errorf("%+v: %q, %d, %v", c.view, names(page), page.Total, err)
		}
	}
	page, _ := f.Browse(Folder{"Films", ""}, View{Sort: "date"})
	if page.Entries[2].Name != "A.mkv" || page.Entries[2].Size != 30 {
		t.Errorf("%+v", page.Entries)
	}

	for _, e := range page.Entries {
		if e.Partial != strings.HasSuffix(e.Name, ".part") {
			t.Errorf("%+v", e)
		}
	}

	if page, err := f.Browse(Folder{"Photos", "2026"}, View{}); err != nil || names(page) != "chat.jpg" {
		t.Error(names(page), err)
	}
}

// Pages put together give every file once, even with thousands sharing a size.
func TestPages(t *testing.T) {
	f, dir := newDisk(t)
	os.Mkdir(dir+"/rw/Films/many", 0o755)

	for i := range 1200 {
		os.WriteFile(fmt.Sprintf("%s/rw/Films/many/%d", dir, i), nil, 0o644)
	}
	seen := map[string]bool{}

	for from := int64(0); ; {
		page, err := f.Browse(Folder{"Films", "many"}, View{Sort: "size", Offset: from})
		if err != nil {
			t.Fatal(err)
		}

		if len(page.Entries) == 0 {
			break
		}

		for _, e := range page.Entries {
			seen[e.Name] = true
		}
		from += int64(len(page.Entries))
	}

	if len(seen) != 1200 {
		t.Fatal(len(seen))
	}
}

func TestSearch(t *testing.T) {
	f, _ := newDisk(t)

	for query, want := range map[string]string{
		"PLAGE": "Été/plage.mkv", "ete": "Été", "été": "Été", "mkv": "A.mkv b.mkv Été/plage.mkv", "key": "", "zzz": "",
	} {
		if page, err := f.Search(Folder{"Films", ""}, View{Query: query}); err != nil || names(page) != want {
			t.Errorf("%s: %q %v", query, names(page), err)
		}
	}

	if _, err := f.Search(Folder{"Films", ""}, View{Query: " "}); err == nil {
		t.Error("an empty search lists everything")
	}

	if _, err := f.Search(Folder{"Films", "../../secret"}, View{Query: "key"}); err == nil {
		t.Error("searched outside")
	}
}

func TestReadStaysInside(t *testing.T) {
	f, _ := newDisk(t)

	for _, at := range [][3]string{
		{"Films", "", "key"}, {"Films", "out", "key"}, {"Films", "", "../../secret/key"}, {"Films", "../../secret", "key"},
		{"..", "secret", "key"}, {"", "", "key"}, {"Films", "", "pipe"}, {"Films", "", "Été"}, {"Films", "", ""}, {"Films", "", "nope"},
	} {
		if chunk, err := f.Read(Folder{at[0], at[1]}, at[2], View{}); err == nil {
			t.Errorf("read %v: %q", at, chunk.data)
		}
	}

	for _, dir := range []string{"out", "..", "../../secret"} {
		if _, err := f.Browse(Folder{"Films", dir}, View{}); err == nil {
			t.Errorf("browsed %s", dir)
		}
	}
}

func TestReadOnlyIsNotADestination(t *testing.T) {
	f, dir := newDisk(t)
	if err := f.Make(Folder{"Photos", "new"}); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Error(err)
	}
	b := newBench(t, t.TempDir(), anywhere)
	b.folders = f
	if _, err := b.Add(b.folders, Order{URL: "http://example.com/a"}, Folder{"Photos", ""}, 0); err == nil {
		t.Error("a download may go there")
	}

	if entries, _ := os.ReadDir(dir + "/ro/Photos"); len(entries) != 1 {
		t.Error("something was written")
	}

	if roots, _ := f.Roots(); len(roots) != 1 {
		t.Error("offered for downloads")
	}
}

func openChunk(t *testing.T, plain string) (Chunk, string) {
	t.Helper()
	size := binary.BigEndian.Uint32([]byte(plain[:4]))
	var answer struct {
		Error string
		Data  Chunk
	}
	if err := json.Unmarshal([]byte(plain[4:4+size]), &answer); err != nil {
		t.Fatal(err)
	}
	answer.Data.data = []byte(plain[4+size:])

	return answer.Data, answer.Error
}

func TestReadThroughTheAPI(t *testing.T) {
	f, dir := newDisk(t)
	file := bytes.Repeat([]byte("0123456789abcdef"), 600<<10) // 9.4 MiB
	os.WriteFile(dir+"/ro/Photos/film.mkv", file, 0o644)
	p := newPhone(t, f)
	read := func(name string, more map[string]any) (Chunk, string) {
		request := map[string]any{"root": "Photos", "name": name}

		for k, v := range more {
			request[k] = v
		}
		_, got := p.do(t, "read", request)

		return openChunk(t, got)
	}

	var got []byte
	version := ""

	for int64(len(got)) < int64(len(file)) {
		chunk, failure := read("film.mkv", map[string]any{"offset": len(got), "version": version})
		if failure != "" || chunk.Size != int64(len(file)) || len(chunk.data) > maxChunk || len(chunk.data) == 0 {
			t.Fatalf("%s %d %d", failure, chunk.Size, len(chunk.data))
		}
		version = chunk.Version
		got = append(got, chunk.data...)
	}

	if !bytes.Equal(got, file) {
		t.Fatal("not the same file")
	}

	if chunk, _ := read("film.mkv", map[string]any{"offset": 16, "limit": 4}); string(chunk.data) != "0123" {
		t.Fatalf("%q", chunk.data)
	}

	if chunk, failure := read("film.mkv", map[string]any{"offset": len(file)}); failure != "" || len(chunk.data) != 0 {
		t.Fatal(failure, len(chunk.data))
	}

	for _, offset := range []int{-1, len(file) + 1} {
		if _, failure := read("film.mkv", map[string]any{"offset": offset}); failure == "" {
			t.Errorf("read at %d", offset)
		}
	}
	os.WriteFile(dir+"/ro/Photos/film.mkv", file[:len(file)-1], 0o644)

	if _, failure := read("film.mkv", map[string]any{"offset": 16, "version": version}); !strings.Contains(failure, "changed") {
		t.Fatalf("mixed two versions: %q", failure)
	}

	if _, err := unseal(p.key, seal(p.key, []byte("piece"), "answer|first"), "answer|second"); err == nil {
		t.Fatal("a piece can answer another request")
	}
}
