package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The confined program is started through /proc/self/exe, which is the test here.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "confined" {
		os.Stderr.WriteString(confinedCommand(os.Args[2:]).Error())
		os.Exit(9)
	}
	os.Exit(m.Run())
}

func archiveBench(t *testing.T) *bench {
	t.Helper()

	if _, err := os.Stat(sevenZip); err != nil {
		t.Skip("no 7-Zip here")
	}

	return transferBench(t, t.TempDir())
}

func (b *bench) run7z(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command(sevenZip, args...)
	command.Dir = b.dir + dir
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
}

func (b *bench) open(t *testing.T, from string, item Item, to Folder, password string) string {
	t.Helper()
	job, err := b.Extract(b.folders, from, item, to, password)
	if err != nil {
		t.Fatal(err)
	}

	return job.ID
}

func TestZip(t *testing.T) {
	b := archiveBench(t)
	noise := make([]byte, 3_000_000)

	for i := range noise {
		noise[i] = byte(rand.Uint32())
	}
	files(t, b.dir, map[string]string{"roots/A/d/été.txt": "1", "roots/A/d/sub/film.mkv": string(noise), "roots/A/d/.hidden": "h", "roots/A/d/.git/config": "h",
		"roots/A/f": "f", "roots/A/other/f": "g", "ro/R/r": "r", "roots/A/taken.zip": "mine"})
	os.Mkdir(b.dir+"/roots/A/d/empty", 0o755)
	os.Symlink("été.txt", b.dir+"/roots/A/d/link")

	// Into the folder it is made of: it must not contain itself.
	job, err := b.Compress(b.folders, "A", []Item{{"", "d"}, {"", "f"}, {"other", "f"}}, Folder{"A", "d"}, "tout", false)
	if err != nil {
		t.Fatal(err)
	}
	done := b.until(t, job.ID, is(Done))
	if done.Name != "tout.zip" || done.Received != done.Size || done.Size != int64(len(noise)+3) {
		t.Errorf("%+v", done)
	}
	z, err := zip.OpenReader(b.dir + "/roots/A/d/tout.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var all []string

	for _, f := range z.File {
		all = append(all, f.Name)
	}

	if got := strings.Join(all, " "); got != "d/ d/empty/ d/link d/sub/ d/sub/film.mkv d/été.txt f 2 - f" {
		t.Error(got)
	}
	job, _ = b.Compress(b.folders, "R", []Item{{"", "r"}}, Folder{"A", ""}, "taken", false)
	if done := b.until(t, job.ID, is(Done)); done.Name != "taken (2).zip" {
		t.Errorf("%+v", done)
	}

	if data, _ := os.ReadFile(b.dir + "/roots/A/taken.zip"); string(data) != "mine" {
		t.Error("overwritten")
	}

	for _, items := range [][]Item{nil, {{"", "nope"}}, {{"", "../B"}}, {{"", ".secret"}}} {
		if _, err := b.Compress(b.folders, "A", items, Folder{"A", ""}, "x", false); err == nil {
			t.Error("accepted", items)
		}
	}

	b.until(t, b.open(t, "A", Item{"d", "tout.zip"}, Folder{"B", ""}, ""), is(Done))
	expect(t, b.dir+"/roots/B", "tout/ tout/2 - f=g tout/d/ tout/d/empty/ tout/d/link@été.txt "+
		"tout/d/sub/ tout/d/sub/film.mkv=3000000 bytes tout/d/été.txt=1 tout/f=f")

	if got, _ := os.ReadFile(b.dir + "/roots/B/tout/d/sub/film.mkv"); !bytes.Equal(got, noise) {
		t.Error("the content changed")
	}
}

func TestExtract(t *testing.T) {
	b := archiveBench(t)
	files(t, b.dir, map[string]string{"in/vacances/été.txt": "plage", "in/a": "1", "in/b": "2"})
	b.run7z(t, "/in", "a", "../ro/R/one.7z", "vacances")
	b.run7z(t, "/in", "a", "../ro/R/two.zip", "a", "b")
	b.run7z(t, "/in", "a", "-v100b", "../ro/R/split.7z", "a", "b", "vacances")
	b.run7z(t, "/in", "a", "-psecret", "../ro/R/locked.zip", "a")
	b.run7z(t, "/in", "a", "-psecret", "-mhe=on", "../ro/R/sealed.7z", "a")
	files(t, b.dir, map[string]string{"ro/R/fake.rar": "not an archive"})

	for _, kind := range []string{"gz", "xz", "zst", "bz2"} {
		if out, err := exec.Command("tar", "-C", b.dir+"/in", "-cf", b.dir+"/in/x.tar", "vacances", "a").CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}

		if kind == "zst" {
			continue // 7-Zip only reads it
		}
		b.run7z(t, "/in", "a", "../ro/R/x.tar."+kind, "x.tar")
	}

	for name, want := range map[string]string{
		"one.7z": "vacances/ vacances/été.txt=plage", "two.zip": "two/ two/a=1 two/b=2",
		"split.7z.001": "split/ split/a=1 split/b=2 split/vacances/ split/vacances/été.txt=plage",
		"x.tar.gz":     "x/ x/a=1 x/vacances/ x/vacances/été.txt=plage",
		"x.tar.xz":     "x/ x/a=1 x/vacances/ x/vacances/été.txt=plage",
		"x.tar.bz2":    "x/ x/a=1 x/vacances/ x/vacances/été.txt=plage",
	} {
		done := b.until(t, b.open(t, "R", Item{"", name}, Folder{"B", "out"}, ""), is(Done))
		if done.Received != done.Size || !strings.HasPrefix(want, done.Name+"/") {
			t.Errorf("%s: %+v", name, done)
		}
		expect(t, b.dir+"/roots/B/out", want)
		os.RemoveAll(b.dir + "/roots/B/out")
	}

	for _, name := range []string{"locked.zip", "sealed.7z"} {
		if _, err := b.Extract(b.folders, "R", Item{"", name}, Folder{"B", ""}, ""); !errors.Is(err, errPassword) {
			t.Errorf("%s: %v", name, err)
		}
		b.until(t, b.open(t, "R", Item{"", name}, Folder{"B", ""}, "secret"), is(Done))
		expect(t, b.dir+"/roots/B", "a=1")
		os.Remove(b.dir + "/roots/B/a")
	}

	if _, err := b.Extract(b.folders, "R", Item{"", "sealed.7z"}, Folder{"B", ""}, "bad"); !errors.Is(err, errWrongPassword) {
		t.Error(err)
	}

	if failed := b.until(t, b.open(t, "R", Item{"", "locked.zip"}, Folder{"B", ""}, "bad"), is(Failed)); failed.Error != errWrongPassword.Error() {
		t.Error(failed.Error)
	}

	if _, err := b.Extract(b.folders, "R", Item{"", "fake.rar"}, Folder{"B", ""}, ""); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Error(err)
	}
	expect(t, b.dir+"/roots/B", "") // nothing is left of a failure

	if saved, _ := os.ReadFile(b.dir + "/jobs.json"); strings.Count(string(saved), `"secret"`) != 0 {
		t.Error("the password is still there")
	}
}

