package main

import (
	"archive/zip"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// openHouse is a home folder whose owner allows the hidden files, with all that must not be seen even so.
func openHouse(t *testing.T) (*Folders, string) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"H/.bashrc": "alias", "H/.config/app/settings": "dark", "H/plain/.note": "n", "H/plain/seen": "s", "H/B/x": "x",
		"H/.ssh/id": "KEY", "H/plain/.env": "PASSWORD", "H/.bash_history": "PASSWORD", "H/.config/.git-credentials": "TOKEN", "H/" + trash + "/x": "", "H/plain/" + staging + "/y": "",
		"H/vault/" + marker: "", "H/vault/.diary": "SECRET", "H/Portolan/.data/devices.json": "PHONES", "H/Portolan/launch.sh": "go", "H/bin/z": "THROWN"})
	os.Symlink(".config/app", dir+"/H/shortcut")
	os.Symlink(".ssh/id", dir+"/H/key")
	os.Symlink("Portolan/.data", dir+"/H/phones")
	f := &Folders{base: dir, all: true}
	f.keeps(dir + "/H/Portolan/.data")
	if err := f.useBin(dir + "/H/bin"); err != nil {
		t.Fatal(err)
	}

	return f, dir
}

var neverSeen = []string{"KEY", "PASSWORD", "TOKEN", "SECRET", "PHONES", "THROWN"}

func TestHiddenFilesTheOwnerAllows(t *testing.T) {
	f, dir := openHouse(t)
	p := newPhone(t, f)

	for _, c := range []struct {
		op      string
		request map[string]any
		want    string // " " between those that are there, "!" before those that are not
	}{
		{"browse", map[string]any{}, `"hidden":true "Portolan" "shortcut" !".bashrc" !".config" !"key" !"phones" !"bin"`},
		{"browse", map[string]any{"hidden": true}, `".bashrc" ".config" "Portolan" !".bash_history" !".ssh" !"key" !"phones" !"bin" !".portolan`},
		{"browse", map[string]any{"dir": "plain", "hidden": true}, `".note" "seen" !".env" !".portolan`},
		{"browse", map[string]any{"dir": "Portolan", "hidden": true}, `"launch.sh" !".data"`},
		{"browse", map[string]any{"dir": ".config"}, `"app" !".git-credentials"`},
		{"browse", map[string]any{"dir": "shortcut"}, `"settings"`},
		{"folders", map[string]any{}, `"plain" !".config"`},
		{"folders", map[string]any{"hidden": true}, `"plain" ".config" !".ssh" !".portolan !"bin"`},
		{"folders", map[string]any{"dir": "Portolan", "hidden": true}, `!".data"`},
		{"search", map[string]any{"query": "e"}, `"seen" !".note" !".env" !"devices.json"`},
		{"search", map[string]any{"query": "e", "hidden": true}, `"seen" ".note" "settings" !".env" !"devices.json" !".git-credentials" !"key"`},
		{"info", map[string]any{"items": []Item{{"", ".bashrc"}}}, `"size":5`},
		{"mkdir", map[string]any{"dir": ".new/one"}, "{}"},
		{"rename", map[string]any{"name": ".new", "to": ".newer"}, `".newer"`},
		{"rename", map[string]any{"name": ".newer", "to": "shown"}, `"shown"`},
		{"rename", map[string]any{"name": "shown", "to": " .again"}, `"again"`},
		{"write", map[string]any{"dir": ".config", "name": "sent", "upload": "0123456789ab", "size": 0}, `"name":"sent"`},
		{"trash", map[string]any{"items": []Item{{"", ".bashrc"}}}, `"done":1`},
	} {
		c.request["root"] = "H"
		_, got := p.do(t, c.op, c.request)

		for _, one := range strings.Fields(c.want) {
			if name, not := strings.CutPrefix(one, "!"); strings.Contains(got, name) == not {
				t.Errorf("%s %v: %s in %s", c.op, c.request, one, got)
			}
		}

		if strings.Contains(got, `"error"`) {
			t.Errorf("%s %v: %s", c.op, c.request, got)
		}
	}

	if all, _ := f.Trashed(""); len(all) != 1 || all[0].Name != ".bashrc" {
		t.Fatal(all)
	} else if err := f.Restore(all[0].ID); err != nil {
		t.Fatal(err)
	}

	if data, _ := os.ReadFile(dir + "/H/.bashrc"); string(data) != "alias" {
		t.Error("it did not come back")
	}

	if _, got := p.do(t, "read", map[string]any{"root": "H", "name": ".bashrc"}); !strings.Contains(got, "alias") {
		t.Error(got)
	}
}

