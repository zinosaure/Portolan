package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// What is deleted waits in a trash, one list for the owner wherever it is. Each place hides its own, so that nothing leaves its disk
// and deleting takes no time. The owner may also give a folder for it (bin): what is on the same disk goes there, and what no place can
// keep, by a copy that a job does.
const (
	trash     = ".portolan-trash"
	binning   = "trash"
	restoring = "restore"
)

type Trashed struct {
	ID     string    `json:"id"`
	Root   string    `json:"root"`
	Dir    string    `json:"dir"`
	Name   string    `json:"name"`
	Folder bool      `json:"folder"`
	Size   int64     `json:"size"`
	At     time.Time `json:"at"`
	Secret bool      `json:"secret,omitempty"` // it was behind a one-time code
}

// yard is one trash. Each thing in it is alone in a folder that has its number, next to a note that says where it was.
type yard struct {
	*os.Root
	dir   string
	place string // the only one it serves, empty for the one of all
}

func (y yard) box(id string) string  { return path.Join(y.dir, id) }
func (y yard) note(id string) string { return path.Join(y.dir, id+".json") }

// useBin takes the folder given for the trash, if there is one. It may be inside a place: it is hidden there.
func (f *Folders) useBin(dir string) error {
	bin, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}

	if !bin.IsDir() || syscall.Access(dir, writable) != nil {
		return &fs.PathError{Op: "write to", Path: dir, Err: syscall.EACCES}
	}
	f.bin, f.inner, f.own = dir, map[string]string{}, append(f.own, bin)
	places, _ := os.ReadDir(f.base)

	for _, place := range places {
		entries, _ := os.ReadDir(filepath.Join(f.base, place.Name()))

		for _, e := range entries {
			if !e.IsDir() {
				continue
			}

			if found, err := e.Info(); err == nil && os.SameFile(found, bin) {
				f.inner[place.Name()] = e.Name()
			}
		}
	}

	return nil
}

func (f *Folders) isBin(place, name string) bool {
	if s, err := f.share(place); f.guest && err == nil {
		place, name = s.Root, s.behind(name)
	}

	return f.inner[place] != "" && f.inner[place] == path.Clean(name)
}

// yards opens the trash of all, then the one of this place, or of every place when it is empty.
func (f *Folders) yards(place string) (all []yard) {
	if f.bin != "" {
		if r, err := os.OpenRoot(f.bin); err == nil {
			all = append(all, yard{r, ".", ""})
		}
	}
	places := []string{place}

	if place == "" {
		places = nil
		roots, _ := f.Roots()

		for _, one := range roots {
			places = append(places, one.Name)
		}
	}

	for _, one := range places {
		if r, err := f.open(one); err == nil {
			all = append(all, yard{r, trash, one})
		}
	}

	return all
}

func (y yard) list() (all []Trashed) {
	notes, _ := fs.Glob(y.FS(), path.Join(y.dir, "*.json"))

	for _, note := range notes {
		var t Trashed
		data, err := y.ReadFile(note)
		if err != nil || json.Unmarshal(data, &t) != nil || path.Base(note) != t.ID+".json" || !identifier.MatchString(t.ID) {
			continue
		}

		if y.place != "" {
			t.Root = y.place
		}

		// Not one of ours: it would lead out of the trash. What was hidden has its place in the list, wherever the setting is by now.
		if _, err := (&Folders{all: true}).path(Item{t.Dir, t.Name}); err != nil {
			continue
		}

		if _, err := y.Lstat(path.Join(y.box(t.ID), t.Name)); err == nil {
			all = append(all, t)
		}
	}

	return all
}

// Trashed lists what came from this place, or from all when it is empty, the last one first.
func (f *Folders) Trashed(place string) ([]Trashed, error) {
	if place != "" {
		r, err := f.open(place)
		if err != nil {
			return nil, err
		}
		r.Close()
	}
	all := []Trashed{}

	for _, y := range f.yards(place) {
		for _, t := range y.list() {
			if place == "" || t.Root == place {
				all = append(all, t)
			}
		}
		y.Close()
	}
	slices.SortFunc(all, func(a, b Trashed) int { return b.At.Compare(a.At) })

	return all, nil
}

