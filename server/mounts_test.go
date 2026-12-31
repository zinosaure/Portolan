package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
)

func TestWhereAFolderIs(t *testing.T) {
	at := func(disk, root, point string) mount { return mount{disk: disk, root: root, point: point} }
	all := []mount{at("0:1", "/", "/"), at("259:3", "/home/me", "/browsable/Home"), at("259:3", "/home/me/Downloads", "/browsable/Downloads"), at("0:9", "/", "/browsable/Home/.ssh"),
		at("259:4", "/", "/browsable/Big disk"), at("259:4", "/shared", "/browsable/Big disk/other")}

	for name, want := range map[string][2]string{
		"/browsable/Home/x": {"259:3", "/home/me/x"}, "/browsable/Downloads": {"259:3", "/home/me/Downloads"}, "/browsable/Home/.ssh/y": {"0:9", "/y"},
		"/browsable/Homework": {"0:1", "/browsable/Homework"}, "/browsable/Big disk/other/z": {"259:4", "/shared/z"}, "/browsable/Big disk/a": {"259:4", "/a"},
	} {
		if by, inside := onDisk(all, name); by.disk != want[0] || inside != want[1] {
			t.Error(name, by, inside)
		}
	}

	if got := unescape(`/a\040b\134c`); got != `/a b\c` {
		t.Error(got)
	}

	for _, one := range [][3]string{{"/a", "/a/b", "b"}, {"/", "/a/b", "a/b"}, {"/a", "/a", "."}, {"/a", "/ab", "!"}, {"/a/b", "/a", "!"}} {
		if rest, inside := under(one[0], one[1]); inside != (one[2] != "!") || inside && rest != one[2] {
			t.Error(one, rest, inside)
		}
	}

	if len(mounts()) == 0 {
		t.Error("no mount is seen here")
	}
}

// A second name for a folder is only used when it leads to the same one.
func TestTogether(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"base/A/x/1": "1", "base/B/2": "2"})
	f := &Folders{base: "/"} // the whole disk is a place here: it holds both
	a, _ := os.OpenRoot(dir + "/base/A/x")
	b, _ := os.OpenRoot(dir + "/base/B")
	one, two, found := f.together(a, b)
	if !found {
		t.Skip("this disk is not seen from its top here")
	}

	if _, err := place(one, "1", two, "1"); err != nil {
		t.Error(err)
	}
	expect(t, dir+"/base", "A/ A/x/ B/ B/1=1 B/2=2")

	if other := sameFolder(a, dir+"/base/B"); other != nil {
		t.Error("another folder is taken for it")
	}
}

func TestPour(t *testing.T) {
	for _, size := range []int{0, 1, large, 2*large + 1, 5*large + 7} {
		data := bytes.Repeat([]byte("portolan"), size/8+1)[:size]
		var out bytes.Buffer
		told := int64(0)

		if err := pour(context.Background(), bytes.NewReader(data), &out, int64(size), func(n int64) { told += n }); err != nil || !bytes.Equal(out.Bytes(), data) || told != int64(size) {
			t.Error(size, err, out.Len(), told)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()

	if err := pour(ctx, bytes.NewReader(make([]byte, 9*large)), &bytes.Buffer{}, 9*large, func(int64) {}); err == nil {
		t.Error("it did not stop")
	}

	if err := pour(context.Background(), strings.NewReader("abc"), full{}, 100<<20, func(int64) {}); err == nil {
		t.Error("a full disk went unnoticed")
	}
}

type full struct{}

func (full) Write([]byte) (int, error) { return 0, os.ErrPermission }
