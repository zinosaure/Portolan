package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"sync"
	"syscall"
	"time"
)

const scanLife = time.Hour // what went away meanwhile is left out, and the phone can ask for a new one

// Stored is a place with what its trash holds, which takes room until it is emptied.
type Stored struct {
	Place
	Trash int64 `json:"trash"`
}

func (f *Folders) Storage() ([]Stored, error) {
	places, err := f.Places()
	stored := make([]Stored, 0, len(places))

	for _, p := range places {
		s := Stored{Place: p}

		if !p.ReadOnly {
			all, _ := f.Trashed(p.Name)

			for _, t := range all {
				s.Trash += t.Size
			}
		}
		stored = append(stored, s)
	}

	return stored, err
}

// disk measures the disk a folder is on. Used and free do not add up to the total: some of it is kept
// for the system.
func disk(dir string) (id, used, total uint64) {
	var s syscall.Statfs_t
	var info syscall.Stat_t

	if syscall.Statfs(dir, &s) != nil || syscall.Stat(dir, &info) != nil {
		return 0, 0, 0
	}

	return info.Dev, (s.Blocks - s.Bfree) * uint64(s.Bsize), s.Blocks * uint64(s.Bsize)
}

// Scans look for the large files of a place, and for those it holds twice. That takes minutes on a full
// disk, so it goes on by itself and each answer tells what was found so far.
type Scans struct {
	ctx            context.Context
	folders        *Folders
	large, twice   int64 // nothing smaller is worth telling
	mostLarge      int
	mostDuplicates int

	mu  sync.Mutex
	all map[string]*scan
}

type scan struct {
	started time.Time
	cancel  context.CancelFunc

	mu         sync.Mutex
	done       bool
	seen       int
	left       int       // files still to compare, once all were seen
	large      []Entry   // the largest first
	duplicates [][]Entry // where most room is lost first, the oldest file of each group first
}

type Scan struct {
	Seen       int       `json:"seen"`
	Left       int       `json:"left"` // still to compare: the large files are all known by then
	Done       bool      `json:"done"`
	Large      int64     `json:"large"`      // what the large files take
	Twice      int64     `json:"twice"`      // what the copies take, not counting one of each
	Entries    []Entry   `json:"entries"`    // when asked for the large files
	Duplicates [][]Entry `json:"duplicates"` // when asked for the copies
}

func NewScans(ctx context.Context, folders *Folders) *Scans {
	return &Scans{ctx: ctx, folders: folders, all: map[string]*scan{}, large: 50e6, twice: 1e6, mostLarge: 200, mostDuplicates: 400}
}

// Look starts a scan, or tells how the last one is doing. Fresh asks for a new one.
func (s *Scans) Look(place, what string, fresh bool) (Scan, error) {
	root, err := s.folders.openAny(place)
	if err != nil {
		return Scan{}, err
	}
	defer root.Close()
	s.mu.Lock()
	one := s.all[place]
	if one == nil || fresh || time.Since(one.started) > scanLife {
		if one != nil {
			one.cancel()
		}
		ctx, cancel := context.WithCancel(s.ctx)
		one = &scan{started: time.Now(), cancel: cancel}
		s.all[place] = one
		go one.run(ctx, s, place)
	}
	s.mu.Unlock()

	one.mu.Lock()
	found := Scan{Seen: one.seen, Left: one.left, Done: one.done}
	large, duplicates := slices.Clone(one.large), slices.Clone(one.duplicates)
	one.mu.Unlock()
	// What was moved, changed, deleted or protected since is no longer there to show.
	gone := func(e Entry) bool {
		name := path.Join(clean(e.Dir), e.Name)
		info, err := root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || info.Size() != e.Size {
			return true
		}
		locked, err := s.folders.protected(place, name)

		return err != nil || locked
	}
	large = slices.DeleteFunc(large, gone)

	for _, e := range large {
		found.Large += e.Size
	}
	var left [][]Entry

	for _, group := range duplicates {
		if group = slices.DeleteFunc(slices.Clone(group), gone); len(group) > 1 {
			left = append(left, group)
			found.Twice += lost(group)
		}
	}

	switch what {
	case "large":
		found.Entries = large
	case "duplicates":
		found.Duplicates = left
	}

	return found, nil
}

func lost(group []Entry) int64 { return group[0].Size * int64(len(group)-1) }