func TestWhatIsNeverShown(t *testing.T) {
	f, dir := openHouse(t)
	p, before := newPhone(t, f), tree(t, dir)

	for _, at := range []Item{{"", ".ssh"}, {".ssh", "id"}, {"", ".bash_history"}, {"plain", ".env"}, {".config", ".git-credentials"}, {"", trash}, {trash, "x"}, {"plain/" + staging, "y"},
		{"vault", marker}, {"Portolan", ".data"}, {"Portolan/.data", "devices.json"}, {"phones", "devices.json"}, {"", "bin"}, {"bin", "z"}, {"", ".."}, {"..", "H"},
		{"vault", ".diary"}} {
		whole := strings.TrimPrefix(at.Dir+"/"+at.Name, "/")

		for op, request := range map[string]map[string]any{
			"browse": {"dir": whole, "hidden": true}, "folders": {"dir": whole, "hidden": true}, "read": {"dir": at.Dir, "name": at.Name}, "info": {"items": []Item{at}},
			"mkdir": {"dir": whole + "/new"}, "rename": {"dir": at.Dir, "name": at.Name, "to": "taken"}, "trash": {"items": []Item{at}},
			"move": {"items": []Item{at}, "toRoot": "H", "toDir": "B"}, "copy": {"items": []Item{at}, "toRoot": "H", "toDir": "B"},
			"compress": {"items": []Item{at}, "toRoot": "H", "toDir": "B", "hidden": true}, "write": {"dir": whole, "name": "x", "upload": "0123456789ab", "size": 0},
			"extract": {"dir": at.Dir, "name": at.Name, "toRoot": "H"}, "protect": {"dir": whole}, "search": {"dir": whole, "query": "e", "hidden": true},
		} {
			request["root"] = "H"
			_, got := p.do(t, op, request)

			if !strings.Contains(got, `"error"`) && !strings.Contains(got, `"done":0`) {
				t.Errorf("%s %v: %s", op, at, got)
			}

			for _, secret := range neverSeen {
				if strings.Contains(got, secret) {
					t.Errorf("%s %v gives %s", op, at, secret)
				}
			}
		}
	}

	for _, name := range []string{".ssh", ".env", marker, trash, ".portolan-x", "..", "."} {
		if _, got := p.do(t, "rename", map[string]any{"root": "H", "dir": "plain", "name": "seen", "to": name}); !strings.Contains(got, `"error"`) && !strings.Contains(got, `.download`) {
			t.Error(name, got)
		}
		p.do(t, "rename", map[string]any{"root": "H", "dir": "plain", "name": ".download", "to": "seen"})
	}

	for _, link := range []string{"key", "phones"} { // they can be renamed, but do not lead there
		if _, got := p.do(t, "read", map[string]any{"root": "H", "name": link}); !strings.Contains(got, `"error"`) {
			t.Error(link, got)
		}
	}

	if _, got := p.do(t, "trash", map[string]any{"root": "H", "items": []Item{{"", "Portolan"}}}); !strings.Contains(got, "keeps its own data") {
		t.Error(got)
	}
	expect(t, dir, before)
}

