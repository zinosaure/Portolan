package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	freshFor   = time.Minute // a folder that was read, for the paths below it
	mostLists  = 500         // folders kept in memory
	idleFor    = 20 * time.Second
	mostFlows  = 8
	smallFile  = 32 << 20                     // sent at once
	uploadLife = 3*time.Hour + 30*time.Minute // the cloud says four
)

// store is a kind of cloud, as kDrive and dav. What it holds has numbers, kRoot for the first folder.
type store interface {
	space(ctx context.Context) (kSpace, error)
	list(ctx context.Context, folder int64) ([]kFile, error)
	search(ctx context.Context, folder int64, text string) (envelope[[]kFile], error)
	measure(ctx context.Context, folder int64) (size int64, files, folders int, more bool, err error)
	mkdir(ctx context.Context, in int64, name string) (kFile, error)
	rename(ctx context.Context, file int64, name string) error
	trash(ctx context.Context, file int64) error
	carry(ctx context.Context, how string, file, to int64) error
	read(ctx context.Context, file, from int64) (*http.Response, error)
	same(f kFile, t target) bool

	// A file at once, or in pieces: only those of a phone, which come in order, when pieces says no.
	upload(ctx context.Context, t target, body func() io.Reader) (kFile, error)
	pieces() bool
	begin(ctx context.Context, t target, pieces int) (session string, err error)
	piece(ctx context.Context, session string, number int, size int64, body func() io.Reader) error
	finish(ctx context.Context, session string) (kFile, error)
	cancel(ctx context.Context, session string) error
}

// drive is a cloud in use, with what is known of it: the numbers of its folders, the files being read, and those being sent.
type drive struct {
	store
	ctx     context.Context
	persist func(ctx context.Context, do func() error) error

	mu      sync.Mutex
	first   *kFile // the folder where its place begins
	lists   map[int64]listed
	flows   []*flow
	uploads map[string]*sending
}

type listed struct {
	at  time.Time
	all []kFile
}

// top is the only folder of a drive when there is one: most have a private one and nothing else, which would be one more step each time.
func (d *drive) top(ctx context.Context) (kFile, error) {
	d.mu.Lock()
	first := d.first
	d.mu.Unlock()

	if first != nil {
		return *first, nil
	}
	all, err := d.list(ctx, kRoot)
	if err != nil {
		return kFile{}, err
	}
	begin := kFile{ID: kRoot, Type: "dir"}

	if len(all) == 1 && all[0].folder() && d.pieces() { // elsewhere the first folder is one of the owner, who can put things in it
		begin = all[0]
	}
	d.mu.Lock()
	d.first = &begin
	d.mu.Unlock()

	return begin, nil
}

// below gives what a folder holds, as it was a moment ago or as it is now.
func (d *drive) below(ctx context.Context, folder int64, now bool) ([]kFile, error) {
	d.mu.Lock()
	known, found := d.lists[folder]
	d.mu.Unlock()

	if found && !now && time.Since(known.at) < freshFor {
		return known.all, nil
	}
	all, err := d.list(ctx, folder)
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(f kFile) bool {
		_, err := Item{"", f.Name}.path()

		return err != nil || f.Status == "trashed" || f.Status == "trash_inherited" || f.Size < 0
	})
	d.mu.Lock()
	defer d.mu.Unlock()

	if len(d.lists) >= mostLists {
		clear(d.lists)
	}
	d.lists[folder] = listed{time.Now(), all}

	return all, nil
}

// amend changes what is known of a folder as it was just changed there: reading it again for each file of many would take for ever.
func (d *drive) amend(folder int64, change func([]kFile) []kFile) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if known, found := d.lists[folder]; found {
		d.lists[folder] = listed{known.at, change(slices.Clone(known.all))}
	}
}

func (d *drive) added(folder int64, made kFile) {
	if made.ID == 0 || made.Name == "" {
		d.forget(folder)

		return
	}
	d.amend(folder, func(all []kFile) []kFile { return append(all, made) })
}

func (d *drive) gone(folder int64, file int64) {
	d.amend(folder, func(all []kFile) []kFile { return slices.DeleteFunc(all, func(f kFile) bool { return f.ID == file }) })
}

func (d *drive) forget(folder int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.lists, folder)
}

