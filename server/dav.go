package main

import (
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// dav is storage that speaks WebDAV (RFC 4918): Nextcloud, ownCloud, many companies, and the storage boxes one has at home. There things have a path and
// no number: each gets one here, made of its name and of the folder it is in, so that a folder that moves takes along what is below it.
type dav struct {
	address        *url.URL // of its first folder, with a "/" at the end
	user, password string
	client         *http.Client
	dates          atomic.Bool // it keeps the date that a file is sent with

	mu      sync.Mutex
	nodes   map[int64]davNode
	known   map[davNode]int64
	folders map[int64]bool
	puts    map[string]*davPut // the files that a phone is sending
}

type davNode struct {
	in   int64
	name string
}

const (
	davMostWalked = 3000 // folders, for a search or a size: the cloud has no question for that
	davOneFile    = `<?xml version="1.0" encoding="utf-8"?><propfind xmlns="DAV:"><prop><resourcetype/><getcontentlength/><getlastmodified/></prop></propfind>`
	davSpace      = `<?xml version="1.0" encoding="utf-8"?><propfind xmlns="DAV:"><prop><quota-available-bytes/><quota-used-bytes/><resourcetype/></prop></propfind>`
	davUnfinished = ".portolan-" // a file on its way there: what is hidden is never shown
)

var (
	errDavLogin   = permanent("the cloud refuses this name or this password")
	errDavNot     = permanent("there is no WebDAV at this address")
	errDavPlain   = permanent("outside your home, the address has to begin with https")
	errDavTrust   = permanent("the certificate of this address is not one that can be trusted")
	errDavBetween = errors.Join(errCloudSilent) // what a proxy says of the server behind it
	errNameExists = permanent("this name already exists")
	tailscale     = netip.MustParsePrefix("100.64.0.0/10")
)

// atHome says whether an address is one of a local network, or of a VPN such as Tailscale. This server itself is not one.
func atHome(ip netip.Addr) bool {
	ip = ip.Unmap()

	return ip.IsPrivate() || tailscale.Contains(ip)
}

func newDav(address, user, password string, client *http.Client) (*dav, error) {
	if address = strings.TrimSpace(address); !strings.Contains(address, "://") {
		address = "https://" + address
	}
	to, err := url.Parse(address)
	if err != nil || to.Host == "" || to.Scheme != "https" && to.Scheme != "http" {
		return nil, permanent("invalid address")
	}
	to = &url.URL{Scheme: to.Scheme, Host: to.Host, Path: strings.TrimRight(to.Path, "/") + "/"}

	d := &dav{address: to, user: user, password: password, client: client, nodes: map[int64]davNode{}, known: map[davNode]int64{}, folders: map[int64]bool{}, puts: map[string]*davPut{}}
	d.dates.Store(strings.Contains(to.Path, "/remote.php/")) // Nextcloud and ownCloud. The others only say so as they take a file

	return d, nil
}

// number is that of a name in a folder. It is the same after a restart, unless it was renamed meanwhile.
func (d *dav) number(in int64, name string) int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	node := davNode{in, name}

	if id, found := d.known[node]; found {
		return id
	}
	sum := fnv.New64a()
	fmt.Fprintf(sum, "%d/%s", in, name)
	id := int64(sum.Sum64() >> 1)

	for ; ; id++ {
		if _, taken := d.nodes[id]; !taken && id > kRoot {
			break
		}
	}
	d.nodes[id], d.known[node] = node, id

	return id
}

// folder remembers that this is one: its address ends with "/". Without it, some servers only answer that the folder is a little further, and do nothing
// of what is asked.
func (d *dav) folder(id int64, is bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.folders[id] = is
}

func (d *dav) end(id int64) string {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.folders[id] {
		return "/"
	}

	return ""
}

func (d *dav) moved(id, in int64, name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.known, d.nodes[id])
	d.nodes[id] = davNode{in, name}
	d.known[davNode{in, name}] = id
}

// where is the path of something, from the first folder.
func (d *dav) where(id int64) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	at := ""

	for range 1000 {
		if id == kRoot {
			return at, nil
		}
		node, found := d.nodes[id]
		if !found {
			return "", errNotThere
		}
		at, id = path.Join(node.name, at), node.in
	}

	return "", errNotThere
}

func (d *dav) at(where string) string {
	to := *d.address
	to.Path += where

	return to.String()
}

type davAsk struct {
	method, address string
	headers         map[string]string
	body            io.Reader
	size            int64
}

