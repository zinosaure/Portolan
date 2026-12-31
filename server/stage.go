package main

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path"
	"slices"
)

// A download for a cloud first comes here whole, out of sight, in the place that has the most room, and is then sent on. A site that is cut and
// asked again, a video in pieces, an unknown size: a cloud would take none of these as they come.
const staging = ".portolan-sending"

func (f *Folders) roomiest() (string, error) {
	roots, err := f.Roots()
	if err != nil || len(roots) == 0 {
		return "", errUnknownFolder
	}

	return slices.MaxFunc(roots, func(a, b RootInfo) int {
		if a.Free < b.Free {
			return -1
		}

		return 1
	}).Name, nil
}

// stage opens the folder that such a job has for itself.
func (m *Manager) stage(r *record) (*os.Root, error) {
	root, err := m.folders.open(r.Stage)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir := path.Join(staging, r.ID)

	if err := root.MkdirAll(dir, 0o700); err != nil {
		return nil, explain(err)
	}
	own, err := root.OpenRoot(dir)

	return own, explain(err)
}

func (m *Manager) unstage(r *record) {
	root, err := m.folders.open(r.Stage)
	if err != nil {
		return
	}
	defer root.Close()
	if err := root.RemoveAll(path.Join(staging, r.ID)); err != nil {
		log.Printf("not cleared: %v", err)
	}
	root.Remove(staging) // unless there are others
}

// forward sends on what was downloaded. After a pause or a restart it is not downloaded again.
func (m *Manager) forward(ctx context.Context, r *record) (string, error) {
	there, share, err := m.away(r.Root)
	if err != nil {
		return "", err
	}
	here, err := m.stage(r)
	if err != nil {
		return "", err
	}
	defer here.Close()
	info, err := here.Lstat(r.Fetched)
	if errors.Is(err, fs.ErrNotExist) { // someone cleared the folder: from the beginning, the next time
		m.fetched(r, "")
	}
	if err != nil {
		return "", explain(err)
	}
	m.resize(r, info.Size())
	r.sending.Store(true)
	name, err := m.give(ctx, r, there, Folder{share, r.Dir}, r.Fetched, here, r.Fetched, oneByOne(r.progress()))
	if err == nil {
		m.unstage(r)
	}

	return name, err
}

func (m *Manager) fetched(r *record, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r.Fetched = name
	m.save()
}