// find follows a path from the top, and says in which folder it ends.
func (d *drive) find(ctx context.Context, dir string, now bool) (found kFile, in int64, err error) {
	if found, err = d.top(ctx); err != nil {
		return kFile{}, 0, err
	}
	dir, err = visible(dir)
	if err != nil {
		return kFile{}, 0, err
	}

	if dir == "." {
		return found, 0, nil
	}

	for _, name := range strings.Split(dir, "/") {
		if in = found.ID; !found.folder() {
			return kFile{}, 0, errNotThere
		}
		called := func(f kFile) bool { return f.Name == name }
		all, err := d.below(ctx, in, now)
		if err != nil {
			return kFile{}, 0, err
		}
		i := slices.IndexFunc(all, called)

		if i < 0 && !now { // it may be new
			if all, err = d.below(ctx, in, true); err != nil {
				return kFile{}, 0, err
			}
			i = slices.IndexFunc(all, called)
		}

		if i < 0 {
			return kFile{}, 0, errNotThere
		}
		found = all[i]
	}

	return found, in, nil
}

// folder is find for one to fill, made with those above it if it is not there.
func (d *drive) folder(ctx context.Context, dir string) (kFile, error) {
	found, _, err := d.find(ctx, dir, false)

	if err == nil && !found.folder() {
		return kFile{}, permanent("this name already exists")
	}

	if !errors.Is(err, errNotThere) {
		return found, err
	}
	above, err := d.folder(ctx, path.Dir(clean(dir)))
	if err != nil {
		return kFile{}, err
	}
	made, err := d.mkdir(ctx, above.ID, path.Base(dir))
	if err != nil {
		if now, _, failed := d.find(ctx, dir, true); failed == nil && now.folder() { // made meanwhile, for another file that goes there too
			return now, nil
		}

		return kFile{}, err
	}
	made.Type = "dir"
	d.added(above.ID, made)

	return made, nil
}

func (f kFile) entry() Entry {
	e := Entry{Name: f.Name, Folder: f.folder(), Modified: time.Unix(f.Modified, 0), Partial: f.Status == "uploading"}

	if !e.Folder {
		e.Size = f.Size
	}

	return e
}

// ask answers what a phone, or a copy, asks about the files. See keeper.
func (d *drive) ask(ctx context.Context, r Request) (reply, error) {
	value, err := d.answer(ctx, r)
	if err != nil {
		return reply{}, late(ctx, err)
	}

	if chunk, raw := value.(Chunk); raw {
		data, err := json.Marshal(chunk)

		return reply{Data: data, raw: chunk.data}, err
	}
	data, err := json.Marshal(value)

	return reply{Data: data}, err
}

// late is for a question that nobody waits for any more: why it stopped says nothing to a person.
func late(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return errCloudSilent
	}

	return err
}

func (d *drive) answer(ctx context.Context, r Request) (any, error) {
	switch r.Op {
	case "browse":
		at, _, err := d.find(ctx, r.Dir, false)
		if err != nil {
			return nil, err
		}

		if !at.folder() {
			return nil, permanent("unreadable folder")
		}
		all, err := d.below(ctx, at.ID, r.Offset == 0)
		if err != nil {
			return nil, err
		}
		entries := make([]Entry, len(all))

		for i, f := range all {
			entries[i] = f.entry()
		}

		return paged(entries, r.View), nil
	case "folders": // to choose one
		at, _, err := d.find(ctx, r.Dir, false)
		if err != nil {
			return nil, err
		}
		all, err := d.below(ctx, at.ID, false)
		names := []string{}

		for _, f := range all {
			if f.folder() {
				names = append(names, f.Name)
			}
		}
		slices.SortFunc(names, func(a, b string) int { return strings.Compare(fold(a), fold(b)) })

		return names, err
	case "search":
		return d.look(ctx, r)
	case "info":
		return d.properties(ctx, r)
	case "read":
		return d.chunk(ctx, path.Join(clean(r.Dir), r.Name), r.View)
	case "mkdir":
		_, err := d.folder(ctx, r.Dir)

		return nil, err
	case "write":
		return d.write(ctx, r)
	case "rename":
		file, in, err := d.find(ctx, path.Join(clean(r.Dir), r.Name), false)
		if err != nil {
			return nil, err
		}
		name := fileName(r.To, "", "")
		if r.To == "" || name == file.Name || in == 0 {
			return map[string]string{"name": file.Name}, nil
		}

		if there, err := d.below(ctx, in, false); err != nil {
			return nil, err
		} else if named(there)(name) { // not all clouds refuse
			return nil, errNameExists
		}
		if err := d.rename(ctx, file.ID, name); err != nil {
			d.forget(in)

			return nil, err
		}
		d.gone(in, file.ID)
		file.Name = name
		d.added(in, file)

		return map[string]string{"name": name}, nil
	case "trash", "move", "copy":
		if _, forGood := d.store.(*dav); forGood && r.Op == "trash" && !r.Sure { // an app that does not know it says that it is in the trash
			return nil, permanent("what is deleted from this cloud may not come back: update the app first")
		}
		o := Outcome{Failed: []string{}, Jobs: []string{}}
		var mu sync.Mutex

		if len(r.Items) > 0 { // their folder is read once, not by each
			d.find(ctx, path.Join(clean(r.Items[0].Dir), r.Items[0].Name), false)
		}
		sideBySide(context.WithoutCancel(ctx), lanes, r.Items, func(_ context.Context, i Item) error {
			err := late(ctx, d.change(ctx, r, i))
			mu.Lock()
			defer mu.Unlock()

			if err != nil {
				o.Failed = append(o.Failed, i.Name+": "+translate(r.Lang, err.Error()))
			} else {
				o.Done++
			}

			return nil // the others go on
		})

		return o, nil
	case "probe", "convert":
		return nil, permanent("a film in a cloud cannot be converted: copy it to your server first")
	}

	return nil, errors.New("unknown operation")
}