func sizeOf(root *os.Root, name string) (size int64) {
	fs.WalkDir(root.FS(), name, func(_ string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			if info, err := e.Info(); err == nil {
				size += info.Size()
			}
		}

		return nil
	})

	return size
}

// around says whether a folder has one of ours somewhere below.
func (f *Folders) around(root *os.Root, name string) (found bool) {
	if len(f.own) == 0 {
		return false
	}
	fs.WalkDir(root.FS(), name, func(_ string, e fs.DirEntry, err error) error {
		if err != nil || !e.IsDir() {
			return nil
		}

		if info, err := e.Info(); err == nil && f.isOwn(info) {
			found = true

			return fs.SkipAll
		}

		return nil
	})

	return found
}

// describe says what is about to go to the trash. Written down now: the folder it was in may have another name by the time
// someone looks.
func (f *Folders) describe(place string, item Item) (Trashed, error) {
	from, err := f.parent(place, item, true)
	if err != nil {
		return Trashed{}, explain(err)
	}
	defer from.Close()
	info, err := from.Lstat(item.Name)
	if err != nil {
		return Trashed{}, explain(err)
	}
	dir, err := f.visible(item.Dir)
	if err != nil {
		return Trashed{}, err
	}
	if info.IsDir() && f.around(from, item.Name) {
		return Trashed{}, errors.New("Portolan keeps its own data in there: it cannot be deleted from a phone")
	}
	t := Trashed{ID: newID(), Root: place, Dir: strings.TrimPrefix(dir, "."), Name: item.Name, Folder: info.IsDir(), Size: info.Size(), At: time.Now()}

	if t.Secret, err = f.protected(place, path.Join(dir, item.Name)); err != nil {
		return Trashed{}, err
	}
	t.Secret = t.Secret || f.holds(place, path.Join(dir, item.Name))

	if t.Folder {
		t.Size = sizeOf(from, item.Name)
	}

	return t, nil
}

// admit writes the note, and makes the folder: without the note, what is in the trash could not be found again.
func (y yard) admit(t Trashed) error {
	note, err := json.Marshal(t)
	if err != nil {
		return err
	}
	if err := y.MkdirAll(y.box(t.ID), 0o700); err != nil {
		return err
	}

	return y.WriteFile(y.note(t.ID), note, 0o600)
}

// Trash is immediate: what is deleted stays on its disk, in the trash of its place, unless the one of all is on that disk too. When
// that cannot be, for another disk mounted inside a place, nothing is done and the error is syscall.EXDEV: see Manager.Bin.
func (f *Folders) Trash(place string, item Item) error {
	t, err := f.describe(place, item)
	if err != nil {
		return err
	}
	from, err := f.parent(place, item, true)
	if err != nil {
		return explain(err)
	}
	defer from.Close()
	yards := f.yards(place) // the one of all comes first
	defer func() {
		for _, y := range yards {
			y.Close()
		}
	}()

	if f.inner[place] == "" {
		slices.Reverse(yards)
	}
	far := false

	for _, y := range yards {
		if err = f.throw(from, t, y); err == nil {
			return nil
		}
		far = far || errors.Is(err, syscall.EXDEV)
	}

	if far && f.bin != "" {
		return syscall.EXDEV
	}

	return explain(err)
}

func (f *Folders) throw(from *os.Root, t Trashed, y yard) error {
	err := y.admit(t)
	if err == nil {
		var box *os.Root

		if box, err = y.OpenRoot(y.box(t.ID)); err == nil {
			_, err = f.put(from, t.Name, box, t.Name)
			box.Close()
		}
	}
	if err != nil {
		y.Remove(y.note(t.ID))
		y.Remove(y.box(t.ID))
	}

	return err
}

var errNotThere = errors.New("not found")

