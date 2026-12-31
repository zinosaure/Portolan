package main

import (
	"errors"
	"io/fs"
	"mime"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

// Folder is a place under one of the roots mounted in base. os.Root keeps every access inside it,
// symbolic links and ".." included.
type Folder struct {
	Root string `json:"root"`
	Dir  string `json:"dir"`
}

type Folders struct {
	base     string // folders the phone may change
	readOnly string // folders it may only look at
	reserve  uint64 // free space no download may eat into
	part     uint64 // which is never more than one in so many of the disk
	host     map[string]string
	own      []os.FileInfo // what Portolan keeps for itself, never shown whatever its name
	opened   bool          // the protected folders too: a one-time code was given
	all      bool          // the hidden files can be reached: the owner allows it, see hides

	guest  bool // for a friend: its places are these, see shares.go
	shares []Share

	bin   string            // the trash of all, see trash.go. Empty when each place has its own
	inner map[string]string // the places it is in, and its name there
}

// as gives the folders to someone who gave a one-time code, or did not.
func (f *Folders) as(opened bool) *Folders {
	other := *f
	other.opened = opened

	return &other
}

// hostPaths reads "Home=/home/me,Disk=/mnt/disk": where the places are on the machine itself, since the
// container only sees its own paths.
func hostPaths(list string) map[string]string {
	paths := map[string]string{}

	for _, one := range strings.Split(list, ",") {
		if name, at, found := strings.Cut(strings.TrimSpace(one), "="); found {
			paths[name] = at
		}
	}

	return paths
}

const writable = 2 // W_OK

// What is hidden stays so, unless the owner allows it with PORTOLAN_HIDDEN. Even then, these are never shown: folders and files whose only use is to
// hold keys and passwords, and the commands that were typed, which often have some in them. The list cannot be complete, docs/folders.md says how to
// cover the rest.
var keys = []string{".ssh", ".gnupg", ".pki", ".password-store", ".aws", ".azure", ".kube", ".docker", ".android", ".mozilla", ".thunderbird",
	".env", ".netrc", ".pgpass", ".my.cnf", ".git-credentials", ".claude.json"}

const (
	ourMark  = ".portolan" // begins the names we hide: the trash, what waits to be sent
	commands = "_history"  // ends .bash_history, .zsh_history, .python_history...
)

// hides says which names are refused.
func (f *Folders) hides(name string) bool {
	return hidden(name) && (!f.all || strings.Trim(name, ".") == "" || name == marker || strings.HasPrefix(name, ourMark) || strings.HasSuffix(name, commands) ||
		slices.Contains(keys, name))
}

// keeps takes a folder of Portolan itself: if it is inside one that is shared, nobody sees it there.
func (f *Folders) keeps(dir string) {
	if info, err := os.Stat(dir); err == nil {
		f.own = append(f.own, info)
	}
}

func (f *Folders) isOwn(info fs.FileInfo) bool {
	return info.IsDir() && slices.ContainsFunc(f.own, func(one os.FileInfo) bool { return os.SameFile(one, info) })
}

type RootInfo struct {
	Name string `json:"name"`
	Free uint64 `json:"free"` // what a download may use
}

var errUnknownFolder = errors.New("unknown folder")

// open gives a folder that may be written to, openAny one to look at.
func (f *Folders) open(root string) (*os.Root, error) {
	if f.guest {
		return f.shared(root, true)
	}
	r, err := openIn(f.base, root)
	if err != nil {
		if other, err := openIn(f.readOnly, root); err == nil {
			other.Close()

			return nil, errors.New("read-only folder")
		}
	}

	return r, err
}

func (f *Folders) openAny(root string) (*os.Root, error) {
	if f.guest {
		return f.shared(root, false)
	}

	if r, err := openIn(f.base, root); err == nil {
		return r, nil
	}

	return openIn(f.readOnly, root)
}

func openIn(base, root string) (*os.Root, error) {
	if base == "" || root == "" || strings.HasPrefix(root, ".") || filepath.Base(root) != root {
		return nil, errUnknownFolder
	}
	r, err := os.OpenRoot(filepath.Join(base, root))
	if err != nil {
		return nil, errUnknownFolder
	}

	return r, nil
}

func clean(dir string) string {
	if dir = strings.Trim(dir, "/"); dir == "" {
		return "."
	}

	return dir
}

// A path is only words: links can make it lead anywhere in its place, and can change between two looks at it.
// So a folder or a file is opened first, and where it really is gets checked then, on what was opened. Every
// operation goes through reach, ready, openFile or exactly.

func realPath(file *os.File) (string, error) {
	return os.Readlink("/proc/self/fd/" + strconv.Itoa(int(file.Fd())))
}

func realRoot(root *os.Root) (string, error) {
	top, err := root.Open(".")
	if err != nil {
		return "", err
	}
	defer top.Close()

	return realPath(top)
}

// allowed refuses what is hidden, what is ours, and what is behind a one-time code unless it was given.
func (f *Folders) allowed(base, real string) error {
	below, inside := strings.CutPrefix(real, base)
	if !inside || below != "" && below[0] != '/' && base != "/" {
		return errUnknownFolder
	}

	for _, part := range strings.Split(below, "/") {
		if f.hides(part) {
			return errUnknownFolder
		}
	}

	if top, _, _ := strings.Cut(strings.TrimPrefix(below, "/"), "/"); filepath.Dir(base) == f.base && f.isBin(filepath.Base(base), top) {
		return errUnknownFolder
	}

	locked := false

	for at := real; ; at = filepath.Dir(at) {
		if info, err := os.Lstat(at); err == nil && f.isOwn(info) {
			return errUnknownFolder
		}

		if !f.opened && !locked {
			_, err := os.Lstat(filepath.Join(at, marker))
			locked = err == nil
		}

		if at == base {
			break
		}
	}

	switch {
	case locked && f.guest:
		return errUnknownFolder
	case locked:
		return errLocked
	}

	return nil
}

// into opens a folder below another.
func (f *Folders) into(root *os.Root, dir string) (*os.Root, error) {
	base, err := realRoot(root)
	if err != nil {
		return nil, err
	}
	found, err := root.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	real, err := realRoot(found)
	if err == nil {
		err = f.allowed(base, real)
	}
	if err != nil {
		found.Close()

		return nil, err
	}

	return found, nil
}

// reach opens a folder to change what is in it, or only to look.
func (f *Folders) reach(place, dir string, change bool) (*os.Root, error) {
	dir, err := f.visible(dir)
	if err != nil {
		return nil, err
	}
	open := f.openAny

	if change {
		open = f.open
	}
	root, err := open(place)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	return f.into(root, dir)
}

// ready is reach for a folder to fill, made if it is not there.
func (f *Folders) ready(place, dir string) (*os.Root, error) {
	dir, err := f.visible(dir)
	if err != nil {
		return nil, err
	}
	root, err := f.open(place)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	for there := dir; ; there = path.Dir(there) { // the nearest folder that exists
		found, err := f.into(root, there)
		if err == nil && there == dir {
			return found, nil
		}

		if err == nil {
			defer found.Close()
			missing := strings.TrimPrefix(dir, there+"/")

			if err := found.MkdirAll(missing, 0o755); err != nil {
				return nil, errors.New("the folder cannot be created")
			}

			return f.into(found, missing)
		}

		if !errors.Is(err, fs.ErrNotExist) || there == "." {
			return nil, err
		}
	}
}

// openFile opens a file to read it.
func (f *Folders) openFile(place, name string) (*os.File, error) {
	unreadable := errors.New("unreadable file")
	root, err := f.openAny(place)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	base, err := realRoot(root)
	if err != nil {
		return nil, unreadable
	}
	// Without NONBLOCK, opening a pipe would wait for ever.
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, unreadable
	}
	real, err := realPath(file)
	if err == nil {
		err = f.allowed(base, real)
	}

	if info, failed := file.Stat(); err == nil && (failed != nil || !info.Mode().IsRegular()) {
		err = unreadable
	}
	if err != nil {
		file.Close()

		return nil, err
	}

	return file, nil
}