func (d *dav) open(ctx context.Context, q davAsk) (*http.Response, error) {
	for {
		request, err := http.NewRequestWithContext(ctx, q.method, q.address, nil)
		if err != nil {
			return nil, errCloudSilent
		}

		if q.body != nil && q.size > 0 {
			request.Body, request.ContentLength = io.NopCloser(q.body), q.size
		}

		for name, value := range q.headers {
			request.Header.Set(name, value)
		}

		if d.user != "" || d.password != "" {
			request.SetBasicAuth(d.user, d.password)
		}
		request.Header.Set("User-Agent", "Portolan")
		response, err := d.client.Do(request)

		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			var trust *tls.CertificateVerificationError

			if errors.As(err, &trust) {
				return nil, errDavTrust
			}

			if d.address.Scheme == "http" && errors.As(err, new(permanent)) { // it is not at home: see NewClient
				return nil, errDavPlain
			}

			return nil, errCloudSilent
		}

		if response.StatusCode < 300 {
			return response, nil
		}
		response.Body.Close()

		if response.StatusCode == http.StatusTooManyRequests && q.body == nil {
			wait := kWait

			if seconds, err := strconv.Atoi(response.Header.Get("Retry-After")); err == nil && seconds >= 0 {
				wait = min(time.Duration(seconds)*time.Second, 5*time.Minute)
			}

			if patience(ctx, wait) {
				continue
			}

			return nil, permanent("the cloud asks to wait a little")
		}

		return nil, davRefusal(response.StatusCode)
	}
}

func davRefusal(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return errDavLogin
	case http.StatusForbidden:
		return errCloudDenied
	case http.StatusNotFound, http.StatusConflict: // the folder above is not there
		return errNotThere
	case http.StatusMethodNotAllowed, http.StatusPreconditionFailed:
		return errNameExists
	case http.StatusRequestedRangeNotSatisfiable:
		return errChanged
	case http.StatusLocked:
		return permanent("this file is locked in the cloud")
	case http.StatusInsufficientStorage:
		return permanent("not enough space left in this cloud")
	case http.StatusRequestEntityTooLarge:
		return permanent("this cloud refuses files this large")
	case http.StatusBadGateway:
		return errDavBetween
	}

	if status >= 500 {
		return errCloudSilent
	}

	return permanent(fmt.Sprintf("the cloud refuses: %d", status))
}

// do is for what only has to succeed.
func (d *dav) do(ctx context.Context, q davAsk) error {
	response, err := d.open(ctx, q)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	response.Body.Close()

	if response.StatusCode == http.StatusMultiStatus { // a success for a question, but here the list of what could not be done in a folder
		return permanent("the cloud could only do a part of it")
	}

	if strings.EqualFold(response.Header.Get("X-OC-MTime"), "accepted") {
		d.dates.Store(true)
	}

	return nil
}

type davAnswer struct {
	Responses []struct {
		Href  string `xml:"DAV: href"`
		Parts []struct {
			Status string `xml:"DAV: status"`
			About  struct {
				Kind struct {
					Folder *struct{} `xml:"DAV: collection"`
				} `xml:"DAV: resourcetype"`
				Size     string `xml:"DAV: getcontentlength"`
				Modified string `xml:"DAV: getlastmodified"`
				Left     string `xml:"DAV: quota-available-bytes"`
				Used     string `xml:"DAV: quota-used-bytes"`
			} `xml:"DAV: prop"`
		} `xml:"DAV: propstat"`
	} `xml:"DAV: response"`
}

func (d *dav) about(ctx context.Context, address, wanted, depth string) (answer davAnswer, err error) {
	for tried := 0; tried < 2; tried++ {
		if tried > 0 && !patience(ctx, time.Second) {
			break
		}
		var response *http.Response
		response, err = d.open(ctx, davAsk{method: "PROPFIND", address: address, body: strings.NewReader(wanted), size: int64(len(wanted)),
			headers: map[string]string{"Depth": depth, "Content-Type": "application/xml; charset=utf-8"}})

		if errors.Is(err, errCloudSilent) {
			continue
		}
		if err != nil {
			return answer, err
		}
		answer = davAnswer{}
		failed := xml.NewDecoder(io.LimitReader(response.Body, 2*maxAnswer)).Decode(&answer)
		response.Body.Close()

		if response.StatusCode != http.StatusMultiStatus {
			return answer, errDavNot
		}

		if failed == nil {
			return answer, nil
		}
		err = errCloudSilent
	}

	return answer, err
}

