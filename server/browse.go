package main

import (
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	maxPage    = 500
	maxFound   = 500
	maxChunk   = 4 << 20
	searchTime = 10 * time.Second
)

// View is the part of a request that looks at files. The file itself is Folder.Dir and Order.Name.
type View struct {
	Sort    string `json:"sort"` // name, size or date
	Desc    bool   `json:"desc"`
	Offset  int64  `json:"offset"`
	Limit   int    `json:"limit"`
	Query   string `json:"query"`   // scan: "large" or "duplicates", for their names
	Version string `json:"version"` // of the file being read, from the first chunk
	Fresh   bool   `json:"fresh"`   // scan: look again
	Hidden  bool   `json:"hidden"`  // the hidden files too, where the owner allows it
}

type Place struct {
	Name     string `json:"name"`
	ReadOnly bool   `json:"readOnly"`
	Free     uint64 `json:"free"`
	Disk     uint64 `json:"disk"` // the same for the places on one disk
	Used     uint64 `json:"used"` // of the disk
	Total    uint64 `json:"total"`
	Path     string `json:"path,omitempty"`   // on the machine itself
	Within   string `json:"within,omitempty"` // the place that has it too
	Drive    Drive  `json:"drive,omitzero"`
}

type Entry struct {
	Name     string    `json:"name"`
	Dir      string    `json:"dir,omitempty"` // only in search results
	Folder   bool      `json:"folder"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Partial  bool      `json:"partial,omitempty"` // a download still writing it
	Locked   bool      `json:"locked,omitempty"`  // needs a one-time code
	Link     bool      `json:"link,omitempty"`
}

type Page struct {
	Entries []Entry `json:"entries"`
	Total   int     `json:"total"`
	More    bool    `json:"more"`             // a search stopped early
	Hidden  bool    `json:"hidden,omitempty"` // the hidden files can be asked for
}

var partial = regexp.MustCompile(`\.[0-9a-f]{12}\.part$`)

// Places are the home folder, the others that can be written to, then the read-only ones.
func (f *Folders) Places() ([]Place, error) {
	roots, err := f.Roots()
	if err != nil {
		return nil, err
	}
	places := []Place{}

	for _, r := range roots {
		p := Place{Name: r.Name, Free: r.Free, Path: f.host[r.Name]}
		p.Disk, p.Used, p.Total = disk(path.Join(f.base, r.Name))
		places = append(places, p)
	}
	entries, err := os.ReadDir(f.readOnly)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	for _, e := range entries {
		// On a shared name the writable folder wins, as in openAny.
		if e.IsDir() && !slices.ContainsFunc(places, func(p Place) bool { return p.Name == e.Name() }) {
			places = append(places, Place{Name: e.Name(), ReadOnly: true, Path: f.host[e.Name()]})
		}
	}

	return f.arrange(places, mounts()), nil
}

func hidden(name string) bool { return strings.HasPrefix(name, ".") }

// leaves says what a list leaves out: what is refused, and the hidden files that were not asked for.
func (f *Folders) leaves(place, name string, e fs.DirEntry, v View) bool {
	if hidden(e.Name()) && !v.Hidden || f.hides(e.Name()) || f.isBin(place, name) {
		return true
	}

	if len(f.own) == 0 || !e.IsDir() {
		return false
	}
	info, err := e.Info()

	return err != nil || f.isOwn(info)
}

// entry follows a symbolic link that stays inside the place, and reports false for one that does not, or that
// leads to something hidden.
func (f *Folders) entry(place string, root *os.Root, dir string, e fs.DirEntry) (Entry, bool) {
	info, err := e.Info()
	locked := false

	link := err == nil && info.Mode()&fs.ModeSymlink != 0

	if link {
		if info, err = root.Stat(path.Join(dir, e.Name())); err == nil {
			locked, err = f.protected(place, path.Join(dir, e.Name()))
		}
	}
	if err != nil || !(info.IsDir() || info.Mode().IsRegular()) {
		return Entry{}, false
	}
	found := Entry{Name: e.Name(), Folder: info.IsDir(), Modified: info.ModTime(), Partial: partial.MatchString(e.Name()), Locked: locked, Link: link}
	if !found.Folder {
		found.Size = info.Size()
	} else if _, err := root.Stat(path.Join(dir, e.Name(), marker)); err == nil {
		found.Locked = true
	}

	return found, !(found.Locked && f.guest)
}

func (f *Folders) Browse(at Folder, v View) (Page, error) {
	root, err := f.openAny(at.Root)
	if err != nil {
		return Page{}, err
	}
	defer root.Close()
	dir, err := f.visible(at.Dir)
	if err != nil {
		return Page{}, err
	}
	folder, err := f.into(root, dir)
	if errors.Is(err, errUnknownFolder) || errors.Is(err, errLocked) {
		return Page{}, err
	}
	if err != nil {
		return Page{}, errors.New("unreadable folder")
	}
	defer folder.Close()
	files, err := fs.ReadDir(folder.FS(), ".")
	if err != nil {
		return Page{}, errors.New("unreadable folder")
	}
	entries := []Entry{}

	for _, e := range files {
		if f.leaves(at.Root, path.Join(dir, e.Name()), e, v) {
			continue
		}

		if found, fine := f.entry(at.Root, root, dir, e); fine {
			entries = append(entries, found)
		}
	}
	page := paged(entries, v)
	page.Hidden = f.all

	return page, nil
}

func paged(entries []Entry, v View) Page {
	sortEntries(entries, v)
	from := min(max(int(v.Offset), 0), len(entries))
	limit := v.Limit
	if limit <= 0 || limit > maxPage {
		limit = maxPage
	}

	return Page{Entries: entries[from:min(from+limit, len(entries))], Total: len(entries)}
}

// sortEntries puts folders first whatever the order, and breaks ties by name so that pages do not overlap.
func sortEntries(entries []Entry, v View) {
	slices.SortFunc(entries, func(a, b Entry) int {
		if a.Folder != b.Folder {
			if a.Folder {
				return -1
			}

			return 1
		}
		var order int

		switch v.Sort {
		case "size":
			order = cmp.Compare(a.Size, b.Size)
		case "date":
			order = a.Modified.Compare(b.Modified)
		}
		order = cmp.Or(order, cmp.Compare(fold(a.Name), fold(b.Name)), cmp.Compare(a.Name, b.Name))

		if v.Desc {
			return -order
		}

		return order
	})
}

// Search looks for a name below a folder, whatever its case and accents.
// Protected folders are found but not looked into, unless a code was given.
func (f *Folders) Search(at Folder, v View) (Page, error) {
	query := fold(strings.TrimSpace(v.Query))
	if query == "" {
		return Page{}, errors.New("empty search")
	}
	root, err := f.openAny(at.Root)
	if err != nil {
		return Page{}, err
	}
	defer root.Close()
	found, deadline := Page{Entries: []Entry{}}, time.Now().Add(searchTime)
	start, err := f.visible(at.Dir)
	if err != nil {
		return Page{}, err
	}
	folder, err := f.into(root, start)
	if err != nil {
		return Page{}, explain(err)
	}
	defer folder.Close()
	err = fs.WalkDir(folder.FS(), ".", func(below string, e fs.DirEntry, err error) error {
		name := path.Join(start, below)

		if err != nil {
			if name == start {
				return err
			}

			return nil // an unreadable folder does not hide the others
		}

		if name == start {
			return nil
		}

		if f.leaves(at.Root, name, e, v) {
			if e.IsDir() {
				return fs.SkipDir
			}

			return nil
		}

		if len(found.Entries) == maxFound || time.Now().After(deadline) {
			found.More = true

			return fs.SkipAll
		}

		if strings.Contains(fold(e.Name()), query) {
			dir := path.Dir(name)
			if one, fine := f.entry(at.Root, root, dir, e); fine {
				one.Dir = strings.TrimPrefix(dir, ".")
				found.Entries = append(found.Entries, one)
			}
		}

		if e.IsDir() && !f.opened {
			if _, err := folder.Lstat(path.Join(below, marker)); err == nil {
				return fs.SkipDir
			}
		}

		return nil
	})
	if err != nil {
		return Page{}, errors.New("unreadable folder")
	}
	sortEntries(found.Entries, v)
	found.Total = len(found.Entries)

	return found, nil
}

// Properties of one item, or of several together.
type Properties struct {
	Folder   bool       `json:"folder"`
	Size     int64      `json:"size"`
	Files    int        `json:"files"`
	Folders  int        `json:"folders"` // below, not counting the item itself
	Modified *time.Time `json:"modified,omitempty"`
	Mode     string     `json:"mode,omitempty"`
	Link     string     `json:"link,omitempty"` // where a symbolic link leads
	More     bool       `json:"more"`           // too many files to count in time
}

// Properties counts everything, hidden files included, since that is what takes the space.
// Protected folders are not looked into, unless a code was given.
func (f *Folders) Properties(place string, paths []string) (Properties, error) {
	var p Properties
	root, err := f.openAny(place)
	if err != nil {
		return p, err
	}
	defer root.Close()
	deadline := time.Now().Add(searchTime)

	for _, start := range paths {
		info, err := root.Lstat(start)
		if err != nil {
			return p, explain(err)
		}

		if info.Mode()&fs.ModeSymlink != 0 {
			if p.Link, err = root.Readlink(start); err == nil {
				info, err = root.Stat(start)
			}
			if err != nil {
				return p, explain(err)
			}
		}

		if len(paths) == 1 {
			modified := info.ModTime()
			p.Folder, p.Modified, p.Mode = info.IsDir(), &modified, info.Mode().Perm().String()[1:]
		}

		if !info.IsDir() {
			p.Files++
			p.Size += info.Size()
			continue
		}

		if len(paths) > 1 {
			p.Folders++
		}
		fs.WalkDir(root.FS(), start, func(name string, e fs.DirEntry, err error) error {
			if err != nil || name == start {
				return nil
			}

			if time.Now().After(deadline) {
				p.More = true

				return fs.SkipAll
			}

			if !e.IsDir() {
				p.Files++
				if info, err := e.Info(); err == nil && e.Type().IsRegular() {
					p.Size += info.Size()
				}

				return nil
			}
			p.Folders++
			if !f.opened {
				if _, err := root.Lstat(path.Join(name, marker)); err == nil {
					return fs.SkipDir
				}
			}

			return nil
		})
	}

	return p, nil
}

// Accented Latin letters, written as one character or as a letter and a mark.
var plain = strings.NewReplacer("à", "a", "â", "a", "ä", "a", "á", "a", "ã", "a", "å", "a", "ç", "c", "é", "e", "è", "e",
	"ê", "e", "ë", "e", "î", "i", "ï", "i", "í", "i", "ì", "i", "ñ", "n", "ô", "o", "ö", "o", "ó", "o", "ò", "o", "õ", "o",
	"ù", "u", "û", "u", "ü", "u", "ú", "u", "ÿ", "y", "œ", "oe", "æ", "ae")

func fold(s string) string {
	return plain.Replace(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}

		return unicode.ToLower(r)
	}, s))
}

// Chunk is a piece of a file. The answer is sealed for its request, which names the file and the
// position, so pieces can be neither swapped nor passed off as the end.
type Chunk struct {
	Size    int64  `json:"size"` // of the whole file
	Version string `json:"version"`
	data    []byte
}

// bytes is the length of the JSON on four bytes, the JSON, then the piece itself.
func (c Chunk) bytes() ([]byte, error) {
	head, err := json.Marshal(Answer{Data: c})
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, 4+len(head)+len(c.data))
	out = binary.BigEndian.AppendUint32(out, uint32(len(head)))

	return append(append(out, head...), c.data...), nil
}

func (f *Folders) Read(at Folder, name string, v View) (Chunk, error) {
	target, err := f.path(Item{at.Dir, name})
	if err != nil {
		return Chunk{}, err
	}
	file, err := f.openFile(at.Root, target)
	if err != nil {
		return Chunk{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return Chunk{}, errors.New("unreadable file")
	}
	chunk := Chunk{Size: info.Size(), Version: fmt.Sprintf("%x-%x", info.ModTime().UnixNano(), info.Size())}
	if v.Version != "" && v.Version != chunk.Version {
		return Chunk{}, errors.New("the file has changed")
	}

	if v.Offset < 0 || v.Offset > chunk.Size {
		return Chunk{}, errors.New("position outside the file")
	}
	limit := int64(v.Limit)
	if limit <= 0 || limit > maxChunk {
		limit = maxChunk
	}
	chunk.data = make([]byte, min(limit, chunk.Size-v.Offset))
	if n, err := file.ReadAt(chunk.data, v.Offset); n < len(chunk.data) {
		if errors.Is(err, io.EOF) {
			return Chunk{}, errors.New("the file has changed")
		}

		return Chunk{}, errors.New("unreadable file")
	}

	return chunk, nil
}
