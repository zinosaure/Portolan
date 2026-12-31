package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"crypto/rand"
)

// Nothing here overwrites anything: a name already taken becomes "name (2)".

type Item struct {
	Dir  string `json:"dir"`
	Name string `json:"name"`
}

// Change is the part of a request that modifies files.
type Change struct {
	Items    []Item   `json:"items"`
	To       string   `json:"to"` // new name
	ToRoot   string   `json:"toRoot"`
	ToDir    string   `json:"toDir"`
	IDs      []string `json:"ids"`      // in the trash
	Upload   string   `json:"upload"`   // chosen by the phone, twelve hexadecimal digits
	Size     int64    `json:"size"`     // of the whole upload
	Modified int64    `json:"modified"` // Unix milliseconds, 0 when unknown
	Password string   `json:"password"` // of an archive
	Sure     bool     `json:"sure"`     // the app asked before it deletes for good
}

var identifier = regexp.MustCompile(`^[0-9a-f]{12}$`)

func newID() string {
	id := make([]byte, 6)
	rand.Read(id)

	return hex.EncodeToString(id)
}

// visible refuses the paths the explorer does not show, the trash among them.
func (f *Folders) visible(dir string) (string, error) { return without(dir, f.hides) }

// visible is the same for what is not on this server: nothing hidden goes there, nor comes from there.
func visible(dir string) (string, error) { return without(dir, hidden) }

func without(dir string, hides func(string) bool) (string, error) {
	dir = path.Clean(clean(dir))
	if dir == "." {
		return dir, nil
	}

	for _, part := range strings.Split(dir, "/") {
		if part == "" || hides(part) {
			return "", errUnknownFolder
		}
	}

	return dir, nil
}

func (f *Folders) path(i Item) (string, error) { return i.without(f.hides) }

func (i Item) path() (string, error) { return i.without(hidden) }

func (i Item) without(hides func(string) bool) (string, error) {
	dir, err := without(i.Dir, hides)
	if err != nil {
		return "", err
	}

	if i.Name == "" || hides(i.Name) || path.Base(i.Name) != i.Name {
		return "", errors.New("invalid name")
	}

	return path.Join(dir, i.Name), nil
}

// explain turns the kernel's answer into a sentence for the phone.
func explain(err error) error {
	for cause, text := range map[error]string{
		fs.ErrNotExist: "not found", fs.ErrExist: "this name already exists", fs.ErrPermission: "permission denied",
		syscall.EROFS: "read-only folder", syscall.ENOSPC: "not enough space left on this disk",
		syscall.EINVAL: "a folder cannot go inside itself", syscall.EBUSY: "folder in use by the system",
	} {
		if errors.Is(err, cause) {
			return errors.New(text)
		}
	}

	return err
}

// rename moves within a disk and fails when the new name exists, in one step: checking first would leave time
// for something else to take the name.
func rename(source *os.Root, from string, target *os.Root, to string) error {
	old, err := source.Open(path.Dir(from))
	if err != nil {
		return err
	}
	defer old.Close()
	fresh, err := target.Open(path.Dir(to))
	if err != nil {
		return err
	}
	defer fresh.Close()
	oldName, err := syscall.BytePtrFromString(path.Base(from))
	if err != nil {
		return err
	}
	newName, err := syscall.BytePtrFromString(path.Base(to))
	if err != nil {
		return err
	}
	const renameat2, noReplace = 316, 1 // x86-64
	_, _, code := syscall.Syscall6(renameat2, old.Fd(), uintptr(unsafe.Pointer(oldName)),
		fresh.Fd(), uintptr(unsafe.Pointer(newName)), noReplace, 0)

	if code != 0 {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: code}
	}

	return nil
}

// place moves to the target as "name", or "name (2)" and so on, and says which.
func place(source *os.Root, from string, target *os.Root, name string) (string, error) {
	extension := path.Ext(name)

	if info, err := source.Lstat(from); err == nil && info.IsDir() {
		extension = "" // "Season 1.5" has none
	}
	stem := strings.TrimSuffix(name, extension)

	for i := 1; ; i++ {
		final := name

		if i > 1 {
			final = fmt.Sprintf("%s (%d)%s", stem, i, extension)
		}
		err := rename(source, from, target, final)
		if errors.Is(err, fs.ErrExist) {
			continue
		}

		return final, err
	}
}

// parent opens the folder an item is in.
func (f *Folders) parent(root string, item Item, change bool) (*os.Root, error) {
	name, err := f.path(item)
	if err != nil {
		return nil, err
	}

	if f.isBin(root, name) {
		return nil, errUnknownFolder
	}
	folder, err := f.reach(root, item.Dir, change)
	if err != nil {
		return nil, err
	}

	if info, err := folder.Lstat(item.Name); err == nil && f.isOwn(info) {
		folder.Close()

		return nil, errUnknownFolder
	}

	return folder, nil
}

