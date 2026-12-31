package main

import (
	"os"
	"path/filepath"
	"testing"
)

// computer is a /sys as the kernel would make it, for disks of all kinds.
func computer(t *testing.T) string {
	sys := t.TempDir()
	disk := func(number, way, name string, about map[string]string, parts ...string) {
		at := "/devices/" + way + "/block/" + name

		if way == "" {
			at = "/devices/virtual/block/" + name
		}

		for file, says := range about {
			files(t, sys, map[string]string{at + "/" + file: says + "\n"})
		}
		os.MkdirAll(sys+at+"/slaves", 0o755)
		os.MkdirAll(sys+"/dev/block", 0o755)
		os.MkdirAll(sys+"/class/block", 0o755)
		os.Symlink(sys+at, sys+"/class/block/"+name)
		os.Symlink(sys+at, sys+"/dev/block/"+number)

		for i := 0; i+1 < len(parts); i += 2 {
			files(t, sys, map[string]string{at + "/" + parts[i+1] + "/partition": "1\n"})
			os.Symlink(sys+at+"/"+parts[i+1], sys+"/class/block/"+parts[i+1])
			os.Symlink(sys+at+"/"+parts[i+1], sys+"/dev/block/"+parts[i])
		}
	}
	made := func(number, name string, about map[string]string, of ...string) {
		disk(number, "", name, about)

		for _, one := range of {
			real, err := filepath.EvalSymlinks(sys + "/class/block/" + one)
			if err != nil {
				t.Fatal(err)
			}
			os.Symlink(real, sys+"/devices/virtual/block/"+name+"/slaves/"+one)
		}
	}
	const turns, model, maker = "queue/rotational", "device/model", "device/vendor"
	disk("8:0", "pci0000:00/0000:02:00.1/ata2/host1/target1:0:0/1:0:0:0", "sda", map[string]string{turns: "1", model: "ST4000DM004-2U91", maker: "ATA     "}, "8:1", "sda1", "8:2", "sda2")
	disk("8:16", "pci0000:00/0000:02:00.1/ata3/host2/target2:0:0/2:0:0:0", "sdb", map[string]string{turns: "1", model: "ST4000DM005", maker: "ATA"}, "8:17", "sdb1")
	disk("8:32", "pci0000:00/0000:02:00.1/ata4/host3/target3:0:0/3:0:0:0", "sdc", map[string]string{turns: "0", model: "CT500MX500SSD1", maker: "ATA"}, "8:33", "sdc1")
	disk("8:48", "pci0000:00/usb2/2-1/2-1:1.0/host6/target6:0:0/6:0:0:0", "sdd", map[string]string{turns: "1", model: "Elements 25A3   ", maker: "WD      "}, "8:49", "sdd1")
	disk("8:64", "pci0000:00/0000:03:00.0/host7/port-7:0/end_device-7:0/target7:0:0/7:0:0:0", "sde", map[string]string{turns: "1", model: "HUS726T4TAL", maker: "HGST"})
	disk("8:80", "pci0000:00/0000:02:00.1/ata5/host4/target4:0:0/4:0:0:0", "sdf", map[string]string{turns: "1", model: "QEMU HARDDISK", maker: "ATA"})
	disk("8:96", "platform/host9/session1/target9:0:0/9:0:0:1", "sdg", map[string]string{turns: "1", model: "disk", maker: "IET"})
	disk("259:0", "pci0000:00/0000:05:00.0/nvme/nvme1", "nvme1n1", map[string]string{turns: "0", model: "CT2000P310SSD8    "}, "259:3", "nvme1n1p2", "259:4", "nvme1n1p3")
	disk("179:0", "platform/emmc2bus/fe340000.mmc/mmc_host/mmc0/mmc0:aaaa", "mmcblk0", map[string]string{turns: "0"}, "179:2", "mmcblk0p2")
	disk("252:0", "pci0000:00/0000:00:05.0/virtio1", "vda", map[string]string{turns: "1", maker: "0x1af4"}, "252:1", "vda1")
	disk("7:0", "", "loop0", map[string]string{turns: "1"})
	made("253:0", "dm-0", map[string]string{"dm/name": "luks-1", turns: "0"}, "nvme1n1p3")
	made("253:1", "dm-1", map[string]string{"dm/name": "vg-films", turns: "1"}, "sda1", "sda2")
	made("9:0", "md0", map[string]string{turns: "1"}, "sda1", "sdb1")
	made("9:1", "md1", map[string]string{turns: "1"}, "sda1", "sdc1")

	return sys
}

