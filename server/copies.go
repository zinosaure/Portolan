package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync"
	"time"
)

// Copies between this server and a place that is not on it, in the queue of the downloads. The files go piece by piece, through the same
// questions as when a phone looks at them, so that a cut or a restart only delays them.

// keeper is who has such a place: the server of a friend, or a cloud.
type keeper interface {
	// ask puts one of the questions of the phones: info, browse, read, mkdir...
	ask(ctx context.Context, r Request) (reply, error)
	// give sends a file of this server, and says the name it got. The mark is the same each time the same copy tries again.
	give(ctx context.Context, to Folder, name, mark string, file *os.File, info fs.FileInfo, progress func(int64)) (string, error)
}

type friendly struct {
	m   *Manager
	who Friend
}

func (f friendly) ask(ctx context.Context, r Request) (reply, error) {
	return f.m.friends.ask(ctx, f.who, r)
}

// isAway says whether a place, or a conversion, is not on this server.
func isAway(root string) bool { return strings.HasPrefix(root, friendMark) }

// away finds who has a place, and what they call it.
func (m *Manager) away(root string) (keeper, string, error) {
	if isCloud(root) {
		one, err := m.clouds.place(root)
		if err != nil {
			return nil, "", err
		}

		return one, "", nil
	}
	who, share, err := m.friends.place(root)

	return friendly{m, who}, share, err
}

var errBothAway = errors.New("both are elsewhere: copy it to your server first")

const (
	mostNodes = 100_000
	mostDepth = 40
	bigFile   = 64 << 20 // worth writing down how far it is
	lanes     = 4        // files that go at the same time: each takes a moment to begin
)

// farNode is a file or a folder that is away, by its path below what is copied.
type farNode struct {
	name     string
	folder   bool
	size     int64
	modified time.Time
}

// Exchange queues a copy from a place that is away, or to one.
func (m *Manager) Exchange(f *Folders, from string, item Item, to Folder) (Job, error) {
	source, err := item.path()
	if _, here := f.path(item); err != nil && here == nil && !isAway(from) {
		return Job{}, errors.New("what is hidden stays on this server")
	}
	if err != nil {
		return Job{}, err
	}
	target, err := f.visible(to.Dir)
	if err == nil && isAway(to.Root) {
		target, err = visible(to.Dir)
	}
	if err != nil {
		return Job{}, err
	}

	switch {
	case isAway(from) && isAway(to.Root):
		return Job{}, errBothAway
	case isAway(from):
		if err := f.Make(to); err != nil {
			return Job{}, err
		}
	default:
		folder, err := f.parent(from, item, false)
		if err != nil {
			return Job{}, explain(err)
		}
		defer folder.Close()

		if _, err := folder.Lstat(item.Name); err != nil {
			return Job{}, explain(err)
		}
	}

	return m.enqueue(f, &record{Job: Job{Kind: copying, Name: item.Name, Folder: Folder{to.Root, target}}, From: from, Source: source}), nil
}

// persist tries again what a poor network cut. What is refused is final.
func (m *Manager) persist(ctx context.Context, do func() error) error {
	for failures := 1; ; failures++ {
		err := do()
		var final permanent

		if err == nil || errors.As(err, &final) || !errors.Is(err, errFriendSilent) && !errors.Is(err, errCloudSilent) || failures >= tries {
			return err
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.backoff << failures):
		}
	}
}

func (m *Manager) asked(ctx context.Context, there keeper, r Request, value any) error {
	return m.persist(ctx, func() error {
		answer, err := there.ask(ctx, r)
		if err == nil && value != nil && json.Unmarshal(answer.Data, value) != nil {
			err = errFriendSilent
		}

		return err
	})
}

// sideBySide does something for all, several at a time, and gives up at the first that fails.
func sideBySide[T any](ctx context.Context, lanes int, all []T, do func(context.Context, T) error) error {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var running sync.WaitGroup
	next := make(chan T)

	for range min(lanes, len(all)) {
		running.Go(func() {
			for one := range next {
				if _, err := contained(func() (any, error) { return nil, do(ctx, one) }); err != nil {
					stop(err)

					return
				}
			}
		})
	}

	for _, one := range all {
		select {
		case next <- one:
			continue
		case <-ctx.Done():
		}
		break
	}
	close(next)
	running.Wait()

	return context.Cause(ctx)
}

// oneByOne lets several count at the same time.
func oneByOne(progress func(int64)) func(int64) {
	var mu sync.Mutex

	return func(n int64) {
		mu.Lock()
		defer mu.Unlock()
		progress(n)
	}
}

