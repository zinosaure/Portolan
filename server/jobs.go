package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type State string

const (
	Queued  State = "queued"
	Running State = "running"
	Paused  State = "paused"
	Done    State = "done"
	Failed  State = "failed"
)

const (
	parallel   = 3
	maxCrashes = 3 // then a job is no longer started by itself: it may be what kills the server
)

// Order is what the phone intercepted.
type Order struct {
	URL         string            `json:"url"`
	Name        string            `json:"name"`
	Disposition string            `json:"disposition"`
	Type        string            `json:"type"` // Content-Type the phone was given
	Headers     map[string]string `json:"headers"`
	Stream      bool              `json:"stream"` // a video in pieces, see video.go
	Site        bool              `json:"site"`   // the page of a video, see site.go
	Sound       bool              `json:"sound"`  // only its sound
	Exit        bool              `json:"exit"`   // through the VPN of a Gluetun, as the page it was found on
	Way         string            `json:"way"`    // which one
	Below       string            `json:"below"`  // the folder it was in on its site, made again below the one chosen: addall only
}

// Job is what the phone sees. It never includes the headers.
type Job struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind,omitempty"` // copy, move, trash, restore, zip, extract, app, video or sound; empty for a download
	URL      string     `json:"url"`
	Name     string     `json:"name"`
	Folder              // where it goes
	State    State      `json:"state"`
	Error    string     `json:"error,omitempty"`
	Size     int64      `json:"size"` // 0 when the site does not say
	Received int64      `json:"received"`
	Speed    int64      `json:"speed"`              // bytes per second
	Joining  int        `json:"joining,omitempty"`  // all is here, and is being put together: how far in percent, or -1 when nothing tells
	Checking int        `json:"checking,omitempty"` // all is copied, and is being read again: how far in percent
	Sending  bool       `json:"sending,omitempty"`  // all is here, and goes on to the cloud: what is received is what is sent
	Added    time.Time  `json:"added"`
	Finished *time.Time `json:"finished,omitempty"`
}

type record struct {
	Job
	Type      string            `json:"type"`
	Part      string            `json:"part"`              // file being written
	Named     bool              `json:"named"`             // the phone chose the name; otherwise the site may
	Headers   map[string]string `json:"headers,omitempty"` // cookies: gone once the file is there
	Height    int               `json:"height,omitempty"`  // of a video, 0 for the best
	Stream    bool              `json:"stream,omitempty"`
	Site      bool              `json:"site,omitempty"`
	Sound     bool              `json:"sound,omitempty"`
	Exit      bool              `json:"exit,omitempty"`
	Way       string            `json:"way,omitempty"`
	Opened    bool              `json:"opened,omitempty"`  // a one-time code was given for it
	Secret    bool              `json:"secret,omitempty"`  // and it reaches a protected folder
	Hidden    bool              `json:"hidden,omitempty"`  // of a zip: with the hidden files
	Crashes   int               `json:"crashes,omitempty"` // times in a row the server died during it
	Validator string            `json:"validator"`         // ETag or date proving a resumed file has not changed

	// The other kinds only
	From     string   `json:"from,omitempty"`     // place of the original
	Source   string   `json:"source,omitempty"`   // its path there
	Sources  []string `json:"sources,omitempty"`  // of a zip
	Placed   string   `json:"placed,omitempty"`   // name of the finished copy, once it has one
	Password string   `json:"password,omitempty"` // of an archive: gone once it is extracted
	Trashed  *Trashed `json:"trashed,omitempty"`  // of what goes to the trash of all, or comes back from it

	// A download for a cloud only, see stage.go
	Stage   string `json:"stage,omitempty"`   // the place it goes through
	App     string `json:"app,omitempty"`     // the container a program goes to, see apps.go
	Chosen  string `json:"chosen,omitempty"`  // this program, in the folder that is copied with it
	Fetched string `json:"fetched,omitempty"` // its name there, once it is whole

	received, speed atomic.Int64
	joining         atomic.Int32
	checking        atomic.Int32
	sending         atomic.Bool
	active          bool // a goroutine still holds the .part file
	cancel          context.CancelCauseFunc
}

// measured takes in the speed of the last second. Smoothed, since the phone tells the time left from it.
func (r *record) measured(now int64) {
	if before := r.speed.Load(); before > 0 {
		now = (9*before + now) / 10
	}
	r.speed.Store(now)
}