// What is not to be seen does not go away in something that can.
func TestHiddenFilesInCopies(t *testing.T) {
	f, dir := openHouse(t)
	b := newBench(t, t.TempDir(), anywhere)
	b.folders = f
	content := func(name string) (all []string) {
		z, err := zip.OpenReader(dir + "/H/" + name)
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()

		for _, one := range z.File {
			all = append(all, one.Name)
		}
		slices.Sort(all)

		return all
	}
	items := []Item{{"", "plain"}, {"", ".config"}, {"", "Portolan"}}

	for name, want := range map[string]string{"with": ".config/ .config/app/ .config/app/settings Portolan/ Portolan/launch.sh plain/ plain/.note plain/seen",
		"without": ".config/ .config/app/ .config/app/settings Portolan/ Portolan/launch.sh plain/ plain/seen"} {
		job, err := b.Compress(f, "H", items, Folder{"H", ""}, name, name == "with")
		if err != nil {
			t.Fatal(err)
		}
		b.until(t, job.ID, is(Done))

		if got := strings.Join(content(name+".zip"), " "); got != want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want)
		}
	}
	b.until(t, b.start(t, "H", Item{"", "Portolan"}, Folder{"H", "B"}, copying), is(Done))
	expect(t, dir+"/H/B", "Portolan/ Portolan/launch.sh=go x=x")

	// The setting is that of the server: a phone cannot go round it.
	f.all = false

	if job, err := b.Compress(f, "H", []Item{{"", "plain"}}, Folder{"H", ""}, "asked", true); err != nil {
		t.Fatal(err)
	} else if b.until(t, job.ID, is(Done)); strings.Join(content("asked.zip"), " ") != "plain/ plain/seen" {
		t.Error(content("asked.zip"))
	}

	if page, err := f.Browse(Folder{"H", ""}, View{Hidden: true}); err != nil || page.Hidden || strings.Contains(" "+names(page), " .") {
		t.Error(names(page), err)
	}

	if _, err := f.Browse(Folder{"H", ".config"}, View{Hidden: true}); err == nil {
		t.Error("it is open")
	}
}

func TestHiddenFilesStayFromFriends(t *testing.T) {
	f, _ := openHouse(t)
	guest := f.given([]Share{{Name: "gift", Folder: Folder{"H", ""}, Right: changing}, {Name: "config", Folder: Folder{"H", ".config"}, Right: reading}})

	if page, err := guest.Browse(Folder{"gift", ""}, View{Hidden: true}); err != nil || names(page) != "B plain Portolan" || page.Hidden {
		t.Error(names(page), err)
	}

	for _, at := range []Folder{{"gift", ".config"}, {"gift", "shortcut"}, {"config", ""}, {"gift", "phones"}} {
		if _, err := guest.Browse(at, View{Hidden: true}); err == nil {
			t.Error("a friend sees", at)
		}
	}

	if _, err := guest.Read(Folder{"gift", ""}, ".bashrc", View{}); err == nil {
		t.Error("a friend reads it")
	}

	for _, dir := range []string{".config", ".ssh", "Portolan/.data"} {
		if _, err := f.shareable([]Share{{Folder: Folder{"H", dir}, Right: reading}}); err == nil {
			t.Error("shared", dir)
		}
	}

	b := newBench(t, t.TempDir(), anywhere)
	b.folders = f

	if _, err := b.Exchange(f, "H", Item{"", ".bashrc"}, Folder{"@Attic/Drop", ""}); err == nil || err.Error() != "what is hidden stays on this server" {
		t.Error(err)
	}
}

// The code of a protected folder counts for what is hidden too.
func TestHiddenAndProtected(t *testing.T) {
	f, dir := openHouse(t)
	files(t, dir, map[string]string{"H/.config/" + marker: ""})
	p := newPhone(t, f)
	ask := func(op string, request map[string]any) (a struct {
		Locked bool
		Data   json.RawMessage
	}) {
		request["root"] = "H"
		_, got := p.do(t, op, request)
		json.Unmarshal([]byte(got), &a)

		return a
	}

	if a := ask("browse", map[string]any{"dir": ".config", "hidden": true}); !a.Locked {
		t.Error("open without a code")
	}

	if a := ask("browse", map[string]any{"hidden": true}); !strings.Contains(string(a.Data), `"locked":true`) {
		t.Error("it does not say that it is protected")
	}
	time.Sleep(time.Millisecond)
	p.do(t, "unlock", map[string]any{"code": "123456"})

	if a := ask("browse", map[string]any{"dir": ".config", "hidden": true}); a.Locked || strings.Contains(string(a.Data), marker) {
		t.Error("closed, or showing the mark: ", string(a.Data))
	}
}