// change does one item of several, all inside this cloud.
func (d *drive) change(ctx context.Context, r Request, i Item) error {
	name, err := i.path()
	if err != nil {
		return err
	}
	file, in, err := d.find(ctx, name, false)
	if err != nil {
		return err
	}

	if r.Op == "trash" {
		if err := d.trash(ctx, file.ID); err != nil {
			d.forget(in)

			return err
		}
		d.gone(in, file.ID)

		return nil
	}
	target, err := visible(r.ToDir)
	if err != nil {
		return err
	}

	if target == name || strings.HasPrefix(target, name+"/") {
		return permanent("a folder cannot go inside itself")
	}
	to, err := d.folder(ctx, target)
	if err != nil || r.Op == "move" && to.ID == in {
		return err
	}
	err = d.carry(ctx, r.Op, file.ID, to.ID)
	d.forget(to.ID)

	if err != nil {
		d.forget(in)
	} else if r.Op == "move" {
		d.gone(in, file.ID)
	}

	return err
}

func (d *drive) look(ctx context.Context, r Request) (Page, error) {
	at, _, err := d.find(ctx, r.Dir, false)
	if err != nil {
		return Page{}, err
	}
	text := strings.TrimSpace(r.Query)
	if len([]rune(text)) < 3 {
		return Page{}, permanent("this cloud searches from three letters on")
	}
	found, err := d.search(ctx, at.ID, text)
	if err != nil {
		return Page{}, err
	}
	top, err := d.top(ctx)
	if err != nil {
		return Page{}, err
	}
	page := Page{Entries: []Entry{}, More: found.More}

	for _, f := range found.Data {
		where := strings.Trim(f.Path, "/")

		if top.ID != kRoot { // the paths are those of the whole drive
			where = strings.TrimPrefix(where, top.Name+"/")
		}
		dir, err := visible(path.Dir(where))
		if err != nil || f.Status == "trashed" || f.Status == "trash_inherited" {
			continue
		}

		if _, err := (Item{dir, f.Name}).path(); err != nil {
			continue
		}
		one := f.entry()
		one.Dir = strings.TrimPrefix(dir, ".")
		page.Entries = append(page.Entries, one)
	}
	sortEntries(page.Entries, r.View)
	page.Total = len(page.Entries)

	return page, nil
}

func (d *drive) properties(ctx context.Context, r Request) (Properties, error) {
	var p Properties
	items := r.Items

	if len(items) == 0 {
		items = []Item{{path.Dir(clean(r.Dir)), path.Base(clean(r.Dir))}}
	}

	for _, i := range items {
		name := clean(path.Join(i.Dir, i.Name))
		file, _, err := d.find(ctx, name, false)
		if err != nil {
			return p, err
		}
		size, files, folders, more := file.Size, 1, 0, false

		if file.folder() {
			if size, files, folders, more, err = d.measure(ctx, file.ID); err != nil {
				return p, err
			}
			p.More = p.More || more

			if len(items) > 1 {
				folders++
			}
		}

		if len(items) == 1 {
			modified := time.Unix(file.Modified, 0)
			p.Folder, p.Modified = file.folder(), &modified
		}
		p.Size, p.Files, p.Folders = p.Size+size, p.Files+files, p.Folders+folders
	}

	return p, nil
}

