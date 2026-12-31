package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Everything goes through POST /api, encrypted with the device's key, over plain HTTP as well as HTTPS: on a
// local network there is no certificate, a proxy such as Cloudflare ends the TLS and may reach the server in
// clear, and the requests carry session cookies.
//
//	X-Device: <id>
//	X-Order: base64 of an envelope: {"id", "time", "size" of the body}, bound to "order|<device>"
//	body: an envelope: the JSON, bound to "request|<device>|<id>"
//
// An envelope is a nonce (12 bytes), then the text sealed with AES-256-GCM. The order comes first so that nothing is
// read, or kept waiting for, on behalf of someone without the key. The answer is bound to "answer|<id>", so it only
// fits its own request.
const (
	maxBody = 256 << 10
	maxSkew = 5 * time.Minute
)

// Announce is what a request says of itself before its body.
type Announce struct {
	ID   string `json:"id"`
	Time int64  `json:"time"` // Unix milliseconds
	Size int64  `json:"size"`
}

type Request struct {
	Op         string `json:"op"`
	Job        string `json:"job"`
	Folder            // add, folders, mkdir, browse, search, read
	Order             // add; Name alone for read
	View              // browse, search, read
	Change            // everything that modifies files
	Friendship        // invite, join, friend, unfriend
	Clouding          // cloudlook, cloudadd, cloudremove

	Lang    string  `json:"lang"`    // of the phone, for the messages
	Code    string  `json:"code"`    // unlock, join
	Convert string  `json:"convert"` // segment, stop
	Ticket  string  `json:"ticket"`  // of what is on a television
	Country string  `json:"country"` // exit
	App     string  `json:"app"`     // closeapp, removeapp
	Whole   bool    `json:"whole"`   // addapp: with all its folder
	Orders  []Order `json:"orders"`  // addall
	Height  int     `json:"height"`  // convert, add
	Audio   int     `json:"audio"`   // convert

	piece []byte // write
}

type Answer struct {
	Error  string `json:"error,omitempty"`
	Locked bool   `json:"locked,omitempty"` // the error goes away with a one-time code
	Secret bool   `json:"secret,omitempty"` // or with the password of the archive
	Now    int64  `json:"now,omitempty"`    // the time here, for a phone whose clock is off: nothing was done
	Data   any    `json:"data,omitempty"`
}

type API struct {
	devices     *Devices
	manager     *Manager
	folders     *Folders
	uploads     *Uploads
	converter   *Converter
	guests      *Converter // the same for friends: neither stops the film of the other
	friends     *Friends
	guard       *Guard
	apps        *Apps
	casts       *Casts
	scans       *Scans
	journal     *Journal
	phone       *Phone
	defaultRoot string
	started     time.Time

	pieces chan struct{} // bounds the memory held by pieces of files, both ways
	few    chan struct{} // the same for friends, who cannot take the place of the phones

	mu   sync.Mutex
	seen map[string]time.Time
}

func NewAPI(devices *Devices, manager *Manager, folders *Folders, phone *Phone, converter *Converter, guard *Guard, defaultRoot string) http.Handler {
	api := &API{devices: devices, manager: manager, folders: folders, phone: phone, converter: converter, guard: guard, defaultRoot: defaultRoot,
		started: time.Now(), seen: map[string]time.Time{}, pieces: make(chan struct{}, 8), few: make(chan struct{}, 4),
		guests: converter.another(manager.ctx), friends: NewFriends(phone),
		scans: NewScans(manager.ctx, folders), apps: phone.apps,
		casts:   &Casts{folders: folders, converter: converter, all: map[string]*ticket{}},
		uploads: &Uploads{finished: map[string]string{}},
		journal: &Journal{path: filepath.Join(phone.state, "journal.log")}}

	if phone.shell == nil {
		phone.shell = &Shell{}
	}
	manager.friends, manager.clouds = api.friends, NewClouds(manager, phone.state)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") })
	mux.HandleFunc("POST /api", func(w http.ResponseWriter, r *http.Request) {
		device, known := devices.Get(r.Header.Get("X-Device"))
		api.serve(w, r, caller{device.ID, device.Key, api.pieces, func(asked Request) (any, error) { return api.run(device, asked) }}, known)
	})
	mux.HandleFunc("POST /friends", func(w http.ResponseWriter, r *http.Request) {
		who, known := api.friends.Get(r.Header.Get("X-Device"))
		api.serve(w, r, caller{who.ID, who.In, api.few, func(asked Request) (any, error) { return api.serveFriend(who, asked) }}, known)
	})
	phones, invited := api.phones(), api.invited()
	mux.HandleFunc("POST /pair", phones.begin)
	mux.HandleFunc("POST /pair/{id}", phones.finish)
	mux.HandleFunc("POST /join", invited.begin)
	mux.HandleFunc("POST /join/{id}", invited.finish)
	mux.HandleFunc("GET /app/{sha256}", phone.ServeAPK)
	mux.HandleFunc("GET /stream", api.stream)
	mux.Handle("GET /cast/{ticket}/{what}", nearbyOnly(phone.local, http.HandlerFunc(api.casts.serve)))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect || r.URL.IsAbs() { // someone takes this port for a proxy, which it can be
			manager.exits.ServeHTTP(w, r)

			return
		}
		mux.ServeHTTP(w, r)
	})
}