func (d *dav) space(ctx context.Context) (kSpace, error) {
	answer, err := d.about(ctx, d.address.String(), davSpace, "0")
	if err != nil {
		return kSpace{}, err
	}
	space := kSpace{Name: strings.TrimPrefix(d.address.Hostname(), "www.")}

	for _, one := range answer.Responses {
		for _, part := range one.Parts {
			left, bad := strconv.ParseInt(strings.TrimSpace(part.About.Left), 10, 64)
			used, worse := strconv.ParseInt(strings.TrimSpace(part.About.Used), 10, 64)

			if bad == nil && worse == nil && left >= 0 && used >= 0 && left+used > 0 { // some say less than nothing when there is no limit
				space.Total, space.Used = uint64(left+used), uint64(used)
			}
		}
	}

	return space, nil
}

func (d *dav) list(ctx context.Context, folder int64) ([]kFile, error) {
	where, err := d.where(folder)
	if err != nil {
		return nil, err
	}
	address := d.at(where)

	if where != "" {
		address += "/"
	}
	answer, err := d.about(ctx, address, davOneFile, "1")
	if err != nil {
		return nil, err
	}

	if len(answer.Responses) > mostNodes {
		return nil, permanent("too many files at once")
	}
	base, _ := url.Parse(address)
	self, all := strings.TrimRight(base.Path, "/"), []kFile{}

	for _, one := range answer.Responses {
		to, err := base.Parse(strings.TrimSpace(one.Href))
		if err != nil {
			continue
		}
		name := strings.TrimPrefix(strings.TrimRight(to.Path, "/"), self+"/")

		if strings.TrimRight(to.Path, "/") == self || name == "" || strings.Contains(name, "/") {
			continue
		}
		f := kFile{ID: d.number(folder, name), Name: name}

		for _, part := range one.Parts {
			if part.Status != "" && !strings.Contains(part.Status, " 200") {
				continue
			}
			f.Directory = f.Directory || part.About.Kind.Folder != nil

			if size, err := strconv.ParseInt(strings.TrimSpace(part.About.Size), 10, 64); err == nil {
				f.Size = size
			}

			if when, err := http.ParseTime(strings.TrimSpace(part.About.Modified)); err == nil {
				f.Modified = when.Unix()
			}
		}
		d.folder(f.ID, f.Directory)
		all = append(all, f)
	}

	return all, nil
}

// walk visits all that is below a folder, and says whether it saw everything.
func (d *dav) walk(ctx context.Context, folder int64, visit func(dir string, f kFile) bool) (whole bool, err error) {
	type step struct {
		id  int64
		dir string
	}

	for next, seen := []step{{folder, ""}}, 0; len(next) > 0; seen++ {
		if seen == davMostWalked {
			return false, nil
		}
		here := next[0]
		next = next[1:]
		all, err := d.list(ctx, here.id)
		if err != nil {
			return false, err
		}

		for _, f := range all {
			if _, err := (Item{"", f.Name}).path(); err != nil {
				continue
			}

			if !visit(here.dir, f) {
				return false, nil
			}

			if f.folder() {
				next = append(next, step{f.ID, path.Join(here.dir, f.Name)})
			}
		}
	}

	return true, nil
}

func (d *dav) search(ctx context.Context, folder int64, text string) (found envelope[[]kFile], err error) {
	from, err := d.where(folder)
	if err != nil {
		return found, err
	}
	ctx, stop := context.WithTimeout(ctx, 15*time.Second) // what was found until then is worth more than an excuse
	defer stop()
	whole, err := d.walk(ctx, folder, func(dir string, f kFile) bool {
		if strings.Contains(fold(f.Name), fold(text)) {
			f.Path = path.Join(from, dir, f.Name)
			found.Data = append(found.Data, f)
		}

		return len(found.Data) < maxFound
	})

	if err != nil && ctx.Err() == nil {
		return found, err
	}
	found.More = !whole

	return found, nil
}

// measure stops with what it has counted, before whoever asks gives up.
func (d *dav) measure(ctx context.Context, folder int64) (size int64, files, folders int, more bool, err error) {
	patience := 15 * time.Second

	if end, limited := ctx.Deadline(); limited { // several folders may share the time of one question
		patience = min(patience, time.Until(end)-3*time.Second)
	}
	counting, stop := context.WithTimeout(ctx, patience)
	defer stop()
	whole, err := d.walk(counting, folder, func(_ string, f kFile) bool {
		if f.folder() {
			folders++
		} else {
			files++
			size += f.Size
		}

		return true
	})

	if counting.Err() != nil && ctx.Err() == nil {
		err = nil
	}

	return size, files, folders, !whole, err
}