// Reading

// flow is a file on its way here. A film is asked for in pieces that follow each other: they come out of one answer of the cloud, which
// would otherwise take a moment to begin each of them.
type flow struct {
	file int64
	at   int64
	body io.ReadCloser
	stop context.CancelFunc
	idle *time.Timer
}

func (f *flow) close() {
	f.stop()
	f.body.Close()
}

// take finds the one that is at the right place, for one reader alone.
func (d *drive) take(file, at int64) *flow {
	d.mu.Lock()
	defer d.mu.Unlock()

	for i, f := range d.flows {
		if f.file == file && f.at == at && f.idle.Stop() {
			d.flows = slices.Delete(d.flows, i, i+1)

			return f
		}
	}

	return nil
}

func (d *drive) keep(f *flow) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f.idle = time.AfterFunc(idleFor, func() {
		d.mu.Lock()
		d.flows = slices.DeleteFunc(d.flows, func(other *flow) bool { return other == f })
		d.mu.Unlock()
		f.close()
	})

	if d.flows = append(d.flows, f); len(d.flows) > mostFlows && d.flows[0].idle.Stop() {
		go d.flows[0].close()
		d.flows = slices.Delete(d.flows, 0, 1)
	}
}

func (d *drive) chunk(ctx context.Context, name string, v View) (Chunk, error) {
	for again := false; ; again = true {
		file, _, err := d.find(ctx, name, again)
		if err != nil {
			return Chunk{}, err
		}

		if file.folder() {
			return Chunk{}, permanent("unreadable file")
		}
		chunk := Chunk{Size: file.Size, Version: fmt.Sprintf("%x-%x-%x", file.ID, file.Modified, file.Size)}

		if v.Version != "" && v.Version != chunk.Version {
			return Chunk{}, errChanged
		}

		if v.Offset < 0 || v.Offset > chunk.Size {
			return Chunk{}, permanent("position outside the file")
		}
		limit := int64(v.Limit)
		if limit <= 0 || limit > maxChunk {
			limit = maxChunk
		}
		chunk.data = make([]byte, min(limit, chunk.Size-v.Offset))

		if len(chunk.data) == 0 {
			return chunk, nil
		}
		err = d.fill(ctx, file, v.Offset, chunk.data)

		if (errors.Is(err, errNotThere) || errors.Is(err, errChanged)) && !again { // what is known of it is too old
			continue
		}
		if err != nil {
			return Chunk{}, err
		}

		return chunk, nil
	}
}

var errChanged = permanent("the file has changed")

func (d *drive) fill(ctx context.Context, file kFile, at int64, data []byte) error {
	f := d.take(file.ID, at)

	if f == nil {
		life, stop := context.WithCancel(d.ctx) // longer than this question
		waits := context.AfterFunc(ctx, stop)
		response, err := d.read(life, file.ID, at)
		waits()
		if err != nil {
			stop()

			return late(ctx, err)
		}

		if f = (&flow{file: file.ID, at: at, body: response.Body, stop: stop}); response.ContentLength >= 0 && at+response.ContentLength != file.Size {
			f.close()

			return errChanged
		}
	}
	waits := context.AfterFunc(ctx, f.stop) // a connection that says nothing any more
	_, err := io.ReadFull(f.body, data)
	waits()
	if err != nil {
		f.close()

		return errCloudSilent
	}

	if f.at += int64(len(data)); f.at == file.Size {
		f.close()
	} else {
		d.keep(f)
	}

	return nil
}

// Sending

// sending is a large file on its way there, in pieces. It outlives a pause and a cut, not this process.
type sending struct {
	mu      sync.Mutex
	session string
	begun   time.Time
	sent    map[int]bool

	// From a phone only
	received int64
	waiting  []byte // less than a piece
	final    string
}

func (d *drive) sending(mark string) *sending {
	d.mu.Lock()
	defer d.mu.Unlock()

	for other, s := range d.uploads {
		if s.mu.TryLock() {
			old := time.Since(s.begun) > uploadLife
			s.mu.Unlock()

			if old {
				delete(d.uploads, other)
			}
		}
	}

	if d.uploads[mark] == nil {
		d.uploads[mark] = &sending{begun: time.Now(), sent: map[int]bool{}}
	}

	return d.uploads[mark]
}