// caller is who has the key of an envelope: a phone, or the server of a friend.
type caller struct {
	id     string
	key    []byte
	pieces chan struct{}
	run    func(Request) (any, error)
}

func (api *API) serve(w http.ResponseWriter, r *http.Request, from caller, known bool) {
	var order Announce
	if !known || !order.open(from, r.Header.Get("X-Order")) {
		refuse(w)

		return
	}
	reply := func(data []byte) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(seal(from.key, data, "answer|"+order.ID))
	}
	now := time.Now()

	// Older than this process: its memory of what was already seen starts empty.
	if sent := time.UnixMilli(order.Time); sent.Before(api.started) || now.Sub(sent).Abs() > maxSkew {
		data, _ := json.Marshal(Answer{Now: now.UnixMilli()})
		reply(data)

		return
	}

	if !api.fresh(from.id, order.ID, now) {
		refuse(w)

		return
	}

	if order.Size > maxBody {
		select {
		case from.pieces <- struct{}{}:
			defer func() { <-from.pieces }()
		case <-r.Context().Done():
			return
		}
		http.NewResponseController(w).SetReadDeadline(now.Add(5 * time.Minute)) // 4 MiB on a poor network
		http.NewResponseController(w).SetWriteDeadline(now.Add(6 * time.Minute))
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, min(order.Size, maxBody+maxChunk)))
	var request Request

	if err == nil {
		var plain []byte

		if plain, err = unseal(from.key, body, "request|"+from.id+"|"+order.ID); err == nil {
			err = request.parse(plain)
		}
	}
	if err != nil {
		refuse(w)

		return
	}
	var answer Answer
	framed := request.Op == "read" || request.Op == "segment"

	if request.Op == "segment" {
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
	}

	if request.Op == "read" {
		select {
		case from.pieces <- struct{}{}:
			defer func() { <-from.pieces }()
		case <-r.Context().Done():
			return
		}
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
	}

	if answer.Data, err = from.run(request); err != nil {
		answer = Answer{Error: translate(request.Lang, err.Error()), Locked: errors.Is(err, errLocked),
			Secret: errors.Is(err, errPassword) || errors.Is(err, errWrongPassword)}
	}
	var data []byte

	if chunk, raw := answer.Data.(Chunk); raw && err == nil {
		data, err = chunk.bytes()
	} else if data, err = json.Marshal(answer); framed && err == nil {
		data = append(binary.BigEndian.AppendUint32(nil, uint32(len(data))), data...)
	}
	if err != nil {
		log.Printf("answer: %v", err)
		http.Error(w, "failed", http.StatusInternalServerError)

		return
	}
	reply(data)
}

// refuse is the one answer to every failure. A small body still to come is thrown away as it arrives, by net/http: hanging
// up at once would keep the phone from reading this answer. For a large one it hangs up.
func refuse(w http.ResponseWriter) {
	http.Error(w, "refused", http.StatusUnauthorized)
}

func (a *Announce) open(from caller, sealed string) bool {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return false
	}
	plain, err := unseal(from.key, raw, "order|"+from.id)

	return err == nil && json.Unmarshal(plain, a) == nil && a.ID != "" && a.Size >= 0
}

// fresh refuses a request already seen.
func (api *API) fresh(device, request string, now time.Time) bool {
	api.mu.Lock()
	defer api.mu.Unlock()

	for id, at := range api.seen {
		if now.Sub(at) > 2*maxSkew {
			delete(api.seen, id)
		}
	}
	id := device + "|" + request
	if _, replayed := api.seen[id]; replayed {
		return false
	}
	api.seen[id] = now

	return true
}