func (d *dav) mkdir(ctx context.Context, in int64, name string) (kFile, error) {
	where, err := d.where(in)
	if err != nil {
		return kFile{}, err
	}

	if err := d.do(ctx, davAsk{method: "MKCOL", address: d.at(path.Join(where, name)) + "/"}); err != nil {
		return kFile{}, err
	}

	made := kFile{ID: d.number(in, name), Name: name, Directory: true, Modified: time.Now().Unix()}
	d.folder(made.ID, true)

	return made, nil
}

// put moves or copies something to where nothing has its name. End: "/" for a folder.
func (d *dav) put(ctx context.Context, how, from, to, end string) error {
	ask := func(there string) error {
		return d.do(ctx, davAsk{method: how, address: d.at(from) + end, headers: map[string]string{"Destination": there, "Overwrite": "F", "Depth": "infinity"}})
	}
	there := d.at(to) + end
	err := ask(there)

	if plain, secure := strings.CutPrefix(there, "https:"); secure && errors.Is(err, errDavBetween) { // the proxy has the https: the server behind it does not know itself by that name
		err = ask("http:" + plain)
	}

	return err
}

// numbered is the name that something takes when others have its own.
func numbered(name string, i int, folder bool) string {
	end := path.Ext(name)

	if i < 2 {
		return name
	}

	if folder { // "Season 1.5" has none
		end = ""
	}

	return fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, end), i, end)
}

// settle does the same as put, under another name when the one that is wanted is taken. Not all servers look at what we ask of them, not to replace anything:
// the names that are known to be taken are not even tried.
func (d *dav) settle(ctx context.Context, how, from, folder, name, end string, taken func(string) bool) (final string, err error) {
	for i := 1; i < 100; i++ {
		if final = numbered(name, i, end != ""); taken(final) {
			err = errNameExists
			continue
		}

		if err = d.put(ctx, how, from, path.Join(folder, final), end); !errors.Is(err, errNameExists) {
			break
		}
	}

	return final, err
}

func (d *dav) rename(ctx context.Context, file int64, name string) error {
	from, err := d.where(file)
	if err != nil {
		return err
	}

	if err := d.put(ctx, "MOVE", from, path.Join(path.Dir(from), name), d.end(file)); err != nil {
		return err
	}
	d.mu.Lock()
	in := d.nodes[file].in
	d.mu.Unlock()
	d.moved(file, in, name)

	return nil
}

// trash is for good, unless this cloud has a trash: there is no way to know.
func (d *dav) trash(ctx context.Context, file int64) error {
	where, err := d.where(file)
	if err != nil || where == "" {
		return errors.Join(err, errNotThere)
	}

	if err := d.do(ctx, davAsk{method: "DELETE", address: d.at(where) + d.end(file)}); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.known, d.nodes[file]) // what takes this name later is something else, with a number of its own: what was in the folder is not in the next one

	return nil
}

func (d *dav) carry(ctx context.Context, how string, file, to int64) error {
	from, err := d.where(file)
	if err != nil {
		return err
	}
	folder, err := d.where(to)
	if err != nil {
		return err
	}
	there, err := d.list(ctx, to)
	if err != nil {
		return err
	}
	name, err := d.settle(ctx, strings.ToUpper(how), from, folder, path.Base(from), d.end(file), named(there))

	if err == nil && how == "move" {
		d.moved(file, to, name)
	}

	return err
}

func (d *dav) read(ctx context.Context, file, from int64) (*http.Response, error) {
	where, err := d.where(file)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{"Accept-Encoding": "identity"}

	if from > 0 {
		headers["Range"] = fmt.Sprintf("bytes=%d-", from)
	}
	response, err := d.open(ctx, davAsk{method: "GET", address: d.at(where), headers: headers})
	if err != nil {
		return nil, err
	}

	return startingAt(response, from)
}

func (t target) unfinished() string { return davUnfinished + t.mark }

// send puts a file under a name that is not shown.
func (d *dav) send(ctx context.Context, t target, body io.Reader) error {
	folder, err := d.where(t.folder)
	if err != nil {
		return err
	}
	headers := map[string]string{"Content-Type": ofFiles}

	if t.when() > 0 {
		headers["X-OC-Mtime"] = strconv.FormatInt(t.when(), 10) // Nextcloud and its kind keep the date, for the others it is that of now
	}

	return d.do(ctx, davAsk{method: "PUT", address: d.at(path.Join(folder, t.unfinished())), headers: headers, body: body, size: t.size})
}