// tree lists what is copied from there, the folders before what they hold. Its names are checked: they become names here.
func (m *Manager) tree(ctx context.Context, there keeper, share, source string) ([]farNode, int64, error) {
	var top Properties
	dir, name := path.Split(source)

	if err := m.asked(ctx, there, Request{Op: "info", Folder: Folder{Root: share}, Change: Change{Items: []Item{{dir, name}}}}, &top); err != nil {
		return nil, 0, err
	}
	first := farNode{name: ".", folder: top.Folder, size: top.Size}

	if top.Modified != nil {
		first.modified = *top.Modified
	}

	if !top.Folder {
		return []farNode{first}, top.Size, nil
	}
	nodes, total := []farNode{first}, int64(0)

	for i := 0; i < len(nodes); i++ {
		if !nodes[i].folder {
			continue
		}

		if strings.Count(nodes[i].name, "/") >= mostDepth {
			return nil, 0, errors.New("too many files at once")
		}

		for offset := 0; ; {
			var page Page

			if err := m.asked(ctx, there, Request{Op: "browse", Folder: Folder{share, path.Join(source, nodes[i].name)}, View: View{Offset: int64(offset)}}, &page); err != nil {
				return nil, 0, err
			}

			for _, e := range page.Entries {
				below, err := Item{strings.TrimPrefix(nodes[i].name, "."), e.Name}.path()
				if err != nil || e.Partial || e.Link && e.Folder || e.Size < 0 { // a link may lead to where it is itself
					continue
				}

				if nodes = append(nodes, farNode{below, e.Folder, e.Size, e.Modified}); len(nodes) > mostNodes {
					return nil, 0, errors.New("too many files at once")
				}

				if !e.Folder {
					total += e.Size
				}
			}

			if offset += len(page.Entries); len(page.Entries) == 0 || offset >= page.Total {
				break
			}
		}
	}

	return nodes, total, nil
}

func (m *Manager) fromAway(ctx context.Context, r *record) (string, error) {
	there, share, err := m.away(r.From)
	if err != nil {
		return "", err
	}
	target, err := m.goal(r)
	if err != nil {
		return "", err
	}
	defer target.Close()
	nodes, total, err := m.tree(ctx, there, share, r.Source)
	if err != nil {
		return "", err
	}
	m.resize(r, total)
	left := total

	for _, n := range nodes { // what an earlier attempt already wrote
		if info, err := target.Lstat(path.Join(r.part(), n.name)); err == nil && !n.folder {
			left -= min(info.Size(), n.size)
		}
	}

	if uint64(max(left, 0)) > m.room(r) {
		return "", errors.New("not enough space left on this disk")
	}
	progress, files := oneByOne(r.progress()), []farNode{}

	for _, n := range nodes {
		if !n.folder {
			files = append(files, n)
		} else if err := target.MkdirAll(path.Join(r.part(), n.name), 0o755); err != nil {
			return "", explain(err)
		}
	}
	err = sideBySide(ctx, lanes, files, func(ctx context.Context, n farNode) error {
		return m.take(ctx, r, there, share, n, target, path.Join(r.part(), n.name), progress)
	})
	if err != nil {
		return "", explain(err)
	}

	for i := len(nodes) - 1; i >= 0; i-- { // folders last: filling them changes their date
		if nodes[i].folder {
			target.Chtimes(path.Join(r.part(), nodes[i].name), nodes[i].modified, nodes[i].modified)
		}
	}
	name, err := r.place(target)

	return name, explain(err)
}

