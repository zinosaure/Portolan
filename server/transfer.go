package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// From one disk to another, moving is copying, then deleting the original. These jobs share the queue of the downloads.
const (
	copying = "copy"
	moving  = "move"
)

type node struct {
	name string // relative to the item, "." for itself
	info fs.FileInfo
	link string
}

// Transfer queues a copy, or a move to another place.
func (m *Manager) Transfer(f *Folders, from string, item Item, to Folder, kind string) (Job, error) {
	source, err := f.path(item)
	if err != nil {
		return Job{}, err
	}
	target, err := f.visible(to.Dir)
	if err != nil {
		return Job{}, err
	}
	folder, err := f.parent(from, item, kind == moving) // the original of a move has to go
	if err != nil {
		return Job{}, explain(err)
	}
	defer folder.Close()

	if _, err := folder.Lstat(item.Name); err != nil {
		return Job{}, explain(err)
	}

	if from == to.Root && (target == source || strings.HasPrefix(target, source+"/")) {
		return Job{}, errors.New("a folder cannot go inside itself")
	}
	if err := f.Make(to); err != nil {
		return Job{}, err
	}

	return m.enqueue(f, &record{Job: Job{Kind: kind, Name: item.Name, Folder: Folder{to.Root, target}}, From: from, Source: source}), nil
}

// Busy says whether an unfinished job writes at this path, below it, or around it.
func (m *Manager) Busy(root, name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, r := range m.jobs {
		if r.State != Done && r.Root == root && (r.Part == name || strings.HasPrefix(r.Part, name+"/") || strings.HasPrefix(name, r.Part+"/")) {
			return true
		}
	}

	return false
}

// origin opens the folder of what a job reads, and says the name it has there.
func (m *Manager) origin(r *record, source string, change bool) (*os.Root, string, error) {
	if r.Kind == restoring {
		root, err := m.folders.openBox(r.Trashed.ID)

		return root, source, err
	}
	root, err := m.folders.as(r.Opened).reach(r.From, path.Dir(source), change)

	return root, path.Base(source), explain(err)
}

// goal opens the folder a job fills. The names below are relative to it.
func (m *Manager) goal(r *record) (*os.Root, error) {
	if r.Kind == binning {
		return m.folders.openBox(r.Trashed.ID)
	}

	if r.Kind == installing {
		return m.shelf(r.App)
	}

	if r.Stage != "" {
		return m.stage(r)
	}
	root, err := m.folders.as(r.Opened).ready(r.Root, r.Dir)

	return root, explain(err)
}

func (r *record) part() string { return path.Base(r.Part) }

// place gives its name to a copy that is whole, and first the note of what was chosen in it, see apps.go.
func (r *record) place(target *os.Root) (string, error) {
	if r.Chosen != "" {
		note := path.Join(r.part(), chosenNote)

		if err := target.RemoveAll(note); err != nil { // the folder may have come with one, or with a link of that name
			return "", err
		}

		if err := target.WriteFile(note, []byte(r.Chosen), 0o644); err != nil {
			return "", err
		}
	}

	return place(target, r.part(), target, r.Name)
}

// room is what is left where a job writes.
func (m *Manager) room(r *record) uint64 {
	if r.Kind == binning {
		return m.folders.left(m.folders.bin)
	}

	if r.Kind == installing {
		return m.folders.left(filepath.Dir(m.path))
	}

	if r.Stage != "" {
		return m.folders.Free(r.Stage)
	}

	return m.folders.Free(r.Root)
}

func (m *Manager) transfer(ctx context.Context, r *record) (string, error) {
	moves := r.Kind != copying && r.Kind != installing
	source, from, err := m.origin(r, r.Source, moves)
	if err != nil {
		return "", err
	}
	defer source.Close()
	target, err := m.goal(r)
	if err != nil {
		return "", err
	}
	defer target.Close()
	var trusted map[string]footprints

	if r.Placed == "" {
		// The list is made before anything is written, so a copy never finds itself.
		nodes, total, err := m.folders.listTree(source, from, nothing, r.Opened)
		if err != nil {
			return "", explain(err)
		}
		m.resize(r, total)
		if trusted, err = m.copyTree(ctx, r, source, from, target, nodes); err != nil {
			return "", explain(err)
		}
		if err := compare(ctx, source, from, target, r.part(), nodes, trusted, r.checks); err != nil {
			return "", explain(err)
		}
		name, err := r.place(target)
		if err == nil {
			err = settle(target) // its name too, before the original goes
		}
		if err != nil {
			return "", explain(err)
		}

		if r.Kind == binning {
			if err := m.folders.noted(*r.Trashed); err != nil {
				return "", err
			}
		}
		m.mu.Lock()
		r.Placed = name
		m.save() // from here on, a restart must not copy again
		m.mu.Unlock()
	}

	if moves {
		if err := m.folders.removeCopied(ctx, source, from, target, r.Placed, r.Opened, trusted); err != nil {
			return "", explain(err)
		}
	}

	if r.Kind == restoring {
		m.folders.emptied(r.Trashed.ID)
	}

	return r.Placed, nil
}

