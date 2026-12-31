package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Tools keeps yt-dlp up to date: YouTube changes often, and a version a few weeks old no longer reads it.
// It comes from PyPI, the index of Python, with the checksum given there. It only ever runs confined
// (confine.go), so a bad version could neither read nor write anything of value here.
type Tools struct {
	dir    string
	client *http.Client
	index  string
}

const ripening = 24 * time.Hour // a version withdrawn at once never gets here

var plainVersion = regexp.MustCompile(`^\d+(\.\d+)+$`)

type pypi struct {
	Info struct {
		Requires []string `json:"requires_dist"`
	}
	Releases map[string][]wheel
	Urls     []wheel
}

type wheel struct {
	Name    string `json:"filename"`
	URL     string
	Yanked  bool
	Date    time.Time `json:"upload_time_iso_8601"`
	Digests struct{ SHA256 string }
}

// Keep looks for a new version twice a day.
func (t *Tools) Keep(ctx context.Context) {
	for ctx.Err() == nil {
		pause := 12 * time.Hour
		if err := t.update(ctx); err != nil {
			log.Printf("yt-dlp not updated: %v", err)
			pause = 10 * time.Minute
		}

		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

func byVersion(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")

	return slices.CompareFunc(x, y, func(a, b string) int {
		n, _ := strconv.Atoi(a)
		o, _ := strconv.Atoi(b)

		return n - o
	})
}

func (t *Tools) versions() []string {
	entries, _ := os.ReadDir(t.dir)
	var all []string

	for _, e := range entries {
		if e.IsDir() && plainVersion.MatchString(e.Name()) {
			all = append(all, e.Name())
		}
	}
	slices.SortFunc(all, byVersion)

	return all
}

// Folder is where the newest version is, or empty while there is none.
func (t *Tools) Folder() string {
	if all := t.versions(); len(all) > 0 {
		return filepath.Join(t.dir, all[len(all)-1])
	}

	return ""
}

func (t *Tools) get(ctx context.Context, address string, limit int64) ([]byte, error) {
	ctx, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	request, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, err
	}
	response, err := t.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", address, response.Status)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = errors.New(address + ": too large")
	}

	return data, err
}

func (t *Tools) about(ctx context.Context, name string) (p pypi, err error) {
	data, err := t.get(ctx, t.index+"/"+name+"/json", 64<<20)
	if err == nil {
		err = json.Unmarshal(data, &p)
	}

	return p, err
}

func (t *Tools) update(ctx context.Context) error {
	all, err := t.about(ctx, "yt-dlp")
	if err != nil {
		return err
	}
	newest := ""

	for version, files := range all.Releases {
		if plainVersion.MatchString(version) && (newest == "" || byVersion(version, newest) > 0) &&
			slices.ContainsFunc(files, func(w wheel) bool { return !w.Yanked && time.Since(w.Date) > ripening }) {
			newest = version
		}
	}
	have := t.versions()
	if newest == "" || slices.Contains(have, newest) {
		return nil
	}
	one, err := t.about(ctx, "yt-dlp/"+newest)
	if err != nil {
		return err
	}
	solver := "" // the part that answers YouTube's riddles goes with one version exactly

	for _, need := range one.Info.Requires {
		if name, version, exact := strings.Cut(strings.TrimSpace(strings.Split(need, ";")[0]), "=="); exact && name == "yt-dlp-ejs" && plainVersion.MatchString(version) {
			solver = version
		}
	}

	if solver == "" {
		return errors.New("yt-dlp-ejs is no longer named")
	}
	two, err := t.about(ctx, "yt-dlp-ejs/"+solver)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(t.dir, 0o755); err != nil {
		return err
	}
	fresh, err := os.MkdirTemp(t.dir, "new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(fresh)

	for _, p := range []pypi{one, two} {
		if err := t.unpack(ctx, p.Urls, fresh); err != nil {
			return err
		}
	}
	if err := os.Chmod(fresh, 0o755); err != nil {
		return err
	}
	if err := os.Rename(fresh, filepath.Join(t.dir, newest)); err != nil {
		return err
	}
	log.Printf("yt-dlp %s installed", newest)

	for _, old := range have[:max(0, len(have)-1)] { // the one before may still be running
		os.RemoveAll(filepath.Join(t.dir, old))
	}

	return nil
}

func (t *Tools) unpack(ctx context.Context, files []wheel, to string) error {
	i := slices.IndexFunc(files, func(w wheel) bool { return strings.HasSuffix(w.Name, "-none-any.whl") && !w.Yanked })
	if i < 0 {
		return errors.New("no wheel")
	}
	data, err := t.get(ctx, files[i].URL, 64<<20)
	if err != nil {
		return err
	}

	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != files[i].Digests.SHA256 {
		return errors.New(files[i].Name + ": wrong checksum")
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(to) // whatever the names in there
	if err != nil {
		return err
	}
	defer root.Close()

	for _, one := range archive.File {
		if !one.Mode().IsRegular() {
			continue
		}
		in, err := one.Open()
		if err != nil {
			return err
		}
		content, err := io.ReadAll(io.LimitReader(in, 64<<20))
		in.Close()
		if err != nil {
			return err
		}
		if err := root.MkdirAll(filepath.Dir(one.Name), 0o755); err != nil {
			return err
		}
		if err := root.WriteFile(one.Name, content, 0o644); err != nil {
			return err
		}
	}

	return nil
}