func tarball(t *testing.T, name string, entries ...tar.Header) {
	t.Helper()
	file, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	zipped := gzip.NewWriter(file)
	defer zipped.Close()
	out := tar.NewWriter(zipped)
	defer out.Close()

	for _, h := range entries {
		if h.Typeflag == tar.TypeReg {
			h.Size = 5
		}

		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if err := out.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}

		if h.Size > 0 {
			io.WriteString(out, "pwned")
		}
	}
}

func TestExtractTraps(t *testing.T) {
	b := archiveBench(t)
	files(t, b.dir, map[string]string{"outside/keep": "keep", "roots/B/keep": "keep"})
	reg, link, dir := byte(tar.TypeReg), byte(tar.TypeSymlink), byte(tar.TypeDir)

	for name, entries := range map[string][]tar.Header{
		"parent":   {{Name: "../../keep", Typeflag: reg}, {Name: "../keep", Typeflag: reg}, {Name: "ok", Typeflag: reg}},
		"absolute": {{Name: b.dir + "/outside/keep", Typeflag: reg}, {Name: "ok", Typeflag: reg}},
		"through": {{Name: "way", Typeflag: link, Linkname: b.dir + "/outside"}, {Name: "way/keep", Typeflag: reg},
			{Name: "way/new", Typeflag: reg}, {Name: "ok", Typeflag: reg}},
		"up":   {{Name: "way", Typeflag: link, Linkname: "../.."}, {Name: "way/new", Typeflag: reg}, {Name: "ok", Typeflag: reg}},
		"hard": {{Name: "way", Typeflag: tar.TypeLink, Linkname: b.dir + "/outside/keep"}, {Name: "ok", Typeflag: reg}},
	} {
		tarball(t, b.dir+"/ro/R/"+name+".tar.gz", entries...)
		b.until(t, b.open(t, "R", Item{"", name + ".tar.gz"}, Folder{"B", "out"}, ""), func(j Job) bool { return j.State == Done || j.State == Failed })
		expect(t, b.dir+"/outside", "keep=keep")
		filepath.WalkDir(b.dir+"/roots/B", func(at string, e os.DirEntry, _ error) error {
			if e.Type()&os.ModeSymlink != 0 {
				t.Errorf("%s: a link out is left: %s", name, at)
			}

			return nil
		})
		if data, _ := os.ReadFile(b.dir + "/roots/B/keep"); string(data) != "keep" {
			t.Errorf("%s: overwritten", name)
		}
		os.RemoveAll(b.dir + "/roots/B/out")
	}

	// A folder nobody may open would stay for ever.
	tarball(t, b.dir+"/ro/R/closed.tar.gz", tar.Header{Name: "shut/", Typeflag: dir, Mode: 0o100}, tar.Header{Name: "ok", Typeflag: reg})
	b.until(t, b.open(t, "R", Item{"", "closed.tar.gz"}, Folder{"B", "out"}, ""), is(Done))
	expect(t, b.dir+"/roots/B/out", "closed/ closed/ok=pwned closed/shut/")
}