// progress starts counting from nothing. What it returns is for one goroutine.
func (r *record) progress() func(int64) {
	r.received.Store(0)
	sampled, sample := time.Now(), int64(0)

	return func(n int64) {
		r.received.Add(n)
		sample += n

		if elapsed := time.Since(sampled); elapsed >= time.Second {
			r.measured(int64(float64(sample) / elapsed.Seconds()))
			sampled, sample = time.Now(), 0
		}
	}
}

// joins says that a long silence begins, for a large video. What it returns takes how much has been read, out of all there is.
func (r *record) joins(whole int64) func(read int64) {
	r.speed.Store(0)
	r.joining.Store(1)

	return func(read int64) { r.joining.Store(int32(min(99, 1+98*read/max(1, whole)))) }
}

// checks is the same for a copy that is read again before the original goes.
func (r *record) checks(whole int64) func(read int64) {
	r.speed.Store(0)
	r.checking.Store(1)
	sum, sampled, sample := int64(0), time.Now(), int64(0)

	return func(read int64) {
		sum += read
		sample += read

		if elapsed := time.Since(sampled); elapsed >= time.Second {
			r.measured(int64(float64(sample) / elapsed.Seconds()))
			sampled, sample = time.Now(), 0
		}
		r.checking.Store(int32(min(99, 1+98*sum/max(1, whole))))
	}
}

func (m *Manager) resize(r *record, total int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r.Size = total
	m.save()
}

type wayOut struct{}

// through has all that this job asks for go out by the VPN: never by both ways, nor by the other one when this one fails.
func (m *Manager) through(ctx context.Context, exit bool, way string) context.Context {
	if exit {
		return context.WithValue(ctx, wayOut{}, m.exits.find(way).Client())
	}

	return ctx
}

func (m *Manager) out(ctx context.Context) *http.Client {
	if client, ok := ctx.Value(wayOut{}).(*http.Client); ok {
		return client
	}

	return m.client
}

type Manager struct {
	ctx     context.Context
	path    string
	folders *Folders
	client  *http.Client
	tools   *Tools
	friends *Friends
	clouds  *Clouds
	exits   Exits         // the other ways out
	sites   bool          // whether pages of video platforms are given to yt-dlp
	stall   time.Duration // silence after which a connection is given up
	backoff time.Duration
	running sync.WaitGroup

	mu   sync.Mutex
	jobs []*record
}

var errUnknownJob = errors.New("unknown download")

func NewManager(ctx context.Context, path string, folders *Folders, client *http.Client) (*Manager, error) {
	m := &Manager{ctx: ctx, path: path, folders: folders, client: client, stall: time.Minute, backoff: time.Second,
		tools: &Tools{dir: filepath.Join(filepath.Dir(path), "tools"), client: client, index: "https://pypi.org/pypi"}}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &m.jobs)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	for _, r := range m.jobs {
		if r.State == Running { // no ordinary stop leaves it so
			r.State = Queued

			if r.Crashes++; r.Crashes >= maxCrashes {
				r.State, r.Error = Failed, "the server stopped several times during this job"
			}
		}
		r.received.Store(r.Received)
	}

	return m, nil
}

// Begin starts what waits. Not before all that a job may need is there: the clouds, the friends, the way out by the VPN, which are set after the queue is made.
func (m *Manager) Begin() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.schedule()
}

var errRemoved = permanent("removed")

// Wait returns once every download has let go of its file, after the context ends.
func (m *Manager) Wait() { m.running.Wait() }

// save and schedule run with the lock held.
func (m *Manager) save() {
	for _, r := range m.jobs {
		r.Received = r.received.Load()
	}
	if err := writeJSON(m.path, m.jobs); err != nil {
		log.Printf("jobs not saved: %v", err)
	}
}

func (m *Manager) schedule() {
	var ready []func()
	defer func() {
		m.save() // before any of them begins: one that takes the server down at once has to be found running, and counted

		for _, begin := range ready {
			m.running.Go(begin)
		}
	}()

	if m.ctx.Err() != nil {
		return
	}
	free := parallel

	for _, r := range m.jobs {
		if r.active {
			free--
		}
	}

	for _, r := range m.jobs {
		if free <= 0 {
			return
		}

		if r.State != Queued || r.active {
			continue
		}
		free--
		ctx, cancel := context.WithCancelCause(m.ctx)
		r.State, r.Error, r.active, r.cancel = Running, "", true, cancel
		ready = append(ready, func() { m.run(ctx, r) })
	}
}