// run never shows what is hidden or behind a code.
func (s *scan) run(ctx context.Context, all *Scans, place string) {
	defer func() {
		s.mu.Lock()
		s.done = true
		s.mu.Unlock()
		s.cancel()
	}()
	root, err := all.folders.openAny(place)
	if err != nil {
		return
	}
	defer root.Close()
	sizes := map[int64][]Entry{}
	inodes := map[uint64]bool{}
	fs.WalkDir(root.FS(), ".", func(name string, e fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil || name == "." {
			return nil
		}

		if hidden(e.Name()) || all.folders.isBin(place, name) {
			if e.IsDir() {
				return fs.SkipDir
			}

			return nil
		}

		if e.IsDir() {
			if _, err := root.Lstat(path.Join(name, marker)); err == nil {
				return fs.SkipDir
			}

			return nil
		}

		if !e.Type().IsRegular() {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return nil
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.seen++
		dir := path.Dir(name)
		if dir == "." {
			dir = ""
		}
		one := Entry{Name: e.Name(), Dir: dir, Size: info.Size(), Modified: info.ModTime(), Partial: partial.MatchString(e.Name())}
		if one.Size >= all.twice && !one.Partial {
			known := false // one file under two names takes its room once

			if stat, fine := info.Sys().(*syscall.Stat_t); fine && stat.Nlink > 1 {
				known, inodes[stat.Ino] = inodes[stat.Ino], true
			}

			if !known {
				sizes[one.Size] = append(sizes[one.Size], one)
			}
		}

		if one.Size >= all.large && (len(s.large) < all.mostLarge || one.Size > s.large[len(s.large)-1].Size) {
			at, _ := slices.BinarySearchFunc(s.large, one.Size, func(e Entry, size int64) int {
				if e.Size > size {
					return -1
				}

				return 1
			})
			s.large = slices.Insert(s.large, at, one)
			s.large = s.large[:min(len(s.large), all.mostLarge)]
		}

		return nil
	})
	s.compare(ctx, root, sizes, all.mostDuplicates)
}

// compare looks into the files of one size, the largest first. One piece from the middle tells most of
// them apart: on a hard disk, every piece costs a move of its head.
func (s *scan) compare(ctx context.Context, root *os.Root, sizes map[int64][]Entry, most int) {
	maps.DeleteFunc(sizes, func(_ int64, files []Entry) bool { return len(files) < 2 })
	s.mu.Lock()

	for _, files := range sizes {
		s.left += len(files)
	}
	s.mu.Unlock()
	kept := 0

	for _, size := range slices.Backward(slices.Sorted(maps.Keys(sizes))) {
		for _, alike := range split(ctx, root, sizes[size], 1) {
			for _, group := range split(ctx, root, alike, 16) {
				slices.SortFunc(group, func(a, b Entry) int {
					return cmp.Or(a.Modified.Compare(b.Modified), cmp.Compare(a.Dir, b.Dir), cmp.Compare(a.Name, b.Name))
				})
				s.mu.Lock()
				s.duplicates = append(s.duplicates, group)
				slices.SortStableFunc(s.duplicates, func(a, b []Entry) int { return cmp.Compare(lost(b), lost(a)) })
				s.mu.Unlock()

				if kept += len(group); kept >= most {
					return
				}
			}
		}
		s.mu.Lock()
		s.left -= len(sizes[size])
		s.mu.Unlock()
	}
}

// split puts together the files whose extracts are the same, and leaves out those alone of their kind.
func split(ctx context.Context, root *os.Root, files []Entry, pieces int64) (groups [][]Entry) {
	same := map[[32]byte][]Entry{}

	for _, e := range files {
		if ctx.Err() != nil {
			return nil
		}

		if sum, err := extracts(root, path.Join(clean(e.Dir), e.Name), e.Size, pieces); err == nil {
			same[sum] = append(same[sum], e)
		}
	}

	for _, group := range same {
		if len(group) > 1 {
			groups = append(groups, group)
		}
	}

	return groups
}

// extracts sums up a file by some pieces spread over it, or by all of it when it is hardly longer. Reading
// films from end to end would take hours; the phone says that these were not compared in full.
func extracts(root *os.Root, name string, size, pieces int64) (sum [32]byte, err error) {
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return sum, err
	}
	defer file.Close()
	const piece = 64 << 10
	hash := sha256.New()

	if size <= pieces*piece {
		_, err = io.Copy(hash, file)

		return [32]byte(hash.Sum(nil)), err
	}
	buffer := make([]byte, piece)

	for i := range pieces {
		at := (size - piece) / 2

		if pieces > 1 {
			at = (size - piece) * i / (pieces - 1)
		}

		if _, err := file.ReadAt(buffer, at); err != nil {
			return sum, err
		}
		hash.Write(buffer)
	}

	return [32]byte(hash.Sum(nil)), nil
}
