package main

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// house has the programs of this container: the one that its image is made for, or all those that are put in a folder.
type house struct {
	ctx           context.Context
	name, kind    string
	command       string
	folder, holds string // what it holds: "appimage" or "windows"
	idle          time.Duration

	mu     sync.Mutex
	stages map[string]*stage
}

// program is one of them. Its identifier is its name in the folder.
type program struct{ id, name, path string }

type about struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind,omitempty"`
	Running bool   `json:"running"`
	Watched bool   `json:"watched"`
}

var errNoProgram = errors.New("no such program")

func (h *house) programs() []program {
	if h.folder == "" {
		return []program{{name: h.name}}
	}
	inside, _ := os.ReadDir(h.folder)
	all := []program{}

	for _, one := range inside {
		if strings.HasPrefix(one.Name(), ".") || strings.HasSuffix(one.Name(), ".part") { // the server is still writing it
			continue
		}
		path := filepath.Join(h.folder, one.Name())

		if h.holds == "windows" {
			path = windowsProgram(path)
		} else if !strings.EqualFold(filepath.Ext(path), ".appimage") {
			path = ""
		}

		if path != "" {
			all = append(all, program{one.Name(), called(one.Name()), path})
		}
	}

	return all
}

var (
	architecture = regexp.MustCompile(`(?i)[-_. ](x86[-_]64|amd64|x64|win64|win32|64bit|linux64|linux)\b.*$`)
	version      = regexp.MustCompile(`[-_ ]v?\d.*$`)
	around       = regexp.MustCompile(`(?i)(unins|setup|install|crash|report|update|helper|handler|redist|launcher)`)
)

// called makes a name out of that of a file: "krita-6.0.5-x86_64.AppImage" is "Krita".
func called(file string) string {
	name := file

	if ext := strings.ToLower(filepath.Ext(file)); ext == ".appimage" || ext == ".exe" {
		name = file[:len(file)-len(ext)]
	}

	for _, end := range []*regexp.Regexp{architecture, version} {
		if cut := end.ReplaceAllString(name, ""); cut != "" {
			name = cut
		}
	}
	name = strings.TrimSpace(strings.ReplaceAll(name, "_", " "))
	first, size := utf8.DecodeRuneInString(name)

	return string(unicode.ToUpper(first)) + name[size:]
}

// chosen is the program of a folder that was picked on the phone. The server leaves a note there that says which, see server/apps.go. Nothing outside of the
// folder can be opened that way.
func chosen(folder string) string {
	note, err := os.ReadFile(filepath.Join(folder, ".portolan-program"))
	if err != nil {
		return ""
	}
	inside, err := os.OpenRoot(folder)
	if err != nil {
		return ""
	}
	defer inside.Close()

	if info, err := inside.Stat(string(note)); err != nil || !info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(string(note)), ".exe") {
		return ""
	}

	return filepath.Join(folder, string(note))
}

// windowsProgram is what begins there: the file itself, or in a folder the program that was chosen. Without a note about it, the one that has the name of the
// folder, else the largest that is not an accessory.
func windowsProgram(path string) string {
	if one := chosen(path); one != "" {
		return one
	}
	type candidate struct {
		path  string
		score int64
	}
	found, own := []candidate{}, strings.ToLower(called(filepath.Base(path)))
	filepath.WalkDir(path, func(at string, one fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		below, _ := filepath.Rel(path, at)

		if one.IsDir() {
			if strings.Count(below, string(filepath.Separator)) >= 3 {
				return fs.SkipDir
			}

			return nil
		}
		info, err := one.Info()

		if err != nil || !info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(at), ".exe") {
			return nil
		}
		name := strings.ToLower(called(one.Name()))
		score := min(info.Size(), 1<<40)

		if around.MatchString(name) && at != path {
			score -= 1 << 41
		}

		if name == own {
			score += 1 << 42
		}
		found = append(found, candidate{at, score})

		return nil
	})

	if len(found) == 0 {
		return ""
	}

	return slices.MaxFunc(found, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(a.score, b.score), cmp.Compare(len(b.path), len(a.path)), strings.Compare(b.path, a.path))
	}).path
}

func (h *house) about() []about {
	h.mu.Lock()
	defer h.mu.Unlock()
	all := []about{}

	for _, one := range h.programs() {
		a := about{ID: one.id, Name: one.name, Kind: h.kind}

		if s := h.stages[one.id]; s != nil {
			s.mu.Lock()
			a.Running, a.Watched = s.playing != nil, s.viewer != nil
			s.mu.Unlock()
		}
		all = append(all, a)
	}

	return all
}

// screen is a number that no other program has.
func (h *house) screen() int {
	for number := firstScreen; ; number++ {
		taken := false

		for _, s := range h.stages {
			taken = taken || s.number == number
		}

		if !taken {
			return number
		}
	}
}

func (h *house) stage(id string) (*stage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for _, one := range h.programs() {
		if one.id != id {
			continue
		}
		s := h.stages[id]

		if s == nil {
			s = &stage{ctx: h.ctx, number: h.screen(), command: h.command, idle: h.idle}
			h.stages[id] = s
		}
		s.name, s.program = one.name, one // it may have been brought up to date

		return s, nil
	}

	if s := h.stages[id]; s != nil { // taken away while it is open: it can still be closed
		return s, nil
	}

	return nil, errNoProgram
}

// remove takes a program away, and what it kept: all that has its name beside the folder of the programs, unpacked files or a disk C:.
func (h *house) remove(id string) error {
	s, err := h.stage(id)
	if err != nil || h.folder == "" {
		return errNoProgram
	}
	s.close()
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.stages, id)
	kept, _ := filepath.Glob(filepath.Join(filepath.Dir(h.folder), "*"))

	for _, folder := range kept {
		if name := filepath.Base(folder); name != "home" && name != "homes" && name != "proton" {
			err = errors.Join(err, os.RemoveAll(filepath.Join(folder, id)))
		}
	}
	// In a home of its own, the settings are what is hidden. What someone saved beside them stays.
	home := filepath.Join(filepath.Dir(h.folder), "homes", id)
	inside, _ := os.ReadDir(home)

	for _, one := range inside {
		if strings.HasPrefix(one.Name(), ".") {
			err = errors.Join(err, os.RemoveAll(filepath.Join(home, one.Name())))
		}
	}
	os.Remove(home) // when nothing is left there

	return err
}

func (h *house) close() {
	h.mu.Lock()
	all := h.stages
	h.mu.Unlock()
	var waiting sync.WaitGroup

	for _, s := range all {
		waiting.Go(s.close)
	}
	waiting.Wait()
}
