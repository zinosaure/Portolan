package main

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// Docker mounts each place by itself, and the kernel refuses to rename from one mount to another even when both are folders of one
// disk. What would take an instant became a copy: of Downloads into the home folder it is in, for example. But one of the places may
// hold both folders, under another path. Going through that one, a rename is enough.

// mount is which disk, the folder of that disk it shows, and where; then its kind of file system, and what it says it is on.
type mount struct{ disk, root, point, system, source string }

func mounts() (all []mount) {
	text, _ := os.ReadFile("/proc/self/mountinfo")

	for line := range strings.Lines(string(text)) {
		fields := strings.Fields(line)
		end := slices.Index(fields, "-") // of the options, which vary in number

		if end > 4 && len(fields) > end+2 {
			all = append(all, mount{fields[2], unescape(fields[3]), unescape(fields[4]), fields[end+1], unescape(fields[end+2])})
		}
	}

	return all
}

// unescape reads the spaces, tabs, line breaks and backslashes of mountinfo.
var unescape = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace

// under is the rest of a path below another, "." for itself.
func under(base, name string) (string, bool) {
	rest, inside := strings.CutPrefix(name, strings.TrimSuffix(base, "/"))
	if !inside || rest != "" && rest[0] != '/' {
		return "", false
	}

	return path.Clean("./" + rest), true
}

// onDisk says by which mount a folder is seen, and its path on that disk.
func onDisk(all []mount, name string) (by mount, inside string) {
	longest := -1

	for _, m := range all { // the last one mounted at a point hides the others
		if rest, found := under(m.point, name); found && len(m.point) >= longest {
			longest, by, inside = len(m.point), m, path.Join(m.root, rest)
		}
	}

	return by, inside
}

// together opens two folders again through a place that holds both, when there is one. They are compared with the first ones: another
// mount may hide what the path would lead to.
func (f *Folders) together(from, to *os.Root) (a, b *os.Root, found bool) {
	names := [2]string{}

	for i, one := range []*os.Root{from, to} {
		name, err := realRoot(one)
		if err != nil {
			return nil, nil, false
		}
		names[i] = name
	}
	all := mounts()
	one, first := onDisk(all, names[0])
	other, second := onDisk(all, names[1])

	if one.disk == "" || one.disk != other.disk {
		return nil, nil, false
	}

	for _, m := range all {
		below, holds := under(m.root, first)
		beside, both := under(m.root, second)

		if _, ours := under(f.base, m.point); !ours || m.disk != one.disk || !holds || !both {
			continue
		}

		if a = sameFolder(from, filepath.Join(m.point, below)); a == nil {
			continue
		}

		if b = sameFolder(to, filepath.Join(m.point, beside)); b != nil {
			return a, b, true
		}
		a.Close()
	}

	return nil, nil, false
}

func sameFolder(as *os.Root, name string) *os.Root {
	found, err := os.OpenRoot(name)
	if err != nil {
		return nil
	}
	wanted, err := as.Stat(".")
	got, failed := found.Stat(".")

	if err != nil || failed != nil || !os.SameFile(wanted, got) {
		found.Close()

		return nil
	}

	return found
}

// put renames into another folder as "name", or "name (2)" and so on, by the way that works. The error is syscall.EXDEV when only a
// copy will do.
func (f *Folders) put(from *os.Root, item string, to *os.Root, name string) (string, error) {
	final, err := place(from, item, to, name)
	if !errors.Is(err, syscall.EXDEV) {
		return final, err
	}
	a, b, found := f.together(from, to)
	if !found {
		return "", err
	}
	defer a.Close()
	defer b.Close()

	return place(a, item, b, name)
}