// exactly opens what must be where its name says: a link put there meanwhile is refused. Nothing may be written
// before it returns, so it takes no flag that empties the file.
func exactly(root *os.Root, name string, flag int, mode fs.FileMode) (*os.File, error) {
	base, err := realRoot(root)
	if err != nil {
		return nil, err
	}
	file, err := root.OpenFile(name, flag|syscall.O_NONBLOCK, mode)
	if err != nil {
		return nil, err
	}

	if real, err := realPath(file); err != nil || real != filepath.Join(base, name) {
		file.Close()

		return nil, errMoved
	}

	return file, nil
}

var errMoved = errors.New("something was moved meanwhile")

func (f *Folders) Roots() ([]RootInfo, error) {
	entries, err := os.ReadDir(f.base)
	roots := []RootInfo{}

	for _, e := range entries {
		// Left out when missing on the host: Docker then made an empty folder that belongs to root.
		if e.IsDir() && syscall.Access(filepath.Join(f.base, e.Name()), writable) == nil {
			roots = append(roots, RootInfo{e.Name(), f.Free(e.Name())})
		}
	}

	return roots, err
}

func (f *Folders) Free(root string) uint64 {
	if s, err := f.share(root); f.guest {
		if err != nil {
			return 0
		}
		root = s.Root
	}

	return f.left(filepath.Join(f.base, root))
}