var errBroken = permanent("the server failed during this job: its journal says why")

// contained keeps a panic in its job, which fails, rather than let it take the server down with all the others. It only sees its own goroutine: those that
// a job starts for its files, and for the pieces of a video, go through here too.
func contained[T any](do func() (T, error)) (done T, err error) {
	defer func() {
		if why := recover(); why != nil {
			log.Printf("a job went wrong: %v\n%s", why, debug.Stack())
			err = errBroken
		}
	}()

	return do()
}

func (m *Manager) run(ctx context.Context, r *record) {
	work := m.fetch

	switch r.Kind {
	case copying, moving, binning, restoring, installing:
		if work = m.transfer; isAway(r.From) {
			work = m.fromAway
		} else if isAway(r.Root) {
			work = m.toAway
		}
	case zipping:
		work = m.compress
	case extracting:
		work = m.extract
	case streaming, sounding:
		switch {
		case r.Site:
			work = m.site
		case r.Stream || r.Kind == streaming:
			work = m.video
		}
	}
	name, err := r.Fetched, error(nil)

	if name == "" {
		name, err = contained(func() (string, error) { return work(m.through(ctx, r.Exit, r.Way), r) })
	}

	if err == nil && r.Stage != "" {
		m.fetched(r, name)
		name, err = contained(func() (string, error) { return m.forward(ctx, r) })
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r.cancel(nil)
	r.active = false
	r.speed.Store(0)
	r.joining.Store(0)
	r.checking.Store(0)
	r.sending.Store(false)

	switch {
	case err == nil:
		now := time.Now()
		r.State, r.Error, r.Name, r.Finished, r.Headers, r.Password = Done, "", name, &now, nil, ""
	case !slices.Contains(m.jobs, r): // removed meanwhile
		m.discard(r)
	case r.State == Running && m.ctx.Err() == nil: // neither paused nor shutting down
		r.State, r.Error = Failed, err.Error()
	case r.State == Running:
		r.State, r.Crashes = Queued, 0
	}
	m.schedule()
}

func (m *Manager) discard(r *record) {
	if r.Placed != "" {
		return // the copy is complete and visible: it stays
	}

	if r.Kind == binning {
		m.folders.emptied(r.Trashed.ID)

		return
	}

	if r.Stage != "" {
		m.unstage(r)

		return
	}
	root, err := m.folders.open(r.Root)

	if r.Kind == installing { // it goes to no place, see goal
		root, err = m.shelf(r.App)
	}
	if err != nil {
		return
	}
	defer root.Close()
	if err := root.RemoveAll(r.Part); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("part not removed: %v", err)
	}
}

// Jobs tells them all. What reaches a protected folder is only named to someone who gave a code.
func (m *Manager) Jobs(opened bool) []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	jobs := make([]Job, 0, len(m.jobs))

	for _, r := range slices.Backward(m.jobs) { // newest first
		j := r.Job
		j.Received, j.Speed, j.Joining, j.Checking = r.received.Load(), r.speed.Load(), int(r.joining.Load()), int(r.checking.Load())
		j.Sending = r.sending.Load()

		if r.Secret && !opened {
			j.Name, j.URL, j.Dir = secretName, "", ""
		}
		jobs = append(jobs, j)
	}

	return jobs
}

const secretName = "protected folder"

// kept is what the site needs to recognise the phone, and nothing else.
func kept(headers map[string]string) map[string]string {
	some := map[string]string{}

	for name, value := range headers {
		switch name = http.CanonicalHeaderKey(name); name {
		case "Cookie", "User-Agent", "Referer", "Origin", "Accept", "Accept-Language":
			some[name] = value
		}
	}

	return some
}