func (api *API) run(device Device, r Request) (any, error) {
	if err := api.check(device, &r); err != nil {
		return nil, err
	}

	if downloads := r.Op == "add" || r.Op == "addall"; !downloads && (isAway(r.Root) || isAway(r.ToRoot) || isAway(r.Convert)) {
		return api.beyond(device, r)
	}

	opened := api.guard.open(device.ID) // after check, which starts the ten minutes over
	folders := api.folders.as(opened)

	switch r.Op {
	case "unlock":
		err := api.guard.Unlock(device.ID, r.Code)
		api.journal.Write(device.Name, r.Op, "", err)

		return nil, err
	case "lock":
		api.guard.Lock(device.ID)

		return nil, nil
	case "protect", "unprotect":
		err := folders.Protect(r.Folder, r.Op == "protect")
		api.journal.Write(device.Name, r.Op, detail(r.Root, r.Dir), err)

		return nil, err
	case "status":
		roots, err := folders.Roots()

		return map[string]any{"device": device.Name, "roots": roots, "defaultRoot": api.defaultRoot}, err
	case "home":
		answer := map[string]any{"name": api.phone.Name(), "local": api.phone.local, "public": api.phone.public, "vpn": api.phone.VPN(device.ID),
			"gluetun": len(api.manager.exits) > 0, "ways": api.manager.exits.names()}

		if u := api.phone.Update(); u.Dev {
			answer["update"] = u
		}

		return answer, nil
	case "exits": // the ways out for the browser, and the pass for the proxy
		g := api.manager.exits.find(r.Way)

		if g == nil {
			return map[string]any{"gluetun": false}, nil
		}
		exit, err := g.State(api.manager.ctx)

		return map[string]any{"gluetun": true, "exit": exit}, err
	case "exit":
		g := api.manager.exits.find(r.Way)
		exit, err := g.Choose(api.manager.ctx, r.Country)
		api.journal.Write(device.Name, r.Op, r.Country, err)
		if err != nil {
			return nil, err
		}

		return map[string]any{"exit": exit, "pass": g.pass(device, time.Now().Add(passLife))}, nil
	case "friends", "invite", "uninvite", "join", "friend", "unfriend":
		return api.befriend(device, r)
	case "clouds", "cloudlook", "cloudadd", "clouddav", "cloudremove":
		return api.cloud(device, r)
	case "apps":
		if !api.apps.there() {
			return map[string]any{"apps": []App{}}, nil
		}
		all, adds := api.apps.List(api.manager.ctx)

		for i := range all {
			all[i].Error = translate(r.Lang, all[i].Error)
		}

		return map[string]any{"apps": all, "adds": adds}, nil
	case "closeapp", "removeapp":
		err := api.apps.Do(api.manager.ctx, strings.TrimSuffix(r.Op, "app"), r.App)
		api.journal.Write(device.Name, r.Op, r.App, err)

		return nil, err
	case "addapp":
		job, err := api.manager.Install(folders, api.apps, r.Root, Item{r.Dir, r.Name}, r.Whole)
		api.journal.Write(device.Name, r.Op, detail(r.Root, r.Dir, r.Name), err)

		return job, err
	case "ssh": // where the terminal goes, and the keys of that machine
		return api.phone.shell.Info(api.manager.ctx)
	case "leave": // the phone forgets this server, or has a new key
		return nil, api.devices.Revoke(device.ID)
	case "folders":
		return folders.List(r.Folder, r.View)
	case "mkdir":
		if _, err := folders.visible(r.Dir); err != nil {
			return nil, err
		}
		err := folders.Make(r.Folder)
		api.journal.Write(device.Name, r.Op, detail(r.Root, r.Dir), err)

		return nil, err
	case "places":
		return folders.Places()
	case "storage":
		return folders.Storage()
	case "scan":
		return api.scans.Look(r.Root, r.Query, r.Fresh)
	case "browse":
		return folders.Browse(r.Folder, r.View)
	case "search":
		return folders.Search(r.Folder, r.View)
	case "read":
		return folders.Read(r.Folder, r.Name, r.View)
	case "rename":
		if err := api.idle(r.Root, Item{r.Dir, r.Name}); err != nil {
			return nil, err
		}
		name, err := folders.Rename(r.Root, Item{r.Dir, r.Name}, r.To)
		api.journal.Write(device.Name, r.Op, detail(r.Root, r.Dir, r.Name)+" -> "+name, err)

		return map[string]string{"name": name}, err
	case "move", "copy", "trash":
		return api.each(device, r, r.Items, func(i Item) string { return detail(r.Root, i.Dir, i.Name) }, func(i Item) (string, error) {
			if r.Op != "copy" {
				if err := api.idle(r.Root, i); err != nil {
					return "", err
				}
			}

			if r.Op == "trash" {
				err := folders.Trash(r.Root, i)
				if !errors.Is(err, syscall.EXDEV) {
					return "", err
				}
				job, err := api.manager.Bin(folders, r.Root, i)

				return job.ID, err
			}

			if r.Op == "move" {
				if err := folders.Move(r.Root, i, Folder{r.ToRoot, r.ToDir}); !errors.Is(err, syscall.EXDEV) {
					return "", explain(err)
				}
			}
			job, err := api.manager.Transfer(folders, r.Root, i, Folder{r.ToRoot, r.ToDir}, r.Op)

			return job.ID, err
		})
	case "info":
		paths := []string{}

		for _, i := range r.Items {
			p, err := folders.path(i)
			if err != nil {
				return nil, err
			}
			paths = append(paths, p)
		}

		if len(paths) == 0 {
			p, err := folders.visible(r.Dir)
			if err != nil {
				return nil, err
			}
			paths = append(paths, p)
		}

		return folders.Properties(r.Root, paths)
	case "compress":
		job, err := api.manager.Compress(folders, r.Root, r.Items, Folder{r.ToRoot, r.ToDir}, r.To, r.Hidden)
		names := make([]string, len(r.Items))

		for i, item := range r.Items {
			names[i] = detail(r.Root, item.Dir, item.Name)
		}
		api.journal.Write(device.Name, r.Op, strings.Join(names, ", ")+" -> "+detail(r.ToRoot, r.ToDir, job.Name), err)

		return job, err
	case "extract":
		job, err := api.manager.Extract(folders, r.Root, Item{r.Dir, r.Name}, Folder{r.ToRoot, r.ToDir}, r.Password)
		if !errors.Is(err, errPassword) {
			api.journal.Write(device.Name, r.Op, detail(r.Root, r.Dir, r.Name)+" -> "+detail(r.ToRoot, r.ToDir), err)
		}

		return job, err
	case "trashed":
		all, err := folders.Trashed(r.Root)

		if !opened {
			all = slices.DeleteFunc(all, api.secret)
		}

		if r.Root == "" && err == nil { // of all the places, with how long it stays there
			return map[string]any{"items": all, "days": api.phone.trashDays}, nil
		}

		return all, err
	case "restore", "purge":
		items := make([]Item, len(r.IDs))

		for i, id := range r.IDs {
			items[i].Name = id
		}
		all, err := folders.Trashed("")
		if err != nil {
			return nil, err
		}
		found := func(id string) Trashed {
			if i := slices.IndexFunc(all, func(t Trashed) bool { return t.ID == id }); i >= 0 {
				return all[i]
			}

			return Trashed{}
		}

		return api.each(device, r, items, func(i Item) string {
			t := found(i.Name)

			return detail(t.Root, t.Dir, t.Name)
		}, func(i Item) (string, error) {
			if t := found(i.Name); t.ID == "" {
				return "", errNotThere
			} else if api.secret(t) && !api.guard.use(device.ID) {
				return "", errLocked
			}

			if api.manager.Holds(i.Name) {
				return "", errors.New("used by a download in progress")
			}

			if r.Op == "purge" {
				return "", folders.Purge(i.Name)
			}
			err := folders.Restore(i.Name)
			if !errors.Is(err, syscall.EXDEV) {
				return "", err
			}
			job, err := api.manager.Restore(folders, i.Name)

			return job.ID, err
		})
	case "write":
		received, err := api.uploads.Write(folders, r.Folder, r.Name, r.Offset, r.Change, r.piece)
		if received.Name != "" || err != nil {
			api.journal.Write(device.Name, "upload", detail(r.Root, r.Dir, r.Name), err)
		}

		return received, err
	case "probe":
		return api.converter.Probe(folders, r.Folder, r.Name)
	case "convert":
		return api.converter.Start(folders, r.Folder, r.Name, r.Height, r.Audio)
	case "cast":
		cast, err := api.casts.Open(folders, r.Folder, r.Name, r.Height, r.Audio, r.Items)
		api.journal.Write(device.Name, r.Op, detail(r.Root, r.Dir, r.Name), err)

		return cast, err
	case "uncast":
		api.casts.Close(r.Ticket)

		return nil, nil
	case "segment":
		if api.converter.Secret(r.Convert) && !api.guard.use(device.ID) {
			return nil, errLocked
		}

		return api.converter.Segment(r.Convert, int(r.Offset))
	case "stop":
		api.converter.Stop(r.Convert)

		return nil, nil
	case "jobs":
		jobs := api.manager.Jobs(opened)

		for i := range jobs {
			jobs[i].Error = translate(r.Lang, jobs[i].Error)

			if jobs[i].Name == secretName {
				jobs[i].Name = translate(r.Lang, secretName)
			}
		}

		return jobs, nil
	case "add":
		if r.Root == "" {
			r.Root = api.defaultRoot
		}

		job, err := api.manager.Add(folders, r.Order, r.Folder, r.Height)
		api.journal.Write(device.Name, r.Op, detail(r.Root, r.Dir, job.Name), err)

		return job, err
	case "addall": // several files of one page, into one folder
		if r.Root == "" {
			r.Root = api.defaultRoot
		}
		jobs, err := api.manager.AddAll(folders, r.Orders, r.Headers, r.Exit, r.Way, r.Folder)
		api.journal.Write(device.Name, r.Op, detail(r.Root, r.Dir)+" ("+strconv.Itoa(len(jobs))+")", err)

		return map[string]any{"jobs": jobs}, err
	case "video":
		if r.Site {
			return api.manager.Look(r.Order)
		}
		heights, err := api.manager.Heights(r.Order)

		return Offer{Heights: heights}, err
	case "pause":
		return nil, api.manager.Pause(r.Job)
	case "resume":
		return nil, api.manager.Resume(r.Job)
	case "remove":
		return nil, api.manager.Remove(r.Job)
	}

	return nil, errors.New("unknown operation")
}

