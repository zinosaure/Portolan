package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// withBin is a bench whose trash is a folder of its own, inside the place A.
func withBin(t *testing.T) (*bench, string) {
	t.Helper()
	dir := t.TempDir()
	b := newBench(t, dir, anywhere)
	os.Remove(dir + "/roots/Downloads")
	files(t, dir+"/roots", map[string]string{"A/films/one": "11", "B/two/x": "222", "B/two/.y": "3", "B/kept": "4"})
	os.MkdirAll(dir+"/roots/A/bin", 0o755)

	if err := b.folders.useBin(dir + "/roots/A/bin"); err != nil || b.folders.inner["A"] != "bin" {
		t.Fatal(err, b.folders.inner)
	}

	return b, dir + "/roots"
}

func TestOneTrash(t *testing.T) {
	b, dir := withBin(t)
	f := b.folders

	if err := f.Trash("A", Item{"films", "one"}); err != nil {
		t.Fatal(err)
	}

	// The folder of the trash is not one of the others.
	if page, _ := f.Browse(Folder{"A", ""}, View{}); names(page) != "films" {
		t.Error(names(page))
	}

	if page, _ := f.Search(Folder{"A", ""}, View{Query: "one"}); page.Total != 0 || len(page.Entries) != 0 {
		t.Error(names(page))
	}

	if list, _ := f.List(Folder{"A", ""}, View{}); strings.Join(list, " ") != "films" {
		t.Error(list)
	}

	if _, err := f.Browse(Folder{"A", "bin"}, View{}); err == nil {
		t.Error("the trash is browsed")
	}

	if f.Trash("A", Item{"", "bin"}) == nil || f.Move("A", Item{"", "bin"}, Folder{"A", "films"}) == nil {
		t.Error("the trash itself was moved")
	}

	if _, err := f.Rename("A", Item{"", "bin"}, "x"); err == nil {
		t.Error("the trash was renamed")
	}

	// From another disk, a job copies it there.
	job, err := b.Manager.Bin(f, "B", Item{"", "two"})
	if err != nil {
		t.Fatal(err)
	}

	if done := b.until(t, job.ID, is(Done)); done.Kind != binning || done.Received != 4 {
		t.Fatalf("%+v", done)
	}
	all, _ := f.Trashed("")

	if len(all) != 2 || all[0].Root != "B" || all[0].Name != "two" || all[0].Size != 4 || all[1].Root != "A" || all[1].Dir != "films" {
		t.Fatalf("%+v", all)
	}

	if of, _ := f.Trashed("B"); len(of) != 1 || of[0].ID != all[0].ID {
		t.Fatalf("%+v", of)
	}

	if _, err := os.Stat(dir + "/B/two"); err == nil {
		t.Fatal("the original is still there")
	}

	// And back, one at once and the other by a job.
	if err := f.Restore(all[1].ID); err != nil {
		t.Fatal(err)
	}

	if job, err = b.Manager.Restore(f, all[0].ID); err != nil {
		t.Fatal(err)
	}
	b.until(t, job.ID, is(Done))
	expect(t, dir, "A/ A/bin/ A/films/ A/films/one=11 B/ B/kept=4 B/two/ B/two/.y=3 B/two/x=222")

	if left, _ := f.Trashed(""); len(left) != 0 {
		t.Fatalf("%+v", left)
	}

	// Emptied for good, and by itself when it is old enough. What a job uses stays.
	f.Trash("A", Item{"films", "one"})
	all, _ = f.Trashed("")
	f.PurgeOld(0, func(id string) bool { return id == all[0].ID })

	if left, _ := f.Trashed(""); len(left) != 1 {
		t.Fatal("what a job uses is gone")
	}
	f.PurgeOld(0, func(string) bool { return false })
	expect(t, dir, "A/ A/bin/ A/films/ B/ B/kept=4 B/two/ B/two/.y=3 B/two/x=222")
}

func TestTrashOnAnotherDisk(t *testing.T) {
	other, err := os.MkdirTemp("/dev/shm", "portolan-")
	if err != nil {
		t.Skip(err)
	}
	defer os.RemoveAll(other)
	dir := t.TempDir()
	var a, b syscall.Stat_t
	syscall.Stat(dir, &a)
	syscall.Stat(other, &b)

	if a.Dev == b.Dev {
		t.Skip("one disk only")
	}
	files(t, dir, map[string]string{"A/film": "film"})
	f := &Folders{base: dir}
	f.useBin(other)
	p := newPhone(t, f)

	// It stays on its disk, which takes no time, and is in the one list all the same.
	if _, got := p.do(t, "trash", map[string]any{"root": "A", "items": []Item{{"", "film"}}}); !strings.Contains(got, `"jobs":[]`) || !strings.Contains(got, `"done":1`) {
		t.Fatal(got)
	}

	if page, _ := f.Browse(Folder{"A", ""}, View{}); len(page.Entries) != 0 {
		t.Error(names(page))
	}

	if left, _ := filepath.Glob(other + "/*"); len(left) != 0 {
		t.Error("copied to the other disk: ", left)
	}
	all, _ := f.Trashed("")

	if len(all) != 1 || all[0].Root != "A" {
		t.Fatalf("%+v", all)
	}

	if _, got := p.do(t, "restore", map[string]any{"ids": []string{all[0].ID}}); !strings.Contains(got, `"jobs":[]`) || !strings.Contains(got, `"done":1`) {
		t.Fatal(got)
	}

	if got, _ := os.ReadFile(dir + "/A/film"); string(got) != "film" {
		t.Error("not back")
	}
}

func TestTrashFolderIsChecked(t *testing.T) {
	f := &Folders{base: t.TempDir()}

	if err := f.useBin(f.base + "/none"); err != nil || f.bin != "" {
		t.Error("none given: each place has its own", err)
	}
	os.WriteFile(f.base+"/file", nil, 0o644)

	if f.useBin(f.base+"/file") == nil {
		t.Error("a file")
	}
}