// nothing is left out of a copy: a hidden file has the same name there, and stays hidden.
func nothing(string) bool { return false }

// listTree takes all that is there but the names that one leaves out, and what Portolan keeps for itself.
func (f *Folders) listTree(root *os.Root, base string, leaves func(name string) bool, opened bool) (nodes []node, total int64, err error) {
	visit := func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if e.Name() == marker && !opened {
			return errLocked
		}

		info, err := root.Lstat(name)
		if err != nil {
			return err
		}

		if name != base && (leaves(e.Name()) || f.isOwn(info)) {
			if e.IsDir() {
				return fs.SkipDir
			}

			return nil
		}
		n := node{name: strings.TrimPrefix(strings.TrimPrefix(name, base), "/"), info: info}
		if n.name == "" {
			n.name = "."
		}

		switch {
		case info.Mode().IsRegular():
			total += info.Size()
		case info.Mode()&fs.ModeSymlink != 0:
			if n.link, err = root.Readlink(name); err != nil {
				return err
			}
		case !info.IsDir():
			return errors.New("special item, it cannot be copied: " + name)
		}
		nodes = append(nodes, n)

		return nil
	}
	// WalkDir follows a link it starts from. The link is what was asked for, not what it leads to.
	info, err := root.Lstat(base)
	if err != nil {
		return nil, 0, err
	}

	if info.Mode()&fs.ModeSymlink != 0 {
		err = visit(base, fs.FileInfoToDirEntry(info), nil)
	} else {
		err = fs.WalkDir(root.FS(), base, visit)
	}

	return nodes, total, err
}

// copyTree says which files it copied from beginning to end, with an original that did not change meanwhile: they are the same, and
// need not be read again.
func (m *Manager) copyTree(ctx context.Context, r *record, source *os.Root, from string, target *os.Root, nodes []node) (map[string]footprints, error) {
	left, trusted := r.Size, map[string]footprints{}

	for _, n := range nodes { // what an earlier attempt already wrote
		if info, err := target.Lstat(path.Join(r.part(), n.name)); err == nil && n.info.Mode().IsRegular() {
			left -= min(info.Size(), n.info.Size())
		}
	}

	if uint64(max(left, 0)) > m.room(r) {
		return nil, errors.New("not enough space left on this disk")
	}
	progress := r.progress()

	for _, n := range nodes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		to := path.Join(r.part(), n.name)
		var err error

		switch {
		case n.info.IsDir():
			if err = target.Mkdir(to, 0o755); errors.Is(err, fs.ErrExist) {
				err = nil
			}
		case n.link != "":
			if err = target.Symlink(n.link, to); errors.Is(err, fs.ErrExist) {
				err = nil
			}
		default:
			var both footprints

			if both, err = copyFile(ctx, source, path.Join(from, n.name), target, to, n.info, progress); both.known() {
				trusted[n.name] = both
			}
		}
		if err != nil {
			return nil, err
		}
	}

	for i := len(nodes) - 1; i >= 0; i-- { // folders last: filling them changes their date
		if nodes[i].info.IsDir() {
			target.Chtimes(path.Join(r.part(), nodes[i].name), nodes[i].info.ModTime(), nodes[i].info.ModTime())
		}
	}

	return trusted, settle(target) // all at once: one file after the other, a folder of small ones took for ever
}

// copyFile goes on from what is there. The footprints are empty when that leaves a doubt about the copy.
func copyFile(ctx context.Context, source *os.Root, from string, target *os.Root, to string, info fs.FileInfo, progress func(int64)) (both footprints, err error) {
	before := printOf(source, from, false)
	in, err := exactly(source, from, os.O_RDONLY, 0)
	if err != nil {
		return both, err
	}
	defer in.Close()
	out, err := exactly(target, to, os.O_WRONLY|os.O_CREATE, info.Mode().Perm()|0o600)
	if err != nil {
		return both, err
	}
	defer out.Close()
	at, err := out.Seek(0, io.SeekEnd)
	if err != nil {
		return both, err
	}

	if at > info.Size() { // another file's leftover
		if err := out.Truncate(0); err != nil {
			return both, err
		}
		at = 0
	}

	if _, err := out.Seek(at, io.SeekStart); err != nil {
		return both, err
	}

	if _, err := in.Seek(at, io.SeekStart); err != nil {
		return both, err
	}
	progress(at)

	if at == 0 && clone(in, out) {
		progress(info.Size())
	} else if err := pour(ctx, in, steadily(out, at), info.Size()-at, progress); err != nil {
		return both, err
	}
	if err := target.Chtimes(to, info.ModTime(), info.ModTime()); err != nil {
		return both, err
	}

	if copied := printOf(target, to, true); at == 0 && before == printOf(source, from, false) && before.size == copied.size {
		both = footprints{before, copied}
	}

	return both, nil
}

var errDifferent = errors.New("the copy differs from the original, which stayed in place")