// secret says whether something in the trash came from a protected folder, or holds one.
func (api *API) secret(t Trashed) bool {
	if t.Secret {
		return true
	}
	from, err := api.folders.protected(t.Root, t.Dir)

	return err != nil || from
}

// parse accepts JSON, or its length on four bytes, the JSON, then a piece of a file.
func (r *Request) parse(plain []byte) error {
	if len(plain) > 4 && plain[0] == 0 {
		size := int(binary.BigEndian.Uint32(plain))
		if size > len(plain)-4 {
			return errors.New("bad frame")
		}
		plain, r.piece = plain[4:4+size], plain[4+size:]
	}

	return json.Unmarshal(plain, r)
}

// idle refuses to pull a folder from under a running download.
func (api *API) idle(root string, item Item) error {
	name, err := api.folders.path(item)
	if err == nil && api.manager.Busy(root, name) {
		err = errors.New("used by a download in progress")
	}

	return err
}

// Outcome of an operation on several items: one that fails does not stop the others.
type Outcome struct {
	Done   int      `json:"done"`
	Failed []string `json:"failed"`
	Jobs   []string `json:"jobs"` // copies under way
}

func (api *API) each(device Device, r Request, items []Item, name func(Item) string, do func(Item) (string, error)) (Outcome, error) {
	o := Outcome{Failed: []string{}, Jobs: []string{}}

	for _, i := range items {
		job, err := do(i)
		if job != "" {
			o.Jobs = append(o.Jobs, job)
		}
		api.journal.Write(device.Name, r.Op, name(i)+" -> "+detail(r.ToRoot, r.ToDir), err)
		if err != nil {
			o.Failed = append(o.Failed, i.Name+": "+translate(r.Lang, err.Error()))
		} else {
			o.Done++
		}
	}

	return o, nil
}

func gcm(key []byte) cipher.AEAD {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err) // keys are always 32 bytes
	}
	aead, _ := cipher.NewGCM(block)

	return aead
}

func seal(key, plain []byte, context string) []byte {
	nonce := make([]byte, 12)
	rand.Read(nonce)

	return gcm(key).Seal(nonce, nonce, plain, []byte(context))
}

func unseal(key, sealed []byte, context string) ([]byte, error) {
	if len(sealed) < 12 {
		return nil, errors.New("too short")
	}

	return gcm(key).Open(nil, sealed[:12], sealed[12:], []byte(context))
}
