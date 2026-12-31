package main

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync"
	"syscall"
	"time"
)

// A folder holding this file, and everything below it, needs a one-time code. The phone's own lock is
// not enough here: only the phone checks it, while this code is checked by the server.
const (
	marker     = ".pinprotected"
	unlockTime = 10 * time.Minute // since the last use
)

var errLocked = errors.New("protected folder: one-time code required")

// Guard remembers which devices gave a code recently. A restart forgets.
type Guard struct {
	verify func(code string) error

	mu    sync.Mutex
	until map[string]time.Time
}

func (g *Guard) Unlock(device, code string) error {
	if err := g.verify(code); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.until[device] = time.Now().Add(unlockTime)

	return nil
}

func (g *Guard) Lock(device string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.until, device)
}

func (g *Guard) open(device string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()

	return time.Now().Before(g.until[device])
}

// use is open, and starts the ten minutes over.
func (g *Guard) use(device string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !time.Now().Before(g.until[device]) {
		return false
	}
	g.until[device] = time.Now().Add(unlockTime)

	return true
}

// protected says whether a path needs a code, or for one that does not exist yet the folder it would be in. The
// error is for what is never shown.
func (f *Folders) protected(place, name string) (bool, error) {
	root, err := f.openAny(place)
	if err != nil {
		return false, err
	}
	defer root.Close()
	base, err := realRoot(root)
	if err != nil {
		return false, err
	}
	name = path.Clean(clean(name))
	var file *os.File

	for {
		if file, err = root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
			break
		}

		if name == "." || strings.HasPrefix(name, "..") {
			return false, errUnknownFolder
		}
		name = path.Dir(name)
	}
	defer file.Close()
	real, err := realPath(file)
	if err != nil {
		return false, err
	}

	if err = f.as(false).allowed(base, real); errors.Is(err, errLocked) {
		return true, nil
	}

	return false, err
}

// holds says whether something below a folder is protected: taking the folder would take that too.
func (f *Folders) holds(place, name string) (found bool) {
	root, err := f.openAny(place)
	if err != nil {
		return false
	}
	defer root.Close()
	name = path.Clean(clean(name))

	if info, err := root.Lstat(name); err != nil || !info.IsDir() { // a link is taken alone
		return false
	}
	fs.WalkDir(root.FS(), name, func(_ string, e fs.DirEntry, err error) error {
		if err == nil && e.Name() == marker {
			found = true

			return fs.SkipAll
		}

		return nil
	})

	return found
}

// Protect puts the marker, or takes it away.
func (f *Folders) Protect(at Folder, on bool) error {
	root, err := f.reach(at.Root, at.Dir, true)
	if err != nil {
		return explain(err)
	}
	defer root.Close()

	if !on {
		return explain(root.Remove(marker))
	}
	file, err := root.OpenFile(marker, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return explain(err)
	}

	return file.Close()
}

// touch is something a request reaches. Whole when all that is below goes with it.
type touch struct {
	Folder
	whole bool
}

// touched lists them, for the guard to look at. An operation missing here would open the protected folders.
func (r *Request) touched() (all []touch) {
	add := func(whole bool, root string, parts ...string) {
		if isAway(root) { // for the friend to look at
			return
		}
		all = append(all, touch{Folder{root, path.Join(parts...)}, whole})
	}

	switch r.Op {
	case "browse", "folders", "mkdir", "add", "addall", "protect", "unprotect", "search":
		add(false, r.Root, r.Dir)
	case "scan":
		add(false, r.Root)
	case "read", "write", "probe", "convert":
		add(false, r.Root, r.Dir, r.Name)
	case "cast":
		add(false, r.Root, r.Dir, r.Name)

		for _, i := range r.Items { // its subtitles
			add(false, r.Root, i.Dir, i.Name)
		}
	case "rename":
		add(true, r.Root, r.Dir, r.Name)
	case "extract":
		add(false, r.Root, r.Dir, r.Name)
		add(false, r.ToRoot, r.ToDir)
	case "info":
		if len(r.Items) == 0 {
			add(false, r.Root, r.Dir)
		}

		for _, i := range r.Items {
			add(false, r.Root, i.Dir, i.Name)
		}
	case "trash":
		for _, i := range r.Items {
			add(true, r.Root, i.Dir, i.Name)
		}
	case "addapp":
		if r.Whole {
			add(true, r.Root, wholeFolder(r.Dir))
		} else {
			add(false, r.Root, r.Dir, r.Name)
		}
	case "move", "copy", "compress":
		for _, i := range r.Items {
			add(true, r.Root, i.Dir, i.Name)
		}
		add(false, r.ToRoot, r.ToDir)
	}

	return all
}

// check refuses a request that reaches a protected folder without a recent code, or something hidden.
func (api *API) check(device Device, r *Request) error {
	for _, t := range r.touched() {
		if t.Root == "" { // the default place, resolved later
			t.Root = api.defaultRoot
		}
		found, err := api.folders.protected(t.Root, t.Dir)
		if err != nil && t.whole {
			continue // it is refused alone, by the operation, and the others are done
		}
		if err != nil {
			return err
		}

		if !found && t.whole {
			found = api.folders.holds(t.Root, t.Dir)
		}

		if found && !api.guard.use(device.ID) {
			return errLocked
		}
	}

	return nil
}
