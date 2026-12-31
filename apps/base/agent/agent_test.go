package main

import (
	"bufio"
	"bytes"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestRoom(t *testing.T) {
	for _, one := range []struct {
		wide, high int
		grow       float64
	}{
		{0, 0, 1}, {1080, 2340, 1}, {1090, 100, 1.125}, {1620, 0, 1.5}, {500, 2400, 1.125},
		{9000, 0, 4096. / 2340}, // never more than the screen can be
	} {
		if got := room(1080, 2340, one.wide, one.high); got != one.grow {
			t.Errorf("for %dx%d: %v, not %v", one.wide, one.high, got, one.grow)
		}
	}
}

func TestLettersHaveTheNamesOfX11(t *testing.T) {
	for letter, wanted := range map[rune]uint32{'a': 'a', 'é': 0xe9, '\n': 0xff0d, '€': 0x010020ac, '日': 0x010065e5} {
		if got := name(letter); got != wanted {
			t.Errorf("%q: %x, not %x", letter, got, wanted)
		}
	}
}

func TestPictureOutOfItsFile(t *testing.T) {
	file := append([]byte("FLV\x01\x01\x00\x00\x00\x09\x00\x00\x00\x00"), 9, 0, 0, 3, 0, 0, 0, 0, 0, 0, 0, 'a', 'b', 'c', 0, 0, 0, 14)
	kind, body, err := flvTag(bufio.NewReader(bytes.NewReader(file)))

	if err != nil || kind != flvVideo || string(body) != "abc" {
		t.Fatal(kind, body, err)
	}

	if got := inFile([]byte{0, 0, 0, 2, 7, 8, 0, 0, 0, 1, 9}); !bytes.Equal(got, []byte{0, 0, 0, 1, 7, 8, 0, 0, 0, 1, 9}) {
		t.Fatal(got)
	}

	if got := inFile([]byte{0, 0, 9, 9, 1}); len(got) != 0 { // cut short
		t.Fatal(got)
	}
	box := []byte{1, 66, 0, 30, 255, 0xe1, 0, 2, 0x67, 1, 1, 0, 1, 0x68}

	if got := parameters(box); !bytes.Equal(got, []byte{0, 0, 0, 1, 0x67, 1, 0, 0, 0, 1, 0x68}) {
		t.Fatal(got)
	}
}

func TestProgramsAreFoundInTheirFolder(t *testing.T) {
	for file, wanted := range map[string]string{"krita-6.0.5-x86_64.AppImage": "Krita", "LibreOffice-fresh.basic-x86_64.AppImage": "LibreOffice-fresh.basic", "Audacity": "Audacity",
		"Godot_v4.7.2-stable_win64.exe": "Godot", "7zFM.exe": "7zFM", "été.AppImage": "Été"} {
		if got := called(file); got != wanted {
			t.Errorf("%s: %q, not %q", file, got, wanted)
		}
	}
	folder := filepath.Join(t.TempDir(), "program")
	put := func(name string, size int) {
		t.Helper()
		path := filepath.Join(folder, name)
		os.MkdirAll(filepath.Dir(path), 0o700)

		if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("Audacity/crashreporter.exe", 90)
	put("Audacity/Audacity.exe", 10)
	put("Editor 2/bin/ed.exe", 10)
	put("Editor 2/uninstall.exe", 90)
	put("alone.exe", 1)
	put("notes.txt", 1)
	put("Empty/readme.txt", 1)
	put(".hidden.exe", 1)
	h := &house{folder: folder, holds: "windows", stages: map[string]*stage{}}
	got := []string{}

	for _, one := range h.programs() {
		below, _ := filepath.Rel(folder, one.path)
		got = append(got, one.name+"="+below)
	}

	if wanted := []string{"Audacity=Audacity/Audacity.exe", "Editor=Editor 2/bin/ed.exe", "Alone=alone.exe"}; !slices.Equal(got, wanted) {
		t.Fatal(got)
	}

	if _, err := h.stage("../agent"); err == nil {
		t.Fatal("a program that is not in the folder")
	}
	one, _ := h.stage("alone.exe")
	other, _ := h.stage("Audacity")

	if one.number == other.number {
		t.Fatal("two programs on the same screen")
	}
	put("../wine/alone.exe/drive_c/kept", 1)
	put("../homes/alone.exe/.config/kept", 1)
	put("../homes/alone.exe/letter.odt", 1)

	if err := h.remove("alone.exe"); err != nil || len(h.programs()) != 2 {
		t.Fatal(err, h.programs())
	}

	if left, _ := filepath.Glob(filepath.Join(folder, "../homes/alone.exe/*")); len(left) != 1 || filepath.Base(left[0]) != "letter.odt" {
		t.Error("only what was saved stays: ", left)
	}

	if left, _ := filepath.Glob(filepath.Join(folder, "../homes/alone.exe/.*")); len(left) != 0 {
		t.Error("its settings stay: ", left)
	}

	if _, err := os.Stat(filepath.Join(folder, "../wine/alone.exe")); err == nil {
		t.Fatal("its disk is still there")
	}

	if h.remove("notes.txt") == nil || h.remove("../wine") == nil || h.remove("") == nil {
		t.Fatal("not a program, and yet")
	}
	put("krita-6.AppImage", 1)
	put("other.AppImage.0123.part", 1)
	h.holds = "appimage"

	if all := h.about(); len(all) != 1 || all[0].Name != "Krita" || all[0].ID != "krita-6.AppImage" || all[0].Running {
		t.Fatal(all)
	}
}

// A folder can have several programs: the one that opens is that of the note of the server, if it is one of them.
func TestChosenProgram(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "Tools")
	os.MkdirAll(filepath.Join(folder, "bin"), 0o700)

	for name, size := range map[string]int{"procexp.exe": 90, "ZoomIt.exe": 10, "bin/Deep.EXE": 1, "readme.txt": 1, "../outside.exe": 1} {
		if err := os.WriteFile(filepath.Join(folder, name), make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	os.Symlink("../outside.exe", filepath.Join(folder, "link.exe"))

	for note, wanted := range map[string]string{"ZoomIt.exe": "ZoomIt.exe", "bin/Deep.EXE": "bin/Deep.EXE",
		// Without a good one, it is guessed.
		"": "procexp.exe", "gone.exe": "procexp.exe", "readme.txt": "procexp.exe", "bin": "procexp.exe", "../outside.exe": "procexp.exe", "link.exe": "procexp.exe",
		filepath.Join(folder, "ZoomIt.exe"): "procexp.exe"} {
		os.WriteFile(filepath.Join(folder, ".portolan-program"), []byte(note), 0o600)

		if got := windowsProgram(folder); got != filepath.Join(folder, wanted) {
			t.Errorf("%q: %s, not %s", note, got, wanted)
		}
	}
	os.Remove(filepath.Join(folder, ".portolan-program"))

	if got := windowsProgram(folder); got != filepath.Join(folder, "procexp.exe") {
		t.Error(got)
	}
}

// The server says to the phone that a program is no longer there, or that it could not be deleted: they are not the same.
func TestTakingAway(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "program")

	for _, name := range []string{"good", "status"} {
		os.MkdirAll(filepath.Join(folder, name), 0o700)
		os.WriteFile(filepath.Join(folder, name, "tool.exe"), nil, 0o600)
	}
	h := &house{folder: folder, holds: "windows", stages: map[string]*stage{}}

	for _, one := range []struct {
		program string
		wanted  int
	}{{"good", 200}, {"good", 404}, {"../program", 404}, {"status", 500}} {
		if one.program == "status" { // what it kept is now a file that nobody can delete, not even root, who runs this in the Dockerfile
			os.Symlink("/proc/self", filepath.Join(folder, "../kept"))
		}
		w := httptest.NewRecorder()
		h.takeAway(w, httptest.NewRequest("POST", "/remove?program="+url.QueryEscape(one.program), nil))

		if w.Code != one.wanted {
			t.Error(one, w.Code, w.Body)
		}
	}
}
