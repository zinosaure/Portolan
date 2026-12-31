package main

import (
	"archive/zip"
	"bufio"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Zip files are written here in Go. 7-Zip reads the others, RAR included: a large C++ program fed with
// files from anywhere, hence confine.go, which lets it write nowhere but in the folder it fills.
const (
	zipping    = "zip"
	extracting = "extract"
)

var (
	errPassword      = errors.New("password required")
	errWrongPassword = errors.New("wrong password")

	// A tar inside a compressed file takes two passes, or the phone would have to extract twice.
	packedTar = regexp.MustCompile(`(?i)(?:\.tar\.|\.t)(gz|bz2|bz|xz|zst|gzip)$`)
	volume    = regexp.MustCompile(`(?i)\.part(\d+)\.rar$`)
	ending    = regexp.MustCompile(`(?i)(\.part\d+\.rar|\.tar\.\w+|\.(zip|7z)\.\d+|\.[a-z0-9]{1,5})$`)
	// What follows the name in the parts of one archive.
	several = regexp.MustCompile(`(?i)(\.part\d+\.rar|\.\d{3,}|\.[rsz]\d\d+|\.rar|\.zip)$`)
	percent = regexp.MustCompile(`(\d+)%`)

	// Compressing these again takes long and gains nothing.
	compressed = regexp.MustCompile(`(?i)\.(mp4|mkv|avi|mov|webm|m4v|ts|mp3|m4a|aac|ogg|opus|flac|jpe?g|png|webp|gif|heic|zip|rar|7z|gz|xz|bz2|zst|apk|jar|docx|xlsx|pptx|epub)$`)
)

// Compress queues a zip of the items. The hidden files are only in it when one sees them. The originals stay.
func (m *Manager) Compress(f *Folders, from string, items []Item, to Folder, name string, hidden bool) (Job, error) {
	if len(items) == 0 {
		return Job{}, errors.New("nothing to compress")
	}
	var sources []string

	for _, i := range items {
		source, err := f.path(i)
		if err != nil {
			return Job{}, err
		}
		folder, err := f.parent(from, i, false)
		if err != nil {
			return Job{}, explain(err)
		}
		_, err = folder.Lstat(i.Name)
		folder.Close()

		if err != nil {
			return Job{}, explain(err)
		}
		sources = append(sources, source)
	}

	if name == "" {
		name = items[0].Name
	}

	if name = fileName(name, "", ""); !strings.EqualFold(path.Ext(name), ".zip") {
		name += ".zip"
	}

	return m.queue(f, &record{Job: Job{Kind: zipping, Name: name, Folder: to}, From: from, Sources: sources, Hidden: hidden && f.all})
}

// Extract queues an archive to be opened in a new folder of its own.
func (m *Manager) Extract(f *Folders, from string, item Item, to Folder, password string) (Job, error) {
	folder, err := f.parent(from, item, false)
	if err != nil {
		return Job{}, explain(err)
	}
	defer folder.Close()
	name := item.Name

	if part := volume.FindStringSubmatchIndex(name); part != nil { // any part stands for the first
		first := name[:part[2]] + fmt.Sprintf("%0*d", part[3]-part[2], 1) + name[part[3]:]
		if _, err := folder.Lstat(first); err != nil {
			return Job{}, errors.New("the first part of the archive is missing")
		}
		name = first
	}
	file, err := f.openFile(from, path.Join(clean(item.Dir), name))
	if err != nil {
		return Job{}, errors.New("this is not an archive")
	}
	info, err := file.Stat()
	file.Close()

	if err != nil {
		return Job{}, explain(err)
	}
	source, err := f.path(Item{item.Dir, name})
	if err != nil {
		return Job{}, err
	}
	r := &record{Job: Job{Kind: extracting, Folder: to, Size: info.Size()}, From: from, Source: source, Password: password}
	if r.Name = ending.ReplaceAllString(name, ""); r.Name == "" {
		r.Name = item.Name
	}

	if !packedTar.MatchString(name) {
		ctx, stop := context.WithTimeout(m.ctx, 15*time.Second) // the phone is waiting for the answer
		defer stop()
		size, err := listArchive(ctx, folder, name, password)
		if err != nil && ctx.Err() == nil {
			return Job{}, err
		}
		if err == nil { // otherwise the size of the archive itself will do
			r.Size = size
		}
	}

	return m.queue(f, r)
}

// queue makes the folder a job will fill, and adds it.
func (m *Manager) queue(f *Folders, r *record) (Job, error) {
	dir, err := f.visible(r.Dir)
	if err != nil {
		return Job{}, err
	}
	if err := f.Make(Folder{r.Root, dir}); err != nil {
		return Job{}, err
	}
	r.Dir = dir

	return m.enqueue(f, r), nil
}

// volumes are the files that make one archive: itself, and those named as the rest of it. 7-Zip gets to read no other,
// since some formats can name any file as a part of themselves.
func volumes(root *os.Root, name string) ([]string, error) {
	all := []string{name}
	stem := several.ReplaceAllString(name, "")
	if stem == name {
		return all, nil
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, explain(err)
	}

	for _, e := range entries {
		if e.Name() != name && e.Type().IsRegular() && several.ReplaceAllString(e.Name(), "") == stem {
			all = append(all, e.Name())
		}
	}

	if len(all) > 500 {
		return nil, errors.New("unsupported format")
	}

	return all, nil
}

// compress starts over after an interruption: a zip cannot be continued.
func (m *Manager) compress(ctx context.Context, r *record) (string, error) {
	target, err := m.goal(r)
	if err != nil {
		return "", err
	}
	defer target.Close()
	type tree struct {
		root  *os.Root
		from  string
		nodes []node
	}
	var trees []tree // before the zip exists, so that it never finds itself
	var total int64
	leaves := hidden

	if r.Hidden {
		leaves = m.folders.hides
	}

	for _, s := range r.Sources {
		root, from, err := m.origin(r, s, false)
		if err != nil {
			return "", err
		}
		defer root.Close()
		nodes, size, err := m.folders.listTree(root, from, leaves, r.Opened)
		if err != nil {
			return "", explain(err)
		}
		trees, total = append(trees, tree{root, from, nodes}), total+size
	}
	m.resize(r, total)
	out, err := exactly(target, r.part(), os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return "", explain(err)
	}
	defer out.Close()
	if err := out.Truncate(0); err != nil {
		return "", explain(err)
	}
	progress := r.progress()
	buffered := bufio.NewWriterSize(steadily(out, 0), 1<<20)
	archive := zip.NewWriter(buffered)
	archive.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	written, taken := int64(0), map[string]bool{}

	for _, t := range trees {
		top := t.from

		for n := 2; taken[top]; n++ { // search results from two folders can share a name
			top = fmt.Sprintf("%d - %s", n, t.from)
		}
		taken[top] = true

		for _, n := range t.nodes {
			err := addToZip(ctx, archive, t.root, path.Join(t.from, n.name), path.Join(top, n.name), n, func(read int64) error {
				progress(read)

				if written += read; written >= 64<<20 {
					written = 0

					if m.folders.Free(r.Root) == 0 {
						return syscall.ENOSPC
					}
				}

				return nil
			})
			if err != nil {
				return "", explain(err)
			}
		}
	}
	if err := errors.Join(archive.Close(), buffered.Flush(), out.Sync()); err != nil {
		return "", explain(err)
	}
	name, err := place(target, r.part(), target, r.Name)

	return name, explain(err)
}

func addToZip(ctx context.Context, archive *zip.Writer, root *os.Root, from, name string, n node, progress func(int64) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	header, err := zip.FileInfoHeader(n.info)
	if err != nil {
		return err
	}
	header.Name, header.Method = name, zip.Deflate

	switch {
	case n.info.IsDir():
		header.Name, header.Method = name+"/", zip.Store
	case n.link != "" || compressed.MatchString(name):
		header.Method = zip.Store
	}
	out, err := archive.CreateHeader(header)
	if err != nil || n.info.IsDir() {
		return err
	}

	if n.link != "" {
		_, err := io.WriteString(out, n.link)

		return err
	}
	in, err := exactly(root, from, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	_, err = io.CopyBuffer(struct{ io.Writer }{out}, struct{ io.Reader }{counted{ctx, in, progress}}, make([]byte, 1<<20))

	return err
}

// counted tells how much was read, and stops with its context.
type counted struct {
	ctx      context.Context
	in       io.Reader
	progress func(int64) error
}

func (c counted) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.in.Read(p)
	if failed := c.progress(int64(n)); failed != nil {
		return n, failed
	}

	return n, err
}

// extract starts over after an interruption.
func (m *Manager) extract(ctx context.Context, r *record) (name string, err error) {
	source, from, err := m.origin(r, r.Source, false)
	if err != nil {
		return "", err
	}
	defer source.Close()
	target, err := m.goal(r)
	if err != nil {
		return "", err
	}
	defer target.Close()
	if err := target.RemoveAll(r.part()); err != nil {
		return "", explain(err)
	}
	if err := target.Mkdir(r.part(), 0o755); err != nil {
		return "", explain(err)
	}
	defer func() {
		if err != nil { // half an archive is of no use
			target.RemoveAll(r.part())
		}
	}()
	if !packedTar.MatchString(r.Source) && uint64(r.Size) > m.folders.Free(r.Root) {
		return "", explain(syscall.ENOSPC)
	}

	// What an archive says of its size is only a promise, so the space left is watched too.
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
				if m.folders.Free(r.Root) == 0 {
					stop(syscall.ENOSPC)
				}
			}
		}
	}()
	r.received.Store(0)

	if packedTar.MatchString(r.Source) {
		err = unpackTar(ctx, source, from, target, r.part(), r.progress())
	} else {
		err = unpack(ctx, source, from, target, r.part(), r.Password, r.Size, r.progress())
	}

	if cause := context.Cause(ctx); cause != nil {
		err = cause
	}
	if err != nil {
		return "", explain(err)
	}
	if err := tidy(target, r.part()); err != nil {
		return "", explain(err)
	}

	return m.unwrap(target, r)
}