func (f *Folders) left(dir string) uint64 {
	var s syscall.Statfs_t

	if syscall.Statfs(dir, &s) != nil {
		return 0
	}
	free := s.Bavail * uint64(s.Bsize)

	reserve := f.reserve

	if f.part > 0 {
		reserve = min(reserve, s.Blocks*uint64(s.Bsize)/f.part)
	}

	return free - min(free, reserve)
}

// List gives the folders in a folder, the hidden ones only when they are asked for.
func (f *Folders) List(at Folder, v View) ([]string, error) {
	root, err := f.reach(at.Root, at.Dir, false)
	if err != nil {
		return nil, explain(err)
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, errors.New("unreadable folder")
	}
	names := []string{}

	for _, e := range entries {
		if e.IsDir() && !f.leaves(at.Root, path.Join(at.Dir, e.Name()), e, v) {
			names = append(names, e.Name())
		}
	}

	return names, nil
}

func (f *Folders) Make(at Folder) error {
	root, err := f.ready(at.Root, at.Dir)
	if err != nil {
		return explain(err)
	}

	return root.Close()
}

// fileName picks a safe name: the one asked for, else the site's, else the end of the address.
func fileName(asked, disposition, address string) string {
	name := asked
	if name == "" {
		if _, params, err := mime.ParseMediaType(disposition); err == nil {
			name = params["filename"]
		}
	}

	if name == "" {
		if u, err := url.Parse(address); err == nil {
			name = u.Path
		}
	}
	name = path.Base(strings.ReplaceAll(strings.ToValidUTF8(name, "_"), `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || strings.ContainsRune(`:*?"<>|`, r) {
			return '_'
		}

		return r
	}, name)
	if name = strings.TrimLeft(strings.TrimSpace(name), "."); name == "" || name == "/" {
		return "download"
	}
	// ext4 stops at 255 bytes; the rest is for " (2)" and ".<id>.part".
	if extension := path.Ext(name); len(name) > 200 {
		if len(extension) > 20 {
			extension = ""
		}
		name = name[:200-len(extension)]

		for !utf8.ValidString(name) {
			name = name[:len(name)-1]
		}
		name += extension
	}

	return name
}