// footprints say that two files are still those that were copied or compared, without reading them again.
type footprints struct{ original, copied footprint }

type footprint struct {
	size            int64
	modified        time.Time
	device, inode   uint64
	seconds, nanoes int64 // of the last change of any kind, that no program can choose
}

// lastChange is the date of a file, which programs choose, or that of its last change of any kind, which none can, when it is later.
func lastChange(info fs.FileInfo) time.Time {
	if system, known := info.Sys().(*syscall.Stat_t); known {
		if changed := time.Unix(system.Ctim.Sec, system.Ctim.Nsec); changed.After(info.ModTime()) {
			return changed
		}
	}

	return info.ModTime()
}

// printOf is empty when it cannot be known, which is like no other. The copy gets a new name meanwhile, which counts as a change of it.
func printOf(root *os.Root, name string, renamed bool) footprint {
	info, err := root.Lstat(name)
	if err != nil {
		return footprint{}
	}
	system, known := info.Sys().(*syscall.Stat_t)
	if !known {
		return footprint{}
	}
	s := footprint{info.Size(), info.ModTime(), uint64(system.Dev), system.Ino, system.Ctim.Sec, system.Ctim.Nsec}

	if renamed {
		s.seconds, s.nanoes = 0, 0
	}

	return s
}

func printsOf(a *os.Root, nameA string, b *os.Root, nameB string) footprints {
	return footprints{printOf(a, nameA, false), printOf(b, nameB, true)}
}

func (f footprints) known() bool { return f.original != (footprint{}) && f.copied != (footprint{}) }

// same reads both files again from start to end.
func same(ctx context.Context, a *os.Root, nameA string, b *os.Root, nameB string, read func(int64)) error {
	fileA, err := exactly(a, nameA, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer fileA.Close()
	fileB, err := exactly(b, nameB, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer fileB.Close()
	bufferA, bufferB := make([]byte, 1<<20), make([]byte, 1<<20)

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, errA := io.ReadFull(fileA, bufferA)
		o, errB := io.ReadFull(fileB, bufferB)
		if !bytes.Equal(bufferA[:n], bufferB[:o]) {
			return errDifferent
		}
		read(int64(n))
		endA := errors.Is(errA, io.EOF) || errors.Is(errA, io.ErrUnexpectedEOF)
		endB := errors.Is(errB, io.EOF) || errors.Is(errB, io.ErrUnexpectedEOF)
		if endA && endB {
			return nil
		}

		if errA != nil && !endA {
			return errA
		}

		if errB != nil && !endB {
			return errB
		}
	}
}

// compare reads again what an earlier attempt left, which a power cut may have spoiled, and adds it to what is trusted.
func compare(ctx context.Context, source *os.Root, from string, target *os.Root, to string, nodes []node, trusted map[string]footprints, told func(whole int64) func(int64)) error {
	doubtful, whole := []node{}, int64(0)

	for _, n := range nodes {
		if _, known := trusted[n.name]; n.info.Mode().IsRegular() && !known {
			doubtful, whole = append(doubtful, n), whole+n.info.Size()
		}
	}

	if len(doubtful) == 0 {
		return nil
	}
	read := told(whole)

	for _, n := range doubtful {
		// Taken before reading: what changes from here on shows.
		both := printsOf(source, path.Join(from, n.name), target, path.Join(to, n.name))
		if err := same(ctx, source, path.Join(from, n.name), target, path.Join(to, n.name), read); err != nil {
			if errors.Is(err, errDifferent) {
				target.Remove(path.Join(to, n.name)) // so that another try starts it over
			}

			return err
		}

		if both.known() {
			trusted[n.name] = both
		}
	}

	return nil
}

// removeCopied deletes from the original only what is in the copy: both files are still those that were copied or compared, or they are
// compared now. A file added or changed since stays, with the folders that hold it. After an interruption it goes on with what is left.
func (f *Folders) removeCopied(ctx context.Context, source *os.Root, from string, target *os.Root, to string, opened bool, trusted map[string]footprints) error {
	nodes, _, err := f.listTree(source, from, nothing, opened)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	kept := false

	for i := len(nodes) - 1; i >= 0; i-- { // contents before their folder
		if err := ctx.Err(); err != nil {
			return err
		}
		n := nodes[i]
		original, copied := path.Join(from, n.name), path.Join(to, n.name)

		switch {
		case n.info.IsDir():
			if err := source.Remove(original); err != nil {
				kept = true
			}
			continue
		case n.link != "":
			if link, err := target.Readlink(copied); err != nil || link != n.link {
				kept = true
				continue
			}
		default:
			var err error

			if before, known := trusted[n.name]; !known || before != printsOf(source, original, target, copied) {
				err = same(ctx, source, original, target, copied, func(int64) {})
			}

			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				kept = true
				continue
			}
		}
		if err := source.Remove(original); err != nil {
			kept = true
		}
	}

	if kept {
		return errors.New("copied, but some originals have changed or are protected: they stayed in place")
	}

	return nil
}
