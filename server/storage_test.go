package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func newScans(t *testing.T, dir string) (*Scans, func(what string, fresh bool) Scan) {
	s := NewScans(context.Background(), &Folders{base: dir})
	s.large, s.twice, s.mostLarge = 100, 1000, 100

	return s, func(what string, fresh bool) Scan {
		t.Helper()

		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
			found, err := s.Look("A", what, fresh)
			if err != nil {
				t.Fatal(err)
			}

			if fresh = false; found.Done {
				return found
			}
		}
		t.Fatal("never done")

		return Scan{}
	}
}

func TestLargeFiles(t *testing.T) {
	dir := t.TempDir()
	content := map[string]string{"A/vault/.pinprotected": "", "A/vault/deep/huge": strings.Repeat("x", 9000), "A/.hidden/huge": strings.Repeat("x", 9000),
		"A/.huge": strings.Repeat("x", 9000), "A/top": strings.Repeat("x", 5000), "A/d/e/second": strings.Repeat("x", 4000), "A/small": "x"}

	for i := range 150 {
		content[fmt.Sprintf("A/many/%03d", i)] = strings.Repeat("x", 100+i)
	}
	files(t, dir, content)
	os.Symlink("vault/deep/huge", dir+"/A/link")
	s, wait := newScans(t, dir)
	found := wait("large", false)
	if len(found.Entries) != 100 || found.Seen != 153 || found.Entries[0].Name != "top" || found.Entries[0].Dir != "" ||
		found.Entries[1].Name != "second" || found.Entries[1].Dir != "d/e" || found.Entries[2].Name != "149" || found.Entries[99].Name != "052" {
		t.Errorf("%d %d %+v", len(found.Entries), found.Seen, found.Entries[:3])
	}

	if total := wait("", false); total.Entries != nil || total.Large != 5000+4000+98*401/2 {
		t.Errorf("%+v", total)
	}
	// Known at once, but not what went away or was protected since.
	os.Remove(dir + "/A/top")
	files(t, dir, map[string]string{"A/d/.pinprotected": "", "A/new": strings.Repeat("x", 8000)})

	if found := wait("large", false); found.Entries[0].Name != "149" || len(found.Entries) != 98 {
		t.Errorf("%+v", found.Entries[0])
	}

	if found := wait("large", true); found.Entries[0].Name != "new" {
		t.Errorf("%+v", found.Entries[0])
	}

	if _, err := s.Look("../A", "", false); err == nil {
		t.Error("went out")
	}
}

func TestDuplicates(t *testing.T) {
	dir := t.TempDir()
	big := []byte(strings.Repeat("0123456789abcdef", 200_000)) // 3.2 MB, seen by extracts
	changed := slices.Clone(big)
	changed[len(changed)-1]++
	small := strings.Repeat("s", 5000)
	files(t, dir, map[string]string{"A/film": string(big), "A/copies/film": string(big), "A/copies/again": string(big), "A/other": string(changed),
		"A/one": small, "A/two": small, "A/same size": strings.Repeat("t", 5000), "A/tiny": "x", "A/tiny too": "x",
		"A/vault/.pinprotected": "", "A/vault/film": string(big), "A/.film": string(big), "A/film.0123456789ab.part": string(big)})
	os.Link(dir+"/A/one", dir+"/A/one again")
	old := time.Unix(1700000000, 0)
	os.Chtimes(dir+"/A/copies/film", old, old)
	_, wait := newScans(t, dir)
	show := func(s Scan) string {
		var all []string

		for _, group := range s.Duplicates {
			for _, e := range group {
				all = append(all, strings.TrimPrefix(e.Dir+"/"+e.Name, "/"))
			}
			all = append(all, "|")
		}

		return strings.Join(all, " ")
	}
	found := wait("duplicates", false)
	if got := show(found); !strings.HasPrefix(got, "copies/film ") || strings.Count(got, "|") != 2 || strings.Contains(got, "other") ||
		strings.Contains(got, "vault") || found.Twice != int64(2*len(big)+5000) {
		t.Errorf("%s %d", got, found.Twice)
	}
	os.Remove(dir + "/A/copies/film")
	os.Remove(dir + "/A/two")

	if found := wait("duplicates", false); found.Twice != int64(len(big)) || strings.Count(show(found), "|") != 1 {
		t.Errorf("%s %d", show(found), found.Twice)
	}
}

func TestStorage(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/d/one": "12345", "A/two": "123", "B/x": "x"})
	f := &Folders{base: dir}
	f.Trash("A", Item{"", "d"})
	f.Trash("A", Item{"", "two"})
	p := newPhone(t, f)
	_, got := p.do(t, "storage", nil)
	stored, err := f.Storage()
	if err != nil || len(stored) != 2 || stored[0].Trash != 8 || stored[1].Trash != 0 || stored[0].Disk != stored[1].Disk || stored[0].Disk == 0 ||
		stored[0].Used == 0 || stored[0].Used > stored[0].Total || !strings.Contains(got, `"trash":8`) {
		t.Errorf("%+v %v %s", stored, err, got)
	}
	files(t, dir, map[string]string{"A/.pinprotected": ""})

	if _, got := p.do(t, "scan", map[string]any{"root": "A"}); !strings.Contains(got, `"locked":true`) {
		t.Error(got)
	}
}