// unwrap avoids "Holidays/Holidays": an archive holding one thing gives that thing.
func (m *Manager) unwrap(target *os.Root, r *record) (string, error) {
	entries, err := fs.ReadDir(target.FS(), r.part())
	if err != nil {
		return "", explain(err)
	}

	if len(entries) == 0 {
		return "", errors.New("empty archive")
	}

	if only := entries[0]; len(entries) == 1 && !hidden(only.Name()) {
		name, err := place(target, path.Join(r.part(), only.Name()), target, only.Name())
		if err == nil {
			target.Remove(r.part())
		}

		return name, explain(err)
	}
	name, err := place(target, r.part(), target, r.Name)

	return name, explain(err)
}

// tidy removes the links that lead out of the extracted folder, or nowhere: moved later, those could lead to
// something. It makes the rest usable: an archive
// can hold folders nobody may open or empty.
func tidy(target *os.Root, dir string) error {
	root, err := target.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var visit func(name string) error
	visit = func(name string) error {
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}

		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			if _, err := root.Stat(name); err != nil {
				return root.Remove(name)
			}

			return nil
		case !info.IsDir():
			if !info.Mode().IsRegular() {
				return root.Remove(name)
			}

			return root.Chmod(name, info.Mode().Perm()|0o600)
		}
		if err := root.Chmod(name, info.Mode().Perm()|0o700); err != nil {
			return err
		}
		entries, err := fs.ReadDir(root.FS(), name)
		if err != nil {
			return err
		}

		for _, e := range entries {
			if err := visit(path.Join(name, e.Name())); err != nil {
				return err
			}
		}

		return nil
	}

	return visit(".")
}