func (d *drive) done(mark string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.uploads, mark)
}

// cut is the size of each, and how many there are: no more than the cloud takes.
func cut(size, least int64) (each int64, count int) {
	each = least * max(1, (size+least*kMostSent-1)/(least*kMostSent))

	return each, int((size + each - 1) / each)
}

func named(all []kFile) func(string) bool {
	return func(name string) bool { return slices.ContainsFunc(all, func(f kFile) bool { return f.Name == name }) }
}

// vacant is the name that a file gets where others have its own, as far as the folder was just read. A kDrive sees to it by itself.
func (d *drive) vacant(ctx context.Context, t target) string {
	if d.pieces() {
		return t.name
	}
	all, _ := d.below(ctx, t.folder, false)

	for i := 1; ; i++ {
		if name := numbered(t.name, i, false); !named(all)(name) {
			return name
		}
	}
}

// already finds a file that an earlier attempt brought: a folder that is copied again after a pause does not get everything twice.
func (d *drive) already(ctx context.Context, t target, now bool) (bool, error) {
	all, err := d.below(ctx, t.folder, now)

	return slices.ContainsFunc(all, func(f kFile) bool {
		return f.Name == t.name && !f.folder() && d.same(f, t) && f.Status != "uploading"
	}), err
}

// lost says whether a forgotten upload is one that had in fact ended, and whose answer did not come.
func (d *drive) lost(ctx context.Context, t target, err error) (ended bool) {
	if errors.Is(err, errUploadLost) {
		ended, _ = d.already(ctx, t, true)
	}

	return ended
}

// give sends a file of this server, its pieces side by side. See keeper.
func (d *drive) give(ctx context.Context, to Folder, name, mark string, file *os.File, info fs.FileInfo, progress func(int64)) (string, error) {
	t, there := target{0, name, info.Size(), info.ModTime(), mark, lastChange(info)}, false
	err := d.persist(ctx, func() error {
		folder, err := d.folder(ctx, to.Dir)

		if err == nil {
			t.folder = folder.ID
			there, err = d.already(ctx, t, false)
		}

		return err
	})
	if err != nil || there {
		progress(info.Size())

		return name, err
	}
	t.name = d.vacant(ctx, t)
	var made kFile

	for tried := 1; ; tried++ {
		if t.size > smallFile && d.pieces() {
			made, err = d.giveLarge(ctx, t, file, progress)
		} else {
			whole := &portion{file: file, size: t.size, progress: progress}
			err = d.persist(ctx, func() (err error) {
				made, err = d.upload(ctx, t, whole.read)

				return err
			})
		}

		if d.lost(ctx, t, err) {
			progress(t.size)

			return t.name, nil
		}

		if !errors.Is(err, errUploadLost) || tried == 3 {
			break
		}
	}
	if err != nil {
		return "", err
	}

	if now, err := file.Stat(); err != nil || now.Size() != t.size || !now.ModTime().Equal(t.modified) {
		if made.ID != 0 { // part old and part new: it must not be taken for the file the next time
			d.trash(context.WithoutCancel(ctx), made.ID)
			d.forget(t.folder)
		}

		return "", errChanged
	}
	d.added(t.folder, made)

	if made.Name == "" {
		return t.name, nil
	}

	return made.Name, nil
}

func (d *drive) giveLarge(ctx context.Context, t target, file *os.File, progress func(int64)) (kFile, error) {
	s := d.sending(t.mark)
	s.mu.Lock()
	defer s.mu.Unlock()
	each, count := cut(t.size, smallFile)
	long := func(number int) int64 { return min(each, t.size-int64(number-1)*each) }

	if s.session == "" {
		err := d.persist(ctx, func() (err error) {
			s.session, err = d.begin(ctx, t, count)

			return err
		})
		if err != nil {
			return kFile{}, err
		}
	}
	left, there := []int{}, int64(0)

	for number := 1; number <= count; number++ {
		if s.sent[number] { // before a pause
			there += long(number)
		} else {
			left = append(left, number)
		}
	}
	progress(there)
	var mu sync.Mutex // of what is there

	err := sideBySide(ctx, lanes, left, func(ctx context.Context, number int) error {
		one := &portion{file: file, at: int64(number-1) * each, size: long(number), progress: progress}
		if err := d.persist(ctx, func() error { return d.piece(ctx, s.session, number, one.size, one.read) }); err != nil {
			one.back()

			return err
		}
		mu.Lock()
		defer mu.Unlock()
		s.sent[number] = true
		there += one.size

		return nil
	})
	var made kFile

	if err == nil {
		err = d.persist(ctx, func() (err error) {
			made, err = d.finish(ctx, s.session)

			return err
		})
	}

	if err == nil {
		d.done(t.mark)
	} else if errors.Is(err, errUploadLost) { // the next one begins again
		d.done(t.mark)
		progress(-there)
	} else if final := permanent(""); errors.As(err, &final) || errors.As(context.Cause(ctx), &final) { // this one, another of the same copy, or the copy was removed
		life, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer stop()

		if failed := d.cancel(life, s.session); failed != nil {
			log.Printf("an upload stays open in the cloud: %v", failed)
		}
		d.done(t.mark)
	}

	return made, err
}