func (f *Folders) Rename(root string, item Item, to string) (string, error) {
	folder, err := f.parent(root, item, true)
	if err != nil {
		return "", explain(err)
	}
	defer folder.Close()
	name := fileName(to, "", "")

	if f.all && strings.HasPrefix(to, ".") { // the dot is what was asked for
		name = "." + name
	}
	if to == "" || name == item.Name {
		return item.Name, nil
	}

	if f.hides(name) {
		return "", errors.New("invalid name")
	}

	return name, explain(rename(folder, item.Name, folder, name))
}

// Move is the immediate move, within one disk. The error is syscall.EXDEV when it takes a copy: see Manager.Transfer.
func (f *Folders) Move(root string, item Item, to Folder) error {
	from, err := f.parent(root, item, true)
	if err != nil {
		return err
	}
	defer from.Close()
	target, err := f.reach(to.Root, to.Dir, true)
	if err != nil {
		return err
	}
	defer target.Close()
	here, err := from.Stat(".")
	if err != nil {
		return err
	}

	if there, err := target.Stat("."); err != nil || os.SameFile(here, there) {
		return err
	}
	_, err = f.put(from, item.Name, target, item.Name)

	return err
}

// Uploads

// Uploads receives files from the phone piece by piece. The partial file is all the state there is, so
// an upload goes on after a restart.
type Uploads struct {
	mu       sync.Mutex
	finished map[string]string // upload -> final name, for a phone that missed the last answer
}

type Received struct {
	Received int64  `json:"received"` // where to go on from
	Name     string `json:"name,omitempty"`
}

// Write adds a piece. One that does not follow what is there changes nothing: the answer says where to
// resume. A negative offset only asks.
func (u *Uploads) Write(f *Folders, at Folder, name string, offset int64, c Change, piece []byte) (Received, error) {
	name = fileName(name, "", "")
	if !identifier.MatchString(c.Upload) || c.Size < 0 {
		return Received{}, errors.New("invalid upload")
	}
	open := f.ready

	if offset < 0 { // only a question
		open = func(place, dir string) (*os.Root, error) { return f.reach(place, dir, true) }
	}
	root, err := open(at.Root, at.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return Received{}, nil
	}
	if err != nil {
		return Received{}, explain(err)
	}
	defer root.Close()

	u.mu.Lock()
	defer u.mu.Unlock()

	if final, done := u.finished[c.Upload]; done {
		return Received{c.Size, final}, nil
	}
	part := name + "." + c.Upload + ".part"

	if offset < 0 {
		info, err := root.Stat(part)
		if err != nil {
			return Received{}, nil
		}

		return Received{Received: info.Size()}, nil
	}

	if free := f.Free(at.Root); uint64(c.Size-min(offset, c.Size)) > free {
		return Received{}, errors.New("not enough space left on this disk")
	}
	file, err := exactly(root, part, os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return Received{}, explain(err)
	}
	defer file.Close()
	size, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return Received{}, err
	}

	if offset != size || offset+int64(len(piece)) > c.Size {
		return Received{Received: size}, nil
	}

	if _, err := file.Write(piece); err != nil {
		file.Truncate(size)

		return Received{}, explain(err)
	}
	syscall.SyncFileRange(int(file.Fd()), size, int64(len(piece)), syncWrite) // see steady.go

	if size += int64(len(piece)); size < c.Size {
		return Received{Received: size}, nil
	}
	if err := file.Sync(); err != nil {
		return Received{}, explain(err)
	}

	if c.Modified > 0 {
		when := time.UnixMilli(c.Modified)
		root.Chtimes(part, when, when)
	}
	final, err := place(root, part, root, name)
	if err != nil {
		return Received{}, explain(err)
	}

	if len(u.finished) > 1000 {
		clear(u.finished)
	}
	u.finished[c.Upload] = final

	return Received{size, final}, nil
}

// Journal keeps who changed what.
type Journal struct {
	path string
	mu   sync.Mutex
}

func (j *Journal) Write(device, op, detail string, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if info, statErr := os.Stat(j.path); statErr == nil && info.Size() > 5<<20 {
		os.Rename(j.path, j.path+".1")
	}
	file, openErr := os.OpenFile(j.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if openErr != nil {
		return
	}
	defer file.Close()
	result := "ok"
	if err != nil {
		result = err.Error()
	}
	fmt.Fprintf(file, "%s %q %s %q %s\n", time.Now().Format(time.RFC3339), device, op, detail, result)
}

func detail(root string, names ...string) string {
	return filepath.Join(append([]string{root}, names...)...)
}