// listArchive says how large the content is, or that a password is missing.
func listArchive(ctx context.Context, root *os.Root, source, password string) (int64, error) {
	parts, err := volumes(root, source)
	if err != nil {
		return 0, err
	}
	command, done, err := confined(ctx, sevenZip, confinement{source: root, reads: parts}, "l", "-slt", "-ba", "--", "/proc/self/fd/3/"+source)
	if err != nil {
		return 0, err
	}
	defer done()
	command.Stdin = strings.NewReader(password + "\n")
	var problem, remarks tail
	command.Stderr = &problem
	out, err := command.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := command.Start(); err != nil {
		return 0, err
	}
	size, locked := int64(0), false

	// Line by line: a small archive can hold millions of empty files.
	for lines := bufio.NewReaderSize(out, 64<<10); ; {
		read, cut, err := lines.ReadLine()
		if err != nil {
			break
		}

		line := string(read)
		if cut || line != "" && !strings.Contains(line, " = ") {
			remarks.Write([]byte(line + "\n"))
		}

		if value, found := strings.CutPrefix(line, "Size = "); found {
			n, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			size += n
		}
		locked = locked || strings.HasPrefix(line, "Encrypted = +")
	}
	if err := command.Wait(); err != nil {
		return 0, blame(err, problem.String()+remarks.String(), password)
	}

	if locked && password == "" {
		return 0, errPassword
	}

	return size, nil
}

