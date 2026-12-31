package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// What is written waits in memory until the disk takes it, and that memory counts as the container's. From a fast disk to a slow one it
// filled the whole of it in a second, and the kernel, finding nothing it could give back, killed the server: three times during the
// move of one 28 GB file. So large files go to the disk as they are written, and the other programs wait when too much is on its way.

const (
	window     = 64 << 20
	syncBefore = 1 // of sync_file_range
	syncWrite  = 2
	syncAfter  = 4
	syncfs     = 306 // x86-64
	cloning    = 0x40049409
	pieces     = 4 // read ahead of the writing
	large      = 4 << 20
	cgroup     = "/sys/fs/cgroup/memory."
)

// steady follows a file being written, and keeps it at most two windows ahead of its disk.
type steady struct {
	file             *os.File
	at, begun, ahead int64 // where the writing is, where the window begins, how large the one before was
}

func steadily(file *os.File, at int64) *steady { return &steady{file: file, at: at, begun: at} }

func (s *steady) Write(p []byte) (int, error) {
	n, err := s.file.Write(p)
	s.wrote(n)

	return n, err
}

func (s *steady) wrote(n int) {
	if s.at += int64(n); s.at-s.begun < window {
		return
	}
	fd := int(s.file.Fd())
	err := syscall.SyncFileRange(fd, s.begun, s.at-s.begun, syncWrite)

	if err == nil && s.ahead > 0 {
		err = syscall.SyncFileRange(fd, s.begun-s.ahead, s.ahead, syncBefore|syncWrite|syncAfter)
	}
	if err != nil { // not on every kind of disk
		syscall.Fdatasync(fd)
	}
	s.ahead, s.begun = s.at-s.begun, s.at
}

// waiting is the memory taken by what is written and not on the disk yet, out of what the container may use. No limit: 0, 0.
func waiting() (dirty, limit int64) {
	text, err := os.ReadFile(cgroup + "max")
	if err != nil {
		return 0, 0
	}

	if limit, err = strconv.ParseInt(strings.TrimSpace(string(text)), 10, 64); err != nil {
		return 0, 0
	}
	stat, _ := os.ReadFile(cgroup + "stat")

	for line := range bytes.Lines(stat) {
		if value, found := bytes.CutPrefix(line, []byte("file_dirty ")); found {
			dirty, _ = strconv.ParseInt(string(bytes.TrimSpace(value)), 10, 64)
		}
	}

	return dirty, limit
}

// held is for a program that writes by itself in this folder: it is stopped while the disk catches up. To call once it has started;
// what it returns, once it has ended.
func held(command *exec.Cmd, folder *os.Root) (release func()) {
	if _, limit := waiting(); limit == 0 {
		return func() {}
	}
	where, err := folder.Open(".")
	if err != nil {
		return func() {}
	}
	pid := command.Process.Pid

	if command.SysProcAttr != nil && command.SysProcAttr.Setpgid { // with those it starts
		pid = -pid
	}
	ended, gone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		defer where.Close()

		for {
			select {
			case <-ended:
				return
			case <-time.After(50 * time.Millisecond):
			}

			if dirty, limit := waiting(); dirty > limit/3 {
				syscall.Kill(pid, syscall.SIGSTOP)
				syscall.Syscall(syncfs, where.Fd(), 0, 0)
				syscall.Kill(pid, syscall.SIGCONT)
			}
		}
	}()

	return func() { close(ended); <-gone }
}

// settle has the disk of a folder keep all that was written on it.
func settle(folder *os.Root) error {
	where, err := folder.Open(".")
	if err != nil {
		return err
	}
	defer where.Close()

	if _, _, code := syscall.Syscall(syncfs, where.Fd(), 0, 0); code != 0 {
		return &os.PathError{Op: "sync", Path: folder.Name(), Err: code}
	}

	return nil
}

// clone copies a file without copying it, on the disks that know how to share (btrfs, XFS).
func clone(in, out *os.File) bool {
	_, _, code := syscall.Syscall(syscall.SYS_IOCTL, out.Fd(), cloning, in.Fd())

	return code == 0
}

var buffers = sync.Pool{New: func() any { return make([]byte, large) }}

// pour copies the rest of a file. One disk is read while the other writes, for those that are worth it: one after the other, each
// would wait for the other half of the time.
func pour(ctx context.Context, in io.Reader, out io.Writer, left int64, progress func(int64)) error {
	if left <= 2*large {
		buffer := buffers.Get().([]byte)
		defer buffers.Put(buffer)

		for {
			n, err := in.Read(buffer)

			if _, failed := out.Write(buffer[:n]); failed != nil {
				return failed
			}
			progress(int64(n))

			if errors.Is(err, io.EOF) {
				return nil
			}

			if err = errors.Join(err, ctx.Err()); err != nil {
				return err
			}
		}
	}
	type piece struct {
		data []byte
		size int
		err  error
	}
	ctx, stop := context.WithCancel(ctx)
	full, free := make(chan piece, pieces), make(chan []byte, pieces)
	var reading sync.WaitGroup
	defer reading.Wait() // it holds the file
	defer stop()

	for range pieces {
		free <- make([]byte, large)
	}
	reading.Go(func() {
		defer close(full)

		for {
			select {
			case <-ctx.Done():
				return
			case buffer := <-free:
				n, err := io.ReadFull(in, buffer)
				full <- piece{buffer, n, err}

				if err != nil {
					return
				}
			}
		}
	})

	for one := range full {
		_, failed := out.Write(one.data[:one.size])
		progress(int64(one.size))

		if errors.Is(one.err, io.EOF) || errors.Is(one.err, io.ErrUnexpectedEOF) {
			return failed
		}

		if err := errors.Join(failed, one.err, ctx.Err()); err != nil {
			return err
		}
		free <- one.data
	}

	return ctx.Err()
}
