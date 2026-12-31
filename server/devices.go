package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"syscall"
)

// Device is a paired phone.
type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Key  []byte `json:"key"`
}

// Devices is read from disk on every use: the command line edits it from another process.
type Devices struct{ path string }

var errUnknownDevice = errors.New("unknown device")

func newDevice(name string) Device {
	id, key := make([]byte, 6), make([]byte, 32)
	rand.Read(id)
	rand.Read(key)

	return Device{ID: hex.EncodeToString(id), Name: name, Key: key}
}

func (s *Devices) List() ([]Device, error) {
	var all []Device
	err := readJSON(s.path, &all)

	return all, err
}

func (s *Devices) Get(id string) (Device, bool) {
	all, _ := s.List()
	i := slices.IndexFunc(all, func(d Device) bool { return d.ID == id })
	if i < 0 {
		return Device{}, false
	}

	return all[i], true
}

func (s *Devices) edit(change func([]Device) ([]Device, error)) error {
	return editJSON(s.path, func(all *[]Device) error {
		changed, err := change(*all)
		if err == nil {
			*all = changed
		}

		return err
	})
}

func (s *Devices) add(d Device) error {
	return s.edit(func(all []Device) ([]Device, error) { return append(all, d), nil })
}

func (s *Devices) Revoke(id string) error {
	return s.edit(func(all []Device) ([]Device, error) {
		kept := slices.DeleteFunc(slices.Clone(all), func(d Device) bool { return d.ID == id })
		if len(kept) == len(all) {
			return nil, errUnknownDevice
		}

		return kept, nil
	})
}

// readJSON leaves the value alone when there is no file yet.
func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = json.Unmarshal(data, value)
	}

	return err
}

// editJSON changes a file that another process, the command line, may be changing too. Nothing is written
// when change fails.
func editJSON[T any](path string, change func(*T) error) error {
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	var value T
	if err := readJSON(path, &value); err != nil {
		return err
	}
	if err := change(&value); err != nil {
		return err
	}

	return writeJSON(path, value)
}

// writeJSON replaces a file in one go, readable by its owner only: these files hold keys and cookies.
func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", data, 0o600); err != nil {
		return err
	}

	return os.Rename(path+".tmp", path)
}