// take brings one file, from where an earlier attempt stopped if it is still the same one.
func (m *Manager) take(ctx context.Context, r *record, there keeper, share string, n farNode, target *os.Root, to string, progress func(int64)) error {
	file, err := exactly(target, to, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}

	if info.Size() == n.size && info.ModTime().Sub(n.modified).Abs() < 2*time.Second {
		progress(n.size)

		return nil
	}
	mark, version, at := n.name+"|", "", int64(0)

	m.mu.Lock() // another file of the same copy may be writing it

	if known, found := strings.CutPrefix(r.Validator, mark); found {
		version, at = known, info.Size()
	}
	m.mu.Unlock()

	if err := file.Truncate(at); err != nil {
		return err
	}
	progress(at)
	dir, name := path.Split(path.Join(r.Source, n.name))

	disk := steadily(file, at)

	for changes := 0; ; {
		var piece Chunk
		err := m.persist(ctx, func() error {
			answer, err := there.ask(ctx, Request{Op: "read", Folder: Folder{share, dir}, Order: Order{Name: name}, View: View{Offset: at}})
			if err == nil {
				piece, err = answer.chunk()
			}

			return err
		})
		if err != nil && at == 0 {
			return err
		}

		if err != nil || version != "" && piece.Version != version { // another file, perhaps a shorter one: from the beginning
			var final permanent

			if changes++; changes > 3 || err != nil && !errors.As(err, &final) {
				return errors.Join(err, errors.New("the file has changed"))
			}
			if err := file.Truncate(0); err != nil {
				return err
			}
			progress(-at)
			at, version, disk = 0, "", steadily(file, 0)
			continue
		}

		if version == "" {
			if version = piece.Version; piece.Size >= bigFile {
				m.mu.Lock()
				r.Validator = mark + version
				m.save()
				m.mu.Unlock()
			}
		}

		if len(piece.data) == 0 && at < piece.Size || at+int64(len(piece.data)) > piece.Size {
			return errFriendSilent
		}

		if _, err := file.WriteAt(piece.data, at); err != nil {
			return err
		}
		at += int64(len(piece.data))
		disk.wrote(len(piece.data))
		progress(int64(len(piece.data)))

		if at == piece.Size {
			break
		}
	}
	if err := file.Sync(); err != nil {
		return err
	}

	return target.Chtimes(to, n.modified, n.modified)
}

func (m *Manager) toAway(ctx context.Context, r *record) (string, error) {
	there, share, err := m.away(r.Root)
	if err != nil {
		return "", err
	}
	source, from, err := m.origin(r, r.Source, false)
	if err != nil {
		return "", err
	}
	defer source.Close()
	nodes, total, err := m.folders.listTree(source, from, hidden, r.Opened)
	if err != nil {
		return "", explain(err)
	}
	m.resize(r, total)
	progress, name, files := oneByOne(r.progress()), r.Name, []node{}

	for _, n := range nodes {
		switch {
		case n.link != "": // it leads to somewhere here
		case !n.info.IsDir():
			files = append(files, n)
		default:
			if err := m.asked(ctx, there, Request{Op: "mkdir", Folder: Folder{share, path.Join(r.Dir, r.Name, n.name)}}, nil); err != nil {
				return "", err
			}
		}
	}
	err = sideBySide(ctx, lanes, files, func(ctx context.Context, n node) error {
		dir, called := path.Split(path.Join(r.Dir, r.Name, n.name))
		final, err := m.give(ctx, r, there, Folder{share, dir}, called, source, path.Join(from, n.name), progress)

		if n.name == "." { // it is alone
			name = final
		}

		return err
	})

	return name, err
}

func (m *Manager) give(ctx context.Context, r *record, there keeper, to Folder, name string, source *os.Root, from string, progress func(int64)) (string, error) {
	file, err := exactly(source, from, os.O_RDONLY, 0)
	if err != nil {
		return "", explain(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s|%s|%d|%d", r.ID, from, info.Size(), info.ModTime().UnixNano()))

	return there.give(ctx, to, name, hex.EncodeToString(sum[:6]), file, info, progress)
}

// give sends the file piece by piece. The mark is the number of the upload, which is how it goes on after a cut.
func (f friendly) give(ctx context.Context, to Folder, name, mark string, file *os.File, info fs.FileInfo, progress func(int64)) (string, error) {
	send := Request{Op: "write", Folder: to, Order: Order{Name: name}, View: View{Offset: -1},
		Change: Change{Upload: mark, Size: info.Size(), Modified: info.ModTime().UnixMilli()}, piece: []byte{}}
	buffer, at := make([]byte, maxChunk), int64(0)

	for same := 0; same < 5; {
		var got Received

		if err := f.m.asked(ctx, f, send, &got); err != nil {
			return "", err
		}

		if got.Name != "" {
			progress(info.Size() - at)

			return got.Name, nil
		}

		if got.Received < 0 || got.Received > info.Size() {
			return "", errFriendSilent
		}

		if same++; got.Received != at {
			same = 0
		}
		progress(got.Received - at)
		at = got.Received
		n, err := file.ReadAt(buffer[:min(int64(len(buffer)), info.Size()-at)], at)
		if err != nil && !errors.Is(err, io.EOF) {
			return "", explain(err)
		}
		send.Offset, send.piece = at, buffer[:n]
	}

	return "", errFriendSilent
}
