package main

import (
	"errors"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"
)

// What the owner gives to a friend: folders, each with a right. A friend sees each of them as a place, with nothing above it and nothing
// around it. The same functions as for the phones then serve it, on a Folders whose places are those (guest), so that links, hidden
// files and protected folders are refused in the same way. Protected folders are not even shown.
const (
	reading  = "read"
	adding   = "add"    // and new files, new folders
	changing = "change" // and renaming, deleting
)

var rights = []string{reading, adding, changing} // each has what those before have

type Share struct {
	Name   string `json:"name"` // as the friend sees it
	Folder        // where it is
	Right  string `json:"right"`
}

func (s Share) may(right string) bool {
	return slices.Index(rights, s.Right) >= slices.Index(rights, right)
}

func shareName(name string) string {
	return strings.TrimLeft(strings.ReplaceAll(deviceName(name), "/", "-"), ".")
}

// shareable checks what the owner chose, and gives each a name.
func (f *Folders) shareable(chosen []Share) ([]Share, error) {
	if len(chosen) > mostShares {
		return nil, errors.New("too many folders")
	}
	own, gives := f.as(false), []Share{}

	for _, s := range chosen {
		dir, err := visible(s.Dir)
		if _, here := f.visible(s.Dir); err != nil && here == nil {
			return nil, errors.New("a hidden folder cannot be shared")
		}
		if err != nil {
			return nil, err
		}

		if !slices.Contains(rights, s.Right) {
			return nil, errors.New("unknown right")
		}
		root, err := own.reach(s.Root, dir, s.Right != reading)
		if errors.Is(err, errLocked) {
			return nil, errors.New("a protected folder cannot be shared")
		}
		if err != nil {
			return nil, explain(err)
		}
		root.Close()

		if s.Name == "" {
			if s.Name = path.Base(dir); dir == "." {
				s.Name = s.Root
			}
		}
		s.Dir = strings.TrimPrefix(dir, ".")
		s.Name = free(shareName(s.Name), func(name string) bool {
			return slices.ContainsFunc(gives, func(other Share) bool { return other.Name == name })
		})
		gives = append(gives, s)
	}

	return gives, nil
}

// given is the same folders as a friend may see them.
func (f *Folders) given(shares []Share) *Folders {
	other := f.as(false)
	other.guest, other.shares, other.all = true, shares, false

	return other
}

func (f *Folders) share(name string) (Share, error) {
	if i := slices.IndexFunc(f.shares, func(s Share) bool { return s.Name == name }); i >= 0 {
		return f.shares[i], nil
	}

	return Share{}, errUnknownFolder
}

// shared opens the folder that a share is.
func (f *Folders) shared(name string, change bool) (*os.Root, error) {
	s, err := f.share(name)
	if err != nil {
		return nil, err
	}

	if change && !s.may(adding) {
		return nil, errors.New("read-only folder")
	}
	own := *f
	own.guest = false
	root, err := own.reach(s.Root, s.Dir, change)
	if errors.Is(err, errLocked) { // it was protected since
		return nil, errUnknownFolder
	}

	return root, err
}

// behind says where something in a share really is.
func (s Share) behind(dir string) string { return path.Join(s.Dir, dir) }

// needed is the right that each operation takes. What is not here is refused.
var needed = map[string]string{"browse": reading, "search": reading, "read": reading, "info": reading, "probe": reading, "convert": reading,
	"mkdir": adding, "write": adding, "rename": changing, "trash": changing}

// serveFriend does what the server of a friend asks, within what it was given.
func (api *API) serveFriend(who Friend, r Request) (any, error) {
	name := friendMark + who.Name

	switch r.Op {
	case "hello":
		if told := toldAddress(r.Address); told != who.Told {
			api.friends.edit(who.ID, func(one *Friend) { one.Told = told })
		}

		return api.friends.self(who.Gives), nil
	case "leave":
		err := api.friends.remove(who.ID)
		api.journal.Write(name, r.Op, "", err)

		return nil, err
	case "segment":
		return api.guests.Segment(r.Convert, int(r.Offset))
	case "stop":
		api.guests.Stop(r.Convert)

		return nil, nil
	}
	folders := api.folders.given(who.Gives)
	share, err := folders.share(r.Root)
	if err != nil {
		return nil, err
	}
	right, known := needed[r.Op]

	if !known {
		return nil, errors.New("unknown operation")
	}

	if !share.may(right) {
		return nil, errors.New("this friend does not allow it")
	}

	for _, t := range r.touched() {
		if _, err := folders.protected(t.Root, t.Dir); err != nil {
			return nil, err
		}

		if t.whole && folders.holds(t.Root, t.Dir) {
			return nil, errors.New("this folder holds a protected one")
		}
	}

	switch r.Op {
	case "browse":
		return folders.Browse(r.Folder, r.View)
	case "search":
		return folders.Search(r.Folder, r.View)
	case "read":
		if r.Offset == 0 && api.friends.first(who.ID+"|"+detail(r.Root, r.Dir, r.Name)) {
			api.journal.Write(name, r.Op, detail(share.Root, share.behind(r.Dir), r.Name), nil)
		}

		return folders.Read(r.Folder, r.Name, r.View)
	case "info":
		paths := []string{}

		for _, t := range r.touched() {
			paths = append(paths, path.Clean(clean(t.Dir)))
		}
		found, err := folders.Properties(r.Root, paths)
		found.Link = "" // where it leads is none of their business

		return found, err
	case "probe":
		return api.guests.Probe(folders, r.Folder, r.Name)
	case "convert":
		return api.guests.Start(folders, r.Folder, r.Name, r.Height, r.Audio)
	case "mkdir":
		err := folders.Make(r.Folder)
		api.journal.Write(name, r.Op, detail(share.Root, share.behind(r.Dir)), err)

		return nil, err
	case "write":
		received, err := api.uploads.Write(folders, r.Folder, r.Name, r.Offset, r.Change, r.piece)
		if received.Name != "" || err != nil {
			api.journal.Write(name, "upload", detail(share.Root, share.behind(r.Dir), r.Name), err)
		}

		return received, err
	case "rename":
		if err := api.idle(share.Root, Item{share.behind(r.Dir), r.Name}); err != nil {
			return nil, err
		}
		to, err := folders.Rename(r.Root, Item{r.Dir, r.Name}, r.To)
		api.journal.Write(name, r.Op, detail(share.Root, share.behind(r.Dir), r.Name)+" -> "+to, err)

		return map[string]string{"name": to}, err
	}
	// To the trash, where the owner finds it: with the names of the owner, once it is sure that it is inside the share.
	device := Device{Name: name}

	return api.each(device, r, r.Items, func(i Item) string { return detail(share.Root, share.behind(i.Dir), i.Name) }, func(i Item) (string, error) {
		inside, err := folders.parent(r.Root, i, true)
		if err != nil {
			return "", explain(err)
		}
		inside.Close()
		real := Item{share.behind(i.Dir), i.Name}

		if err := api.idle(share.Root, real); err != nil {
			return "", err
		}
		own := api.folders.as(false)

		if err := own.Trash(share.Root, real); !errors.Is(err, syscall.EXDEV) {
			return "", err
		}
		_, err = api.manager.Bin(own, share.Root, real)

		return "", err // the job is the owner's
	})
}

// first is for the journal: a film is read in many pieces, from the beginning more than once.
func (f *Friends) first(what string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	for one, at := range f.noted {
		if time.Since(at) > time.Hour {
			delete(f.noted, one)
		}
	}
	_, known := f.noted[what]
	f.noted[what] = time.Now()

	return !known
}