// Whatever 7-Zip is made to do, it can only read the archive and write in the folder it fills.
func TestConfinement(t *testing.T) {
	b := archiveBench(t)
	files(t, b.dir, map[string]string{"outside/secret": "secret", "in/a": "1", "out/x": ""})
	b.run7z(t, "/in", "a", "a.zip", "a")
	source, _ := os.OpenRoot(b.dir + "/in")
	target, _ := os.OpenRoot(b.dir + "/out")
	run := func(args ...string) string {
		command, done, err := confined(context.Background(), sevenZip, confinement{source: source, reads: []string{"a.zip"}, target: target, to: "."}, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer done()
		out, _ := command.CombinedOutput()

		return string(out)
	}

	if out := run("x", "-y", "/proc/self/fd/3/a.zip"); !strings.Contains(out, "Everything is Ok") {
		t.Fatal(out)
	}
	run("x", "-y", "-o"+b.dir+"/outside", "/proc/self/fd/3/a.zip")
	run("x", "-y", "-o"+b.dir+"/in/new", "/proc/self/fd/3/a.zip")
	run("a", "stolen.7z", b.dir+"/outside/secret")
	run("a", "beside.7z", "/proc/self/fd/3/a")
	expect(t, b.dir+"/outside", "secret=secret")

	if _, err := os.Stat(b.dir + "/in/new/a"); err == nil {
		t.Error("wrote into the folder it reads")
	}

	if list, _ := exec.Command(sevenZip, "l", b.dir+"/out/stolen.7z").Output(); strings.Contains(string(list), "secret") {
		t.Error("read a file from elsewhere")
	}
}

func TestExtractStopsWhenFull(t *testing.T) {
	b := archiveBench(t)
	files(t, b.dir, map[string]string{"in/a": strings.Repeat("a", 1000), "in/b": "b"})
	b.run7z(t, "/in", "a", "../ro/R/x.zip", "a", "b")
	b.folders.reserve = 1 << 62
	job := b.until(t, b.open(t, "R", Item{"", "x.zip"}, Folder{"B", ""}, ""), is(Failed))
	if !strings.Contains(job.Error, "space") {
		t.Error(job.Error)
	}
	expect(t, b.dir+"/roots/B", "")
}

func TestArchivesThroughTheAPI(t *testing.T) {
	if _, err := os.Stat(sevenZip); err != nil {
		t.Skip("no 7-Zip here")
	}
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/d/one": "1", "A/d/two": "22", "A/vault/.pinprotected": "", "A/vault/k": "key"})
	f := &Folders{base: dir, host: hostPaths("A=/home/me/a, B=/b")}
	p := newPhone(t, f)

	_, got := p.do(t, "places", nil)
	if !strings.Contains(got, `"path":"/home/me/a"`) {
		t.Error(got)
	}
	info := func(more map[string]any) (all Properties) {
		_, got := p.do(t, "info", more)
		json.Unmarshal([]byte(got), &Answer{Data: &all})

		return all
	}

	if got := info(map[string]any{"root": "A", "items": []Item{{"", "d"}}}); !got.Folder || got.Size != 3 || got.Files != 2 || got.Mode != "rwxr-xr-x" {
		t.Errorf("%+v", got)
	}

	if got := info(map[string]any{"root": "A"}); got.Files != 2 || got.Folders != 2 || got.Size != 3 { // the vault is not counted
		t.Errorf("%+v", got)
	}

	for op, more := range map[string]map[string]any{
		"info":     {"root": "A", "items": []Item{{"", "vault"}}},
		"compress": {"root": "A", "items": []Item{{"", "vault"}}, "toRoot": "A", "toDir": "d"},
		"extract":  {"root": "A", "dir": "vault", "name": "k", "toRoot": "A", "toDir": "d"},
	} {
		if _, got := p.do(t, op, more); !strings.Contains(got, `"locked":true`) {
			t.Error(op, got)
		}
	}

	if _, got := p.do(t, "compress", map[string]any{"root": "A", "items": []Item{{"d", "one"}}, "toRoot": "A", "toDir": "vault"}); !strings.Contains(got, `"locked":true`) {
		t.Error(got)
	}

	exec.Command(sevenZip, "a", "-pabc", dir+"/A/d/locked.zip", dir+"/A/d/one").Run()
	request := map[string]any{"root": "A", "dir": "d", "name": "locked.zip", "toRoot": "A", "toDir": "out"}
	if _, got := p.do(t, "extract", request); !strings.Contains(got, `"secret":true`) {
		t.Error(got)
	}
	request["password"] = "abc"
	p.do(t, "extract", request)

	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if data, _ := os.ReadFile(dir + "/A/out/one"); string(data) == "1" {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal(tree(t, dir))
		}
	}
}
