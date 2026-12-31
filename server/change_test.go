package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// tree lists files with their content, folders ending with "/".
func tree(t *testing.T, dir string) string {
	t.Helper()
	var all []string
	filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		short := strings.TrimPrefix(strings.TrimPrefix(name, dir), "/")

		switch {
		case short == "":
		case e.IsDir():
			all = append(all, short+"/")
		case e.Type()&fs.ModeSymlink != 0:
			link, _ := os.Readlink(name)
			all = append(all, short+"@"+link)
		default:
			data, _ := os.ReadFile(name)
			if len(data) > 12 {
				data = fmt.Appendf(nil, "%d bytes", len(data))
			}
			all = append(all, short+"="+string(data))
		}

		return nil
	})

	return strings.Join(all, " ")
}

func files(t *testing.T, dir string, content map[string]string) {
	t.Helper()

	for name, data := range content {
		os.MkdirAll(filepath.Dir(dir+"/"+name), 0o755)
		if err := os.WriteFile(dir+"/"+name, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func expect(t *testing.T, dir, want string) {
	t.Helper()

	if got := tree(t, dir); got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
}

func TestRename(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/a.txt": "a", "A/b.txt": "b", "A/d/x": "x", "A/e/y": "y"})
	os.Mkdir(dir+"/A/empty", 0o755)
	f := &Folders{base: dir}

	for _, c := range []struct{ from, to, failure string }{
		{"a.txt", "b.txt", "already exists"}, {"d", "e", "already exists"}, {"d", "empty", "already exists"},
		{"a.txt", "empty", "already exists"}, {"nope", "z", "not found"},
		{"../A/a.txt", "z", "invalid"}, {".portolan-trash", "z", "invalid"}, {"", "z", "invalid"},
	} {
		if _, err := f.Rename("A", Item{"", c.from}, c.to); err == nil || !strings.Contains(err.Error(), c.failure) {
			t.Errorf("%s -> %s: %v", c.from, c.to, err)
		}
	}

	if _, err := f.Rename("A", Item{"..", "a.txt"}, "z"); err == nil {
		t.Error("outside")
	}

	if name, err := f.Rename("A", Item{"", "a.txt"}, "../c.txt"); err != nil || name != "c.txt" {
		t.Error(name, err)
	}

	if _, err := f.Rename("A", Item{"", "d"}, "Été"); err != nil {
		t.Error(err)
	}
	expect(t, dir, "A/ A/b.txt=b A/c.txt=a A/e/ A/e/y=y A/empty/ A/Été/ A/Été/x=x")
}

func TestMoveInside(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/f.txt": "new", "A/to/f.txt": "old", "A/d.v2/x": "x", "A/to/d.v2/y": "y"})
	f := &Folders{base: dir}

	for _, name := range []string{"f.txt", "d.v2"} {
		if err := f.Move("A", Item{"", name}, Folder{"A", "to"}); err != nil {
			t.Error(err)
		}
	}
	if err := f.Move("A", Item{"", "to"}, Folder{"A", "to/d.v2"}); err == nil {
		t.Error("a folder went into itself")
	}
	if err := f.Move("A", Item{"to", "f.txt"}, Folder{"A", "to"}); err != nil {
		t.Error(err) // already there
	}
	if err := f.Move("A", Item{"to", "f.txt"}, Folder{"A", ".portolan-trash"}); err == nil {
		t.Error("moved into the trash behind its back")
	}
	expect(t, dir, "A/ A/to/ A/to/d.v2/ A/to/d.v2/y=y A/to/d.v2 (2)/ A/to/d.v2 (2)/x=x A/to/f (2).txt=new A/to/f.txt=old")
}

func TestTrash(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/d/a": "aa", "A/d/b/c": "cc", "A/f": "1"})
	f := &Folders{base: dir}

	for _, i := range []Item{{"", "d"}, {"", "f"}} {
		if err := f.Trash("A", i); err != nil {
			t.Fatal(err)
		}
	}

	if page, _ := f.Browse(Folder{"A", ""}, View{}); page.Total != 0 {
		t.Fatal(names(page))
	}
	all, err := f.Trashed("A")
	if err != nil || len(all) != 2 || all[1].Name != "d" || all[1].Size != 4 || !all[1].Folder {
		t.Fatalf("%+v %v", all, err)
	}
	files(t, dir, map[string]string{"A/f": "2"}) // the name was taken meanwhile
	if err := f.Restore(all[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := f.Restore(all[0].ID); err == nil {
		t.Fatal("restored twice")
	}

	for _, id := range []string{"", "..", "../f", "0123456789ab", "*"} {
		if f.Purge(id) == nil {
			t.Errorf("purged %q", id)
		}
	}
	if err := f.Purge(all[1].ID); err != nil {
		t.Fatal(err)
	}
	expect(t, dir, "A/ A/.portolan-trash/ A/f=2 A/f (2)=1")

	// Old enough to go by itself, next to one that is not.
	f.Trash("A", Item{"", "f"})
	f.Trash("A", Item{"", "f (2)"})
	all, _ = f.Trashed("A")
	all[1].At = time.Now().Add(-31 * 24 * time.Hour)
	note, _ := json.Marshal(all[1])
	os.WriteFile(dir+"/A/.portolan-trash/"+all[1].ID+".json", note, 0o600)
	f.PurgeOld(30*24*time.Hour, func(string) bool { return false })

	if left, _ := f.Trashed("A"); len(left) != 1 || left[0].ID != all[0].ID {
		t.Fatalf("%+v", left)
	}
}

func TestPurgeLeavesLinkedFilesAlone(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/d/a": "a", "A/precious/p": "p", "outside/o": "o"})
	os.Symlink("../precious", dir+"/A/d/inside")
	os.Symlink(dir+"/outside", dir+"/A/d/outside")
	f := &Folders{base: dir}
	f.Trash("A", Item{"", "d"})
	all, _ := f.Trashed("A")
	if err := f.Purge(all[0].ID); err != nil {
		t.Fatal(err)
	}
	expect(t, dir, "A/ A/.portolan-trash/ A/precious/ A/precious/p=p outside/ outside/o=o")
}

func TestUpload(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/photo.jpg": "old"})
	f := &Folders{base: dir}
	u := &Uploads{finished: map[string]string{}}
	at, c := Folder{"A", ""}, Change{Upload: "0123456789ab", Size: 10, Modified: 1700000000000}
	step := func(offset int64, piece string, want int64) Received {
		t.Helper()
		got, err := u.Write(f, at, "photo.jpg", offset, c, []byte(piece))
		if err != nil || got.Received != want {
			t.Fatalf("%+v %v", got, err)
		}

		return got
	}
	step(-1, "", 0)
	step(0, "01234", 5)
	step(0, "01234", 5) // the answer was lost, the phone repeats
	step(7, "789", 5)   // a hole
	step(5, "56789too long", 5)
	u = &Uploads{finished: map[string]string{}} // the server restarted
	step(-1, "", 5)

	if got := step(5, "56789", 10); got.Name != "photo (2).jpg" {
		t.Fatal(got)
	}

	if got := step(5, "56789", 10); got.Name != "photo (2).jpg" { // the last answer was lost
		t.Fatal(got)
	}
	expect(t, dir, "A/ A/photo (2).jpg=0123456789 A/photo.jpg=old")

	if info, _ := os.Stat(dir + "/A/photo (2).jpg"); info.ModTime().UnixMilli() != 1700000000000 {
		t.Error(info.ModTime())
	}

	for _, id := range []string{"", "../../../etc", "0123456789AB"} {
		if _, err := u.Write(f, at, "x", 0, Change{Upload: id, Size: 1}, []byte("x")); err == nil {
			t.Errorf("accepted %q", id)
		}
	}
	f.reserve = 1 << 62

	if _, err := u.Write(f, at, "x", 0, Change{Upload: "ffffffffffff", Size: 1}, []byte("x")); err == nil {
		t.Error("filled the disk")
	}

	if got, err := u.Write(f, at, "../../x", -1, Change{Upload: "ffffffffffff"}, nil); err != nil || got.Received != 0 {
		t.Error(got, err)
	}
}

// Transfers

func transferBench(t *testing.T, dir string) *bench {
	b := newBench(t, dir, anywhere)

	for _, d := range []string{"/roots/A", "/roots/B", "/ro/R"} {
		os.MkdirAll(dir+d, 0o755)
	}

	return b
}

func (b *bench) start(t *testing.T, from string, item Item, to Folder, kind string) string {
	t.Helper()
	job, err := b.Transfer(b.folders, from, item, to, kind)
	if err != nil {
		t.Fatal(err)
	}

	return job.ID
}

func TestTransfers(t *testing.T) {
	b := transferBench(t, t.TempDir())
	big := strings.Repeat("0123456789", 300_000)
	files(t, b.dir, map[string]string{"roots/A/d/one": "1", "roots/A/d/sub/two": big, "roots/A/d/.hidden": "h", "roots/A/f": "f",
		"roots/B/f": "other", "ro/R/r": "r"})
	os.Symlink("one", b.dir+"/roots/A/d/link")
	os.Mkdir(b.dir+"/roots/A/d/empty", 0o755)
	when := time.Unix(1700000000, 0)
	os.Chtimes(b.dir+"/roots/A/d/one", when, when)
	os.Chtimes(b.dir+"/roots/A/d", when, when)

	b.until(t, b.start(t, "A", Item{"", "d"}, Folder{"B", "in"}, copying), is(Done))
	b.until(t, b.start(t, "A", Item{"", "d"}, Folder{"B", ""}, moving), is(Done))
	b.until(t, b.start(t, "A", Item{"", "f"}, Folder{"B", ""}, moving), is(Done))
	b.until(t, b.start(t, "R", Item{"", "r"}, Folder{"B", ""}, copying), is(Done))
	expect(t, b.dir+"/roots/A", "")
	d := "d/ X/.hidden=h X/empty/ X/link@one X/one=1 X/sub/ X/sub/two=3000000 bytes"
	expect(t, b.dir+"/roots/B", strings.ReplaceAll(d, "X", "d")+" f=other f (2)=f in/ in/"+strings.ReplaceAll(d, "X", "in/d")+" r=r")

	for _, name := range []string{"/roots/B/d/one", "/roots/B/d", "/roots/B/in/d"} {
		if info, _ := os.Stat(b.dir + name); !info.ModTime().Equal(when) {
			t.Errorf("%s: %v", name, info.ModTime())
		}
	}

	if _, err := b.Transfer(b.folders, "R", Item{"", "r"}, Folder{"B", ""}, moving); err == nil {
		t.Error("moved out of a read-only place")
	}

	if _, err := b.Transfer(b.folders, "B", Item{"", "r"}, Folder{"R", ""}, copying); err == nil {
		t.Error("copied into a read-only place")
	}

	if _, err := b.Transfer(b.folders, "B", Item{"", "in"}, Folder{"B", "in/d"}, copying); err == nil {
		t.Error("copied into itself")
	}

	if _, err := b.Transfer(b.folders, "B", Item{"", "nope"}, Folder{"A", ""}, copying); err == nil {
		t.Error("copied nothing")
	}
}

// Whenever the server stops, every file is whole in one place or the other, and the move ends well.
func TestMoveSurvivesStops(t *testing.T) {
	dir := t.TempDir()
	b := transferBench(t, dir)
	content := map[string]string{}

	for i := range 40 {
		content[fmt.Sprintf("d/%02d", i)] = strings.Repeat(fmt.Sprintf("%02d", i), 400_000)
	}
	files(t, dir+"/roots/A", content)
	id := b.start(t, "A", Item{"", "d"}, Folder{"B", ""}, moving)
	stops := 0

	for ; ; stops++ {
		time.Sleep(time.Duration(5+stops*3) * time.Millisecond)
		b.stop()

		for name, want := range content {
			whole := func(place string) bool {
				got, err := os.ReadFile(dir + "/roots/" + place + "/" + name)

				return err == nil && string(got) == want
			}

			if !whole("A") && !whole("B") {
				t.Fatalf("%s is lost after %d stops", name, stops+1)
			}
		}
		b = transferBench(t, dir)
		if b.Jobs(false)[0].State == Done || stops > 200 {
			break
		}
	}
	b.until(t, id, is(Done))
	t.Logf("%d stops", stops)

	if left := tree(t, dir+"/roots/A"); left != "" {
		t.Fatal("left behind: " + left)
	}

	for name, want := range content {
		if got, err := os.ReadFile(dir + "/roots/B/" + name); err != nil || string(got) != want {
			t.Fatal(name, err)
		}
	}

	if entries, _ := os.ReadDir(dir + "/roots/B"); len(entries) != 1 {
		t.Fatal(tree(t, dir+"/roots/B"))
	}
}

func TestMoveKeepsWhatChanged(t *testing.T) {
	dir, f := t.TempDir(), &Folders{}
	files(t, dir, map[string]string{"A/d/same": "s", "A/d/changed": "after", "A/d/added": "new", "B/d/same": "s", "B/d/changed": "before"})
	a, _ := os.OpenRoot(dir + "/A")
	b, _ := os.OpenRoot(dir + "/B")
	if err := f.removeCopied(context.Background(), a, "d", b, "d", false, nil); err == nil {
		t.Fatal("nothing said")
	}
	expect(t, dir+"/A", "d/ d/added=new d/changed=after")
}

// What was just compared is not read again before it goes, unless anything happened to it, even with its old date put back.
func TestMoveTrustsWhatItHasJustCompared(t *testing.T) {
	dir, ctx, f := t.TempDir(), context.Background(), &Folders{}
	files(t, dir, map[string]string{"A/d/kept": "one", "A/d/quiet": "two", "A/d/touched": "three", "B/d/kept": "one", "B/d/quiet": "two", "B/d/touched": "three"})
	a, _ := os.OpenRoot(dir + "/A")
	b, _ := os.OpenRoot(dir + "/B")
	nodes, total, err := f.listTree(a, "d", nothing, false)
	if err != nil {
		t.Fatal(err)
	}
	r := &record{}
	checked := map[string]footprints{}
	err = compare(ctx, a, "d", b, "d", nodes, checked, r.checks)

	if err != nil || total != 11 || len(checked) != 3 || r.checking.Load() != 99 {
		t.Fatal(err, len(checked), r.checking.Load())
	}
	was, _ := a.Stat("d/quiet")
	time.Sleep(20 * time.Millisecond)
	files(t, dir, map[string]string{"A/d/quiet": "TWO"})
	a.Chtimes("d/quiet", was.ModTime(), was.ModTime())
	files(t, dir, map[string]string{"B/d/touched": "THREE"})

	if err := f.removeCopied(ctx, a, "d", b, "d", false, checked); err == nil {
		t.Error("nothing said")
	}
	expect(t, dir+"/A", "d/ d/quiet=TWO d/touched=three")
}

func TestADifferentCopyIsNotTrusted(t *testing.T) {
	b := transferBench(t, t.TempDir())
	files(t, b.dir, map[string]string{"roots/A/f": "good"})
	// What a power cut can leave: the right size, the wrong bytes.
	b.mu.Lock()
	r := &record{Job: Job{ID: "0123456789ab", Kind: moving, Name: "f", Folder: Folder{"B", "."}, State: Queued}, From: "A", Source: "f",
		Part: "f.0123456789ab.part"}
	files(t, b.dir, map[string]string{"roots/B/f.0123456789ab.part": "\x00\x00\x00\x00"})
	b.jobs = append(b.jobs, r)
	b.schedule()
	b.mu.Unlock()

	if job := b.until(t, r.ID, is(Failed)); !strings.Contains(job.Error, "differs") {
		t.Fatal(job.Error)
	}
	expect(t, b.dir+"/roots/A", "f=good")
	b.Resume(r.ID)
	b.until(t, r.ID, is(Done))
	expect(t, b.dir+"/roots/A", "")
	expect(t, b.dir+"/roots/B", "f=good")
}

func TestAbandonedCopyLeavesNothing(t *testing.T) {
	b := transferBench(t, t.TempDir())
	content := map[string]string{}

	for i := range 200 {
		content[fmt.Sprintf("d/%d", i)] = strings.Repeat("x", 200_000)
	}
	files(t, b.dir+"/roots/A", content)
	id := b.start(t, "A", Item{"", "d"}, Folder{"B", ""}, copying)
	b.until(t, id, func(j Job) bool { return j.Received > 0 })
	b.Remove(id)
	b.stop()
	expect(t, b.dir+"/roots/B", "")

	if entries, _ := os.ReadDir(b.dir + "/roots/A/d"); len(entries) != 200 {
		t.Fatal("the original suffered")
	}
}

func TestChangesThroughTheAPI(t *testing.T) {
	f, dir := newDisk(t)
	p := newPhone(t, f)
	ask := func(op string, more map[string]any) string {
		t.Helper()
		code, got := p.do(t, op, more)
		if code != 200 {
			t.Fatal(op, code)
		}

		return got
	}
	got := ask("trash", map[string]any{"root": "Films", "items": []Item{{"", "A.mkv"}, {"", "nope"}, {"..", "x"}}})
	if !strings.Contains(got, `"done":1`) || !strings.Contains(got, "nope: not found") {
		t.Fatal(got)
	}

	for _, op := range []string{"trash", "move", "rename", "mkdir"} {
		got := ask(op, map[string]any{"root": "Photos", "dir": "2026", "name": "chat.jpg", "to": "x", "items": []Item{{"2026", "chat.jpg"}},
			"toRoot": "Films", "toDir": ""})

		if !strings.Contains(got, "read-only") {
			t.Errorf("%s in a read-only place: %s", op, got)
		}
	}
	expect(t, dir+"/ro/Photos", "2026/ 2026/chat.jpg=xxxxxxx")

	// A whole piece, sent as the phone does.
	piece := bytes.Repeat([]byte("p"), maxChunk)
	code, answer := p.send(t, p.request("up", "write", time.Now(), map[string]any{"root": "Films", "name": "up.bin",
		"offset": 0, "upload": "0123456789ab", "size": maxChunk}, piece...))
	if code != 200 || !strings.Contains(answer, `"name":"up.bin"`) {
		t.Fatal(code, answer)
	}

	if info, err := os.Stat(dir + "/rw/Films/up.bin"); err != nil || info.Size() != maxChunk {
		t.Fatal(info, err)
	}
	var r Request

	if r.parse([]byte{0, 255, 255, 255, '{'}) == nil {
		t.Error("read past the frame")
	}
}

func TestBusyFolderStays(t *testing.T) {
	s, b := newSite(t), newBench(t, t.TempDir(), anywhere)
	s.wait = make(chan struct{})
	job, err := b.Add(b.folders, Order{URL: s.URL + "/file"}, Folder{"Downloads", "in/deep"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	b.until(t, job.ID, halfway)
	api := &API{manager: b.Manager}

	for _, i := range []Item{{"", "in"}, {"in", "deep"}, {"in/deep", "file." + job.ID + ".part"}} {
		if api.idle("Downloads", i) == nil {
			t.Errorf("%v could be moved away", i)
		}
	}
	if err := api.idle("Downloads", Item{"in", "dee"}); err != nil {
		t.Error(err)
	}

	if !errors.Is(explain(errDifferent), errDifferent) || !slices.Contains([]string{"not found"}, explain(fs.ErrNotExist).Error()) {
		t.Error("explain")
	}
}
