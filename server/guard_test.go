package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// Every way to reach a protected folder, first without a code, then with one.
func TestProtectedFolder(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/vault/.pinprotected": "", "A/vault/deep/secret.txt": "s", "A/vault/film.mkv": "f",
		"A/around/vault2/.pinprotected": "", "A/around/vault2/key": "k", "A/open.txt": "o", "B/x": "x", "A/.portolan-trash/x": ""})
	os.Symlink("vault/deep", dir+"/A/shortcut")
	os.Symlink("vault/deep/secret.txt", dir+"/A/link.txt")
	f := &Folders{base: dir}
	p := newPhone(t, f)
	before := tree(t, dir)
	reach := map[string]map[string]any{
		"browse":        {"root": "A", "dir": "vault"},
		"browse deep":   {"root": "A", "dir": "vault/deep"},
		"browse link":   {"root": "A", "dir": "shortcut"},
		"folders":       {"root": "A", "dir": "vault"},
		"search":        {"root": "A", "dir": "vault", "query": "secret"},
		"read":          {"root": "A", "dir": "vault/deep", "name": "secret.txt"},
		"read link":     {"root": "A", "dir": "", "name": "link.txt"},
		"read through":  {"root": "A", "dir": "shortcut", "name": "secret.txt"},
		"probe":         {"root": "A", "dir": "vault", "name": "film.mkv"},
		"convert":       {"root": "A", "dir": "vault", "name": "film.mkv"},
		"mkdir":         {"root": "A", "dir": "vault/new/deeper"},
		"write":         {"root": "A", "dir": "vault", "name": "n", "upload": "0123456789ab", "size": 0},
		"rename":        {"root": "A", "dir": "", "name": "vault", "to": "x"},
		"rename around": {"root": "A", "dir": "", "name": "around", "to": "x"},
		"trash":         {"root": "A", "items": []Item{{"", "vault"}}},
		"trash around":  {"root": "A", "items": []Item{{"", "open.txt"}, {"", "around"}}},
		"copy":          {"root": "A", "items": []Item{{"vault/deep", "secret.txt"}}, "toRoot": "B", "toDir": ""},
		"copy around":   {"root": "A", "items": []Item{{"", "around"}}, "toRoot": "B", "toDir": ""},
		"move into":     {"root": "A", "items": []Item{{"", "open.txt"}}, "toRoot": "A", "toDir": "vault"},
		"add":           {"root": "A", "dir": "vault", "url": "http://example.com/x"},
		"addall":        {"root": "A", "dir": "vault", "orders": []Order{{URL: "http://example.com/x"}}},
		"unprotect":     {"root": "A", "dir": "vault"},
		"addapp":        {"root": "A", "dir": "vault", "name": "tool.exe"},
		"addapp around": {"root": "A", "dir": "around", "name": "tool.exe", "whole": true},
		"addapp above":  {"root": "A", "dir": "around/bin", "name": "tool.exe", "whole": true},
	}

	for name, request := range reach {
		code, got := p.do(t, strings.Fields(name)[0], request)

		if strings.HasPrefix(name, "read") { // framed
			got = got[4:]
		}

		if code != 200 || !strings.Contains(got, `"locked":true`) {
			t.Errorf("%s: %s", name, got)
		}
	}
	expect(t, dir, before)

	// What is around stays usable, and says what is locked.
	_, got := p.do(t, "browse", map[string]any{"root": "A"})
	if !strings.Contains(got, `"name":"vault"`) || strings.Count(got, `"locked":true`) != 3 { // and the two links to it
		t.Error(got)
	}

	if _, got := p.do(t, "search", map[string]any{"root": "A", "query": "e"}); strings.Contains(got, "key") || strings.Contains(got, "secret") {
		t.Error("search looked inside: " + got)
	}

	if _, got := p.do(t, "unlock", map[string]any{"code": "000000"}); !strings.Contains(got, "wrong") {
		t.Error(got)
	}

	if _, got := p.do(t, "browse", reach["browse"]); !strings.Contains(got, `"locked":true`) {
		t.Error("a wrong code opened it")
	}

	if _, got := p.do(t, "unlock", map[string]any{"code": "123456"}); strings.Contains(got, "error") {
		t.Fatal(got)
	}

	if _, got := p.do(t, "browse", reach["browse"]); !strings.Contains(got, "film.mkv") {
		t.Error(got)
	}

	if _, got := p.do(t, "search", map[string]any{"root": "A", "query": "secret"}); !strings.Contains(got, "secret.txt") {
		t.Error(got)
	}
	p.do(t, "trash", map[string]any{"root": "A", "items": []Item{{"vault/deep", "secret.txt"}}})

	if _, got := p.do(t, "trashed", map[string]any{"root": "A"}); !strings.Contains(got, "secret.txt") {
		t.Error(got)
	}
	p.do(t, "lock", nil)

	if _, got := p.do(t, "trashed", map[string]any{"root": "A"}); strings.Contains(got, "secret.txt") {
		t.Error("the trash tells: " + got)
	}
	all, _ := f.Trashed("A")
	if _, got := p.do(t, "restore", map[string]any{"root": "A", "ids": []string{all[0].ID}}); !strings.Contains(got, "protected") {
		t.Error(got)
	}
}

func TestUnlockLasts(t *testing.T) {
	g := testGuard()
	if g.use("a") {
		t.Fatal("open before any code")
	}
	g.Unlock("a", "123456")

	if !g.use("a") || g.use("b") {
		t.Fatal("the code of one device opened another, or none")
	}
	g.until["a"] = time.Now().Add(-time.Second)
	if g.use("a") {
		t.Fatal("open for ever")
	}
}

func TestProtectAndBack(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"A/d/f": "f"})
	p := newPhone(t, &Folders{base: dir})
	p.do(t, "protect", map[string]any{"root": "A", "dir": "d"})

	if _, got := p.do(t, "browse", map[string]any{"root": "A", "dir": "d"}); !strings.Contains(got, "protected") {
		t.Fatal(got)
	}
	p.do(t, "unlock", map[string]any{"code": "123456"})
	p.do(t, "unprotect", map[string]any{"root": "A", "dir": "d"})
	expect(t, dir, "A/ A/d/ A/d/f=f")
}