// unveil gives it its name, once it is whole.
func (d *dav) unveil(ctx context.Context, t target) (kFile, error) {
	folder, err := d.where(t.folder)
	if err != nil {
		return kFile{}, err
	}
	name := ""

	for tried := 1; ; tried++ { // here, or the whole file would be sent again for that
		name, err = d.settle(ctx, "MOVE", path.Join(folder, t.unfinished()), folder, t.name, "", func(string) bool { return false })

		if !errors.Is(err, errCloudSilent) || ctx.Err() != nil {
			break
		}

		// The answer was lost, but perhaps not the move.
		if there, failed := d.list(ctx, t.folder); failed == nil && !named(there)(t.unfinished()) && slices.ContainsFunc(there, func(f kFile) bool { return f.Name == t.name && f.Size == t.size }) {
			name, err = t.name, nil
			break
		}

		if tried == 3 || !patience(ctx, 2*time.Second) {
			err = permanent("the cloud took the file, but does not give it its name")
			break
		}
	}
	if err != nil {
		d.clear(ctx, t)

		return kFile{}, err
	}

	return kFile{ID: d.number(t.folder, name), Name: name, Size: t.size, Modified: t.when()}, nil
}

// clear takes away what was not finished.
func (d *dav) clear(ctx context.Context, t target) {
	if folder, err := d.where(t.folder); err == nil {
		ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer stop()
		d.do(ctx, davAsk{method: "DELETE", address: d.at(path.Join(folder, t.unfinished()))})
	}
}

func (d *dav) upload(ctx context.Context, t target, body func() io.Reader) (kFile, error) {
	if err := d.send(ctx, t, body()); err != nil {
		d.clear(ctx, t)

		return kFile{}, err
	}

	return d.unveil(ctx, t)
}

// pieces: WebDAV only knows whole files.
func (d *dav) pieces() bool { return false }

// same is for a file that is there already. Its date is its own, or that of its coming when this cloud does not keep it: it must then have come after the
// last change of any kind here, since an older version that was put back has an older date.
func (d *dav) same(f kFile, t target) bool {
	if d.dates.Load() {
		return f.Size == t.size && f.Modified == t.when()
	}

	return f.Size == t.size && f.Modified >= max(t.when(), t.changed.Unix())
}

// davPut is a file that a phone sends piece after piece, all of them in one request to the cloud.
type davPut struct {
	t    target
	in   *io.PipeWriter
	stop context.CancelFunc
	next int
	done chan error
}

func (d *dav) begin(ctx context.Context, t target, _ int) (string, error) {
	life, stop := context.WithTimeout(context.WithoutCancel(ctx), uploadLife)
	out, in := io.Pipe()
	p := &davPut{t: t, in: in, stop: stop, next: 1, done: make(chan error, 1)}
	go func() {
		defer stop()
		err := d.send(life, t, out)
		out.CloseWithError(errUploadLost)

		if err != nil {
			d.clear(life, t)
		}
		p.done <- err
	}()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.puts[t.mark] = p

	return t.mark, nil
}

func (d *dav) over(mark string) *davPut {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := d.puts[mark]
	delete(d.puts, mark)

	return p
}

func (d *dav) piece(ctx context.Context, mark string, number int, _ int64, body func() io.Reader) error {
	d.mu.Lock()
	p := d.puts[mark]
	d.mu.Unlock()

	if p == nil || number != p.next {
		return errUploadLost
	}
	waits := context.AfterFunc(ctx, p.stop)
	_, err := io.Copy(p.in, body())
	waits()

	if err == nil {
		p.next++

		return nil
	}
	d.over(mark)
	p.stop()

	// Why the cloud hung up, if it said it.
	if why := <-p.done; errors.As(why, new(permanent)) {
		return why
	}

	return errUploadLost
}

func (d *dav) cancel(_ context.Context, mark string) error {
	if p := d.over(mark); p != nil {
		p.stop()
	}

	return nil
}

func (d *dav) finish(ctx context.Context, mark string) (kFile, error) {
	p := d.over(mark)
	if p == nil {
		return kFile{}, errUploadLost
	}
	p.in.Close()

	select {
	case err := <-p.done:
		if err != nil {
			return kFile{}, err
		}
	case <-ctx.Done():
		p.stop()

		return kFile{}, errUploadLost
	}

	return d.unveil(ctx, p.t)
}