func TestDrives(t *testing.T) {
	sys := computer(t)

	for _, c := range []struct {
		disk, system, source string
		want                 Drive
	}{
		{"8:1", "ext4", "/dev/sda1", Drive{"hdd", true, "ST4000DM004-2U91", 0}},
		{"8:33", "ext4", "/dev/sdc1", Drive{"ssd", true, "CT500MX500SSD1", 0}},
		{"8:49", "fuseblk", "/dev/sdd1", Drive{"usb", false, "WD Elements 25A3", 0}},
		{"8:64", "xfs", "/dev/sde", Drive{"hdd", false, "HGST HUS726T4TAL", 0}},
		{"8:96", "ext4", "/dev/sdg", Drive{"network", false, "IET disk", 0}},
		{"259:3", "ext4", "/dev/nvme1n1p2", Drive{"nvme", false, "CT2000P310SSD8", 0}},
		{"179:2", "ext4", "/dev/root", Drive{"card", false, "", 0}},
		{"253:0", "ext4", "/dev/mapper/luks-1", Drive{"nvme", false, "CT2000P310SSD8", 0}},
		{"0:45", "btrfs", "/dev/mapper/luks-1", Drive{"nvme", false, "CT2000P310SSD8", 0}},
		{"0:46", "btrfs", "/dev/sdb1", Drive{"hdd", true, "ST4000DM005", 0}},
		{"253:1", "ext4", "/dev/mapper/vg-films", Drive{"hdd", true, "ST4000DM004-2U91", 0}}, // two parts of one disk
		{"9:0", "ext4", "/dev/md0", Drive{"hdd", true, "", 2}},
		{"0:50", "nfs4", "192.0.2.4:/films", Drive{Kind: "network"}},
		{"0:51", "cifs", "//192.0.2.4/films", Drive{Kind: "network"}},
		{"252:1", "ext4", "/dev/vda1", Drive{Kind: "virtual"}},
		{"8:80", "ext4", "/dev/sdf", Drive{Kind: "virtual"}},
		// Nothing sure
		{"9:1", "ext4", "/dev/md1", Drive{}}, {"7:0", "ext4", "/dev/loop0", Drive{}}, {"0:1", "overlay", "overlay", Drive{}}, {"0:2", "tmpfs", "tmpfs", Drive{}},
		{"0:3", "zfs", "tank/sda1", Drive{}}, {"0:4", "fakeowner", "/run/host_mark/Users", Drive{}}, {"", "", "", Drive{}},
	} {
		if got := driveOf(sys, mount{disk: c.disk, system: c.system, source: c.source}); got != c.want {
			t.Errorf("%s on %s:\n got %+v\nwant %+v", c.source, c.disk, got, c.want)
		}
	}
}

func TestPlacesInOneAnother(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"Home/Downloads/x": "", "Home/Films/y": "", "Home/.games/z": "", "Home/vault/" + marker: "", "Home/vault/in/s": "", "other/covered": ""})
	all := []mount{{"259:3", "/home/me", dir + "/Home", "ext4", "/dev/sda1"}, {"259:4", "/", dir + "/Disk", "ext4", "/dev/sda2"}}

	for name, to := range map[string][2]string{"Downloads": {"Downloads", "Home/Downloads"}, "Games": {".games", "Home/.games"}, "Secret": {"vault/in", "Home/vault/in"},
		"Films": {"Films", "other"}, "Again": {"Downloads", "Home/Downloads"}} { // a link does for the tests what a mount does in the container
		os.Symlink(dir+"/"+to[1], dir+"/"+name)
		all = append(all, mount{"259:3", "/home/me/" + to[0], dir + "/" + name, "ext4", "/dev/sda1"})
	}
	os.Mkdir(dir+"/Disk", 0o755)
	f := &Folders{base: dir}
	within := func(change func(*Place)) map[string]string {
		var places []Place

		for _, name := range []string{"Again", "Disk", "Downloads", "Films", "Games", "Home", "Secret"} {
			p := Place{Name: name}
			change(&p)
			places = append(places, p)
		}
		got := map[string]string{}

		for i, p := range f.arrange(places, all) {
			if got[p.Name] = p.Within; i == 0 && p.Name != "Home" {
				t.Error("first", p.Name)
			}
		}

		return got
	}
	got := within(func(*Place) {})

	// Films is covered by another folder there, Games is where nobody sees it, Secret asks for a code there and not here.
	for name, want := range map[string]string{"Home": "", "Downloads": "Home", "Again": "Home", "Disk": "", "Films": "", "Games": "", "Secret": ""} {
		if got[name] != want {
			t.Errorf("%s is in %q, not %q", name, got[name], want)
		}
	}
	f.readOnly = dir

	if got := within(func(p *Place) { p.ReadOnly = p.Name == "Home" }); got["Downloads"] != "Again" || got["Again"] != "" { // one can do less there
		t.Error(got)
	}
	home := Place{Name: "Attic", Path: "/home/me"}

	if !home.isHome() || (Place{Name: "Films", Path: "/home/me/films"}).isHome() || (Place{Name: "Disk", Path: "/mnt/disk"}).isHome() {
		t.Error("what is a home folder?")
	}
}