// Add queues a download. The height only counts for a video in pieces.
func (m *Manager) Add(f *Folders, o Order, to Folder, height int) (Job, error) {
	u, err := url.Parse(o.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Job{}, errors.New("invalid address")
	}
	see := f.visible

	if isCloud(to.Root) {
		see = visible
	}
	dir, err := see(to.Dir)
	if err != nil {
		return Job{}, err
	}
	stage := ""

	if isCloud(to.Root) {
		if _, err := m.clouds.place(to.Root); err != nil {
			return Job{}, err
		}
		stage, err = m.folders.roomiest()
	} else {
		err = f.Make(to)
	}
	if err != nil {
		return Job{}, err
	}
	to.Dir = dir
	r := &record{Stage: stage, Type: o.Type, Headers: kept(o.Headers), Height: height, Stream: o.Stream, Site: o.Site, Sound: o.Sound, Exit: o.Exit, Way: o.Way, Job: Job{
		URL: o.URL, Name: fileName(o.Name, o.Disposition, o.URL), Folder: to,
	}}

	if o.Stream || o.Site || o.Sound {
		extension := ".mp4"

		if r.Kind = streaming; o.Sound {
			r.Kind, extension = sounding, ".m4a"
		}
		title := o.Name // from the phone, which may have put an extension
		if title == "" {
			title = r.Name
		}

		for _, known := range []string{".mp4", ".webm", ".m4a", ".m3u8"} {
			title = strings.TrimSuffix(title, known)
		}
		r.Name = fileName(title+extension, "", "")
	}
	r.Named = o.Name != "" || o.Disposition != ""

	return m.enqueue(f, r), nil
}

const mostAtOnce = 3000

// below makes safe names of what a site calls its folders.
func below(dir string) string {
	safe := ""

	for _, part := range strings.Split(dir, "/") {
		if part != "" && part != "." && part != ".." {
			safe = path.Join(safe, fileName(part, "", ""))
		}
	}

	return safe
}

// AddAll queues several files of one site. One bad address and none is taken: the phone would not know which.
func (m *Manager) AddAll(f *Folders, orders []Order, headers map[string]string, exit bool, way string, to Folder) ([]string, error) {
	if len(orders) == 0 || len(orders) > mostAtOnce {
		return nil, errors.New("too many files at once")
	}

	for _, o := range orders {
		if u, err := url.Parse(o.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, errors.New("invalid address")
		}
	}
	jobs := make([]string, 0, len(orders))

	for _, o := range orders {
		job, err := m.Add(f, Order{URL: o.URL, Name: o.Name, Headers: headers, Exit: exit, Way: way}, Folder{to.Root, path.Join(to.Dir, below(o.Below))}, 0)
		if err != nil {
			return jobs, err
		}
		jobs = append(jobs, job.ID)
	}

	return jobs, nil
}

// enqueue finishes a new job, whose Folder is already there, and adds it to the queue.
func (m *Manager) enqueue(f *Folders, r *record) Job {
	r.ID, r.State, r.Added = newID(), Queued, time.Now()
	r.Dir = strings.TrimPrefix(r.Dir, ".") // as the phone says it: empty at the top of a place
	r.Part = path.Join(r.Dir, r.Name+"."+r.ID+".part")

	if r.Opened = f.opened; r.Opened {
		secret := func(place, name string) bool {
			found, err := f.protected(place, name)

			return found || err != nil || f.holds(place, name)
		}

		if r.Trashed != nil {
			r.Secret = r.Trashed.Secret
		} else {
			r.Secret = r.Root != "" && !isAway(r.Root) && secret(r.Root, r.Dir) // a program goes to no place
		}

		for _, source := range append([]string{r.Source}, r.Sources...) {
			r.Secret = r.Secret || source != "" && r.From != "" && !isAway(r.From) && secret(r.From, source)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	job := r.Job
	m.jobs = append(m.jobs, r)
	m.schedule()

	return job
}

func (m *Manager) find(id string) *record {
	if i := slices.IndexFunc(m.jobs, func(r *record) bool { return r.ID == id }); i >= 0 {
		return m.jobs[i]
	}

	return nil
}

func (m *Manager) Pause(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(id)
	if r == nil {
		return errUnknownJob
	}

	if r.State == Queued || r.State == Running {
		r.State = Paused
		if r.active {
			r.cancel(nil)
		}
		m.save()
	}

	return nil
}

// Resume also retries a failed download.
func (m *Manager) Resume(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(id)
	if r == nil {
		return errUnknownJob
	}

	if r.State == Paused || r.State == Failed {
		r.State, r.Crashes = Queued, 0
		m.schedule()
	}

	return nil
}

// Remove cancels a download, or takes a finished one off the list. It never deletes a finished file.
func (m *Manager) Remove(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(id)
	if r == nil {
		return errUnknownJob
	}
	m.jobs = slices.DeleteFunc(m.jobs, func(other *record) bool { return other == r })

	if r.active {
		r.cancel(errRemoved) // run discards the partial file once it is closed
	} else if r.State != Done {
		m.discard(r)
	}
	m.save()

	return nil
}