// portion is a part of a file on its way, counted as it is read. When it has to be sent again, what was counted is taken back.
type portion struct {
	file     *os.File
	at, size int64
	progress func(int64)

	mu   sync.Mutex
	turn int
	sum  int64
}

func (p *portion) back() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.progress(-p.sum)
	p.sum = 0
	p.turn++ // net/http may still be reading for the turn before
}

func (p *portion) read() io.Reader {
	p.back()
	turn := p.turn

	return counted{context.Background(), io.NewSectionReader(p.file, p.at, p.size), func(n int64) error {
		p.mu.Lock()
		defer p.mu.Unlock()

		if turn == p.turn {
			p.sum += n
			p.progress(n)
		}

		return nil
	}}
}

// write takes the piece of a file that a phone sends. As Uploads.Write, it says where to go on from when the piece does not follow.
func (d *drive) write(ctx context.Context, r Request) (Received, error) {
	name := fileName(r.Name, "", "")
	if !identifier.MatchString(r.Upload) || r.Size < 0 {
		return Received{}, permanent("invalid upload")
	}
	s := d.sending(r.Upload)
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.final != "" {
		return Received{r.Size, s.final}, nil
	}

	if r.Offset != s.received || s.received+int64(len(r.piece)) > r.Size {
		return Received{Received: s.received}, nil
	}
	var folder kFile
	err := d.persist(ctx, func() (err error) {
		folder, err = d.folder(ctx, r.Dir)

		return err
	})
	if err != nil {
		return Received{}, err
	}
	t := target{folder.ID, name, r.Size, time.UnixMilli(r.Modified), r.Upload, time.Time{}}

	if s.session == "" {
		t.name = d.vacant(ctx, t)
	}
	each, count := cut(t.size, maxChunk)
	begins, received := s.received-int64(len(s.waiting)), s.received+int64(len(r.piece)) // where what waits begins, always at that of a piece
	waiting := append(slices.Clone(s.waiting), r.piece...)
	var made kFile

	switch whole := received == t.size; {
	case count <= 1 && whole:
		err = d.persist(ctx, func() (err error) {
			made, err = d.upload(ctx, t, func() io.Reader { return bytes.NewReader(waiting) })

			return err
		})
	case count > 1 && (whole || int64(len(waiting)) >= each):
		if s.session == "" {
			s.session, err = d.begin(ctx, t, count)
		}

		for err == nil && len(waiting) > 0 && (whole || int64(len(waiting)) >= each) {
			number, piece := int(begins/each)+1, waiting[:min(each, int64(len(waiting)))]

			if !s.sent[number] { // before a cut
				err = d.persist(ctx, func() error {
					return d.piece(ctx, s.session, number, int64(len(piece)), func() io.Reader { return bytes.NewReader(piece) })
				})
			}
			s.sent[number] = err == nil
			begins, waiting = begins+int64(len(piece)), waiting[len(piece):]
		}

		if err == nil && whole {
			made, err = d.finish(ctx, s.session)
		}
	}

	if d.lost(ctx, t, err) {
		s.final = name

		return Received{t.size, name}, nil
	}

	if errors.Is(err, errUploadLost) { // the phone begins again
		s.session, s.sent, s.received, s.waiting = "", map[int]bool{}, 0, nil

		return Received{}, nil
	}
	if err != nil {
		return Received{}, err
	}

	if s.received, s.waiting = received, waiting; received < t.size {
		return Received{Received: received}, nil
	}

	if s.final = made.Name; s.final == "" {
		s.final = name
	}
	s.waiting = nil
	d.added(folder.ID, made)

	return Received{t.size, s.final}, nil
}