// blame finds in what 7-Zip printed why it stopped.
func blame(err error, printed, password string) error {
	for _, known := range []struct {
		text  string
		cause error
	}{
		{"password", errPassword}, {"No space left", syscall.ENOSPC},
		{"Missing volume", errors.New("a part of the archive is missing")},
		{"Unexpected end", errors.New("incomplete archive")}, {"open the file as", errors.New("this archive cannot be read")},
		{"Unsupported Method", errors.New("unsupported format")}, {"CRC Failed", errors.New("damaged archive")},
		{"Data Error", errors.New("damaged archive")},
	} {
		if strings.Contains(printed, known.text) {
			if known.cause == errPassword && password != "" {
				return errWrongPassword
			}

			return known.cause
		}
	}

	return fmt.Errorf("unreadable archive (%w)", err)
}

func finished(err error) bool {
	var exit *exec.ExitError

	return err == nil || errors.As(err, &exit) && exit.ExitCode() == 1 // done, with a remark
}

func unpack(ctx context.Context, source *os.Root, from string, target *os.Root, to, password string, size int64, progress func(int64)) error {
	parts, err := volumes(source, from)
	if err != nil {
		return err
	}
	command, done, err := confined(ctx, sevenZip, confinement{source: source, reads: parts, target: target, to: to},
		"x", "-y", "-bso0", "-bsp1", "--", "/proc/self/fd/3/"+from)
	if err != nil {
		return err
	}
	defer done()
	command.Stdin = strings.NewReader(password + "\n")
	var problem tail
	command.Stderr = &problem
	out, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		return err
	}
	release := held(command, target)
	reached, buffer := int64(0), make([]byte, 4096)

	for {
		n, err := out.Read(buffer)
		if all := percent.FindAllSubmatch(buffer[:n], -1); all != nil {
			value, _ := strconv.ParseInt(string(all[len(all)-1][1]), 10, 64)
			if at := size * min(value, 100) / 100; at > reached {
				progress(at - reached)
				reached = at
			}
		}
		if err != nil {
			break
		}
	}
	release()

	if err := command.Wait(); !finished(err) {
		return blame(err, problem.String(), password)
	}
	progress(size - reached)

	return nil
}

// unpackTar decompresses with one 7-Zip and takes the tar apart with another.
func unpackTar(ctx context.Context, source *os.Root, from string, target *os.Root, to string, progress func(int64)) error {
	format := strings.ToLower(packedTar.FindStringSubmatch(from)[1])
	kind := map[string]string{"gz": "gzip", "bz2": "bzip2", "bz": "bzip2", "zst": "zstd"}[format]
	if kind == "" {
		kind = format
	}
	in, err := exactly(source, from, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	first, doneFirst, err := confined(ctx, sevenZip, confinement{}, "x", "-si", "-so", "-t"+kind)
	if err != nil {
		return err
	}
	defer doneFirst()
	second, doneSecond, err := confined(ctx, sevenZip, confinement{target: target, to: to}, "x", "-y", "-si", "-ttar", "-bso0", "-bsp0")
	if err != nil {
		return err
	}
	defer doneSecond()
	var problems [2]tail
	first.Stderr, second.Stderr = &problems[0], &problems[1]
	first.Stdin = counted{ctx, in, func(n int64) error { progress(n); return nil }}
	between, end, err := os.Pipe()
	if err != nil {
		return err
	}
	first.Stdout, second.Stdin = end, between
	started := first.Start()
	end.Close()

	if started != nil {
		between.Close()

		return started
	}
	err = second.Start()
	between.Close()
	if err == nil {
		release := held(second, target)
		err = second.Wait()
		release()
	}
	failed := first.Wait()
	if !finished(failed) && ctx.Err() == nil && len(problems[0].kept) > 0 {
		return blame(failed, problems[0].String(), "")
	}

	if !finished(err) {
		return blame(err, problems[1].String(), "")
	}

	return nil
}