func (f *Folders) fromTrash(id string, do func(yard, Trashed) error) error {
	if !identifier.MatchString(id) {
		return errNotThere
	}
	yards := f.yards("")
	defer func() {
		for _, y := range yards {
			y.Close()
		}
	}()

	for _, y := range yards {
		all := y.list()

		if i := slices.IndexFunc(all, func(t Trashed) bool { return t.ID == id }); i >= 0 {
			return do(y, all[i])
		}
	}

	return errNotThere
}

// forget is for what is no longer there.
func (y yard) forget(id string) error {
	y.Remove(y.box(id))

	return explain(y.Remove(y.note(id)))
}

// Restore puts it back at once, or answers syscall.EXDEV as Trash does: see Manager.Restore.
func (f *Folders) Restore(id string) error {
	return f.fromTrash(id, func(y yard, t Trashed) error {
		to, err := f.ready(t.Root, t.Dir)
		if err != nil {
			return explain(err)
		}
		defer to.Close()
		box, err := y.OpenRoot(y.box(id))
		if err != nil {
			return explain(err)
		}
		defer box.Close()

		if _, err := f.put(box, t.Name, to, t.Name); errors.Is(err, syscall.EXDEV) {
			return err
		} else if err != nil {
			return explain(err)
		}

		return y.forget(id)
	})
}

// Purge is the only place where something the user can see is really deleted, with the end of a move.
func (f *Folders) Purge(id string) error {
	return f.fromTrash(id, func(y yard, t Trashed) error {
		if err := y.RemoveAll(path.Join(y.box(id), t.Name)); err != nil {
			return explain(err)
		}

		return y.forget(id)
	})
}

// PurgeOld deletes what has waited long enough, except what a job is taking out.
func (f *Folders) PurgeOld(life time.Duration, used func(id string) bool) {
	all, _ := f.Trashed("")

	for _, t := range all {
		if time.Since(t.At) > life && !used(t.ID) {
			f.Purge(t.ID)
		}
	}
}

// openBox opens the folder of one thing in the trash of all, made if it is not there.
func (f *Folders) openBox(id string) (*os.Root, error) {
	bin, err := os.OpenRoot(f.bin)
	if err != nil {
		return nil, explain(err)
	}
	defer bin.Close()
	if err := bin.Mkdir(id, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, explain(err)
	}
	box, err := bin.OpenRoot(id)

	return box, explain(err)
}

// Bin queues the copy to the trash of what is on another disk.
func (m *Manager) Bin(f *Folders, from string, item Item) (Job, error) {
	t, err := f.describe(from, item)
	if err != nil {
		return Job{}, err
	}
	source, err := f.path(item)
	if err != nil {
		return Job{}, err
	}

	return m.enqueue(f, &record{Job: Job{Kind: binning, Name: item.Name, Size: t.Size}, From: from, Source: source, Trashed: &t}), nil
}

// Restore queues the copy back.
func (m *Manager) Restore(f *Folders, id string) (job Job, err error) {
	err = f.fromTrash(id, func(y yard, t Trashed) error {
		if err := f.Make(Folder{t.Root, t.Dir}); err != nil {
			return err
		}
		job = m.enqueue(f, &record{Job: Job{Kind: restoring, Name: t.Name, Folder: Folder{t.Root, t.Dir}, Size: t.Size}, Source: t.Name, Trashed: &t})

		return nil
	})

	return job, err
}

// Holds says whether an unfinished job takes this out of the trash, or puts it there.
func (m *Manager) Holds(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	return slices.ContainsFunc(m.jobs, func(r *record) bool { return r.State != Done && r.Trashed != nil && r.Trashed.ID == id })
}

// noted ends the copy to the trash: from here on it is seen there.
func (f *Folders) noted(t Trashed) error {
	bin, err := os.OpenRoot(f.bin)
	if err != nil {
		return explain(err)
	}
	defer bin.Close()

	return explain(yard{bin, ".", ""}.admit(t))
}

// emptied is the end of a copy back, or of one to the trash that was given up.
func (f *Folders) emptied(id string) {
	if bin, err := os.OpenRoot(f.bin); err == nil {
		defer bin.Close()
		bin.RemoveAll(id)
		bin.Remove(id + ".json")
	}
}
