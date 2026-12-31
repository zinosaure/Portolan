package main

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Drive says what kind of disk a place is on. The kernel tells it in /sys, which a container sees too: there is a folder for each disk, and its path is
// the way the disk is plugged in (.../ata2/host1/.../block/sda, .../usb2/2-1/.../block/sdb). Where nothing sure is said, neither do we.
type Drive struct {
	Kind  string `json:"kind,omitempty"`  // nvme, ssd, hdd, usb, card, network or virtual
	SATA  bool   `json:"sata,omitempty"`  // of an ssd or an hdd
	Model string `json:"model,omitempty"` // of a disk that is alone
	Count int    `json:"count,omitempty"` // when there are several under one folder, all of a kind
}

var (
	remote = []string{"nfs", "nfs4", "cifs", "smb3", "ceph", "afs", "davfs", "fuse.sshfs", "fuse.rclone", "fuse.glusterfs", "fuse.davfs2", "fuse.s3fs"}
	madeUp = regexp.MustCompile(`(?i)qemu|vmware|vbox|virtual|msft|xen|google|persistentdisk`)
	bySATA = regexp.MustCompile(`/ata\d+/`)
	byUSB  = regexp.MustCompile(`/usb\d+/`)
)

// driveOf looks in sys, which is /sys but for the tests.
func driveOf(sys string, m mount) Drive {
	if slices.Contains(remote, m.system) {
		return Drive{Kind: "network"}
	}
	at, err := filepath.EvalSymlinks(filepath.Join(sys, "dev/block", m.disk))
	if err != nil { // btrfs numbers its volumes in its own way, but says which disk it is on
		at, err = filepath.EvalSymlinks(filepath.Join(sys, "class/block", mapped(sys, path.Base(m.source))))
	}

	if err != nil || !strings.HasPrefix(m.source, "/dev/") {
		return Drive{}
	}
	disks := slices.Compact(slices.Sorted(slices.Values(whole(at, 0))))
	first := look(disks[0])

	for _, other := range disks[1:] {
		if one := look(other); one.Kind != first.Kind || one.SATA != first.SATA {
			return Drive{}
		}
	}

	if first.Kind != "" && len(disks) > 1 {
		first.Model, first.Count = "", len(disks)
	}

	return first
}

// mapped finds dm-0 for the name that encryption or LVM shows in /dev/mapper.
func mapped(sys, name string) string {
	all, _ := filepath.Glob(filepath.Join(sys, "class/block/dm-*/dm/name"))

	for _, one := range all {
		if data, _ := os.ReadFile(one); strings.TrimSpace(string(data)) == name {
			return path.Base(path.Dir(path.Dir(one)))
		}
	}

	return name
}

// whole gives the disks under a partition, an encrypted one, a RAID...
func whole(at string, depth int) (all []string) {
	if _, err := os.Stat(filepath.Join(at, "partition")); err == nil {
		at = filepath.Dir(at)
	}
	under, _ := os.ReadDir(filepath.Join(at, "slaves"))

	for _, one := range under {
		if below, err := filepath.EvalSymlinks(filepath.Join(at, "slaves", one.Name())); err == nil && depth < 8 {
			all = append(all, whole(below, depth+1)...)
		}
	}

	if len(all) == 0 {
		return []string{at}
	}

	return all
}

func look(disk string) Drive {
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(disk, name))

		return strings.Join(strings.Fields(string(data)), " ")
	}
	maker, model := read("device/vendor"), read("device/model")
	d := Drive{Model: model}

	if maker != "" && maker != "ATA" && !strings.HasPrefix(maker, "0x") && !strings.HasPrefix(model, maker) {
		d.Model = strings.TrimSpace(maker + " " + model)
	}

	switch turns := read("queue/rotational"); {
	case strings.Contains(disk, "/virtio") || madeUp.MatchString(d.Model):
		d = Drive{Kind: "virtual"}
	case byUSB.MatchString(disk):
		d.Kind = "usb"
	case strings.HasPrefix(path.Base(disk), "nvme"):
		d.Kind = "nvme"
	case strings.Contains(disk, "/mmc_host/"):
		d.Kind = "card"
	case strings.Contains(disk, "/session") || strings.Contains(disk, "/rbd/"): // iSCSI, Ceph
		d.Kind = "network"
	case strings.Contains(disk, "/devices/virtual/") || turns == "": // a file taken for a disk, memory...
		return Drive{}
	case turns == "1":
		d.Kind = "hdd"
	default:
		d.Kind = "ssd"
	}
	d.SATA = (d.Kind == "hdd" || d.Kind == "ssd") && bySATA.MatchString(disk)

	return d
}

// isHome is for the folder of the one who lives here, which comes first.
func (p Place) isHome() bool {
	return strings.EqualFold(p.Name, "home") || p.Path == "/root" || slices.Contains([]string{"home", "homes", "Users"}, path.Base(path.Dir(p.Path)))
}

// arrange puts the home folder first, and says what each place is on. A place that is in another one, where the phones can see and do the same, says which:
// it need not be in a list beside it.
func (f *Folders) arrange(places []Place, all []mount) []Place {
	slices.SortStableFunc(places, func(a, b Place) int {
		switch first := a.isHome(); {
		case first == b.isHome():
			return 0
		case first:
			return -1
		}

		return 1
	})
	point := func(p Place) string {
		if p.ReadOnly {
			return filepath.Join(f.readOnly, p.Name)
		}

		return filepath.Join(f.base, p.Name)
	}

	for i := range places {
		mine, inside := onDisk(all, point(places[i]))
		places[i].Drive = driveOf("/sys", mine)

		for j, other := range places {
			its, there := onDisk(all, point(other))
			below, found := under(there, inside)

			if !found || i == j || mine.disk != its.disk || other.ReadOnly && !places[i].ReadOnly || below == "." && i < j {
				continue
			}

			if one, err := os.Stat(point(places[i])); err == nil && f.sees(other.Name, below, one) {
				places[i].Within = other.Name

				break
			}
		}
	}

	return places
}

// sees says whether a folder is there, open to the phones and the same: another mount can cover it.
func (f *Folders) sees(place, dir string, as os.FileInfo) bool {
	if _, err := visible(dir); err != nil {
		return false
	}
	root, err := f.as(false).reach(place, dir, false)
	if err != nil {
		return false
	}
	defer root.Close()
	found, err := root.Stat(".")

	return err == nil && os.SameFile(found, as)
}
