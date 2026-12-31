package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A cloud is storage at a company, which the owner opens to this server with a token. It is a place beside those of the friends, and is
// asked the same questions: the phones only ever speak to this server, and the token never leaves it, but for the cloud. What is copied
// from one to the other goes through the queue of the downloads, see copies.go.
const (
	cloudMark  = friendMark + "/" // begins its place, "@/name": no friend is without a name
	mostClouds = 20
	lookEvery  = 30 * time.Second
	kDriveKind = "kdrive"
	webDAV     = "webdav"
)

type Cloud struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"` // no two have the same
	Kind  string    `json:"kind"` // "kdrive" or "webdav"
	Drive int64     `json:"drive,omitempty"`
	Token string    `json:"token"` // or the password
	Total uint64    `json:"total"` // the last time it said
	Used  uint64    `json:"used"`
	Added time.Time `json:"added"`

	// WebDAV only
	Address string `json:"address,omitempty"`
	User    string `json:"user,omitempty"`
}

// Clouding is the part of a request that is about them.
type Clouding struct {
	Cloud string `json:"cloud,omitempty"`
	Token string `json:"token,omitempty"`
	Drive int64  `json:"drive,omitempty"`
	User  string `json:"user,omitempty"` // and the address, which is that of Friendship too
}

type Clouds struct {
	ctx     context.Context
	state   string
	client  *http.Client
	near    *http.Client // for the plain addresses, which only lead to a local network
	far     *http.Client // for the others that an owner types: they can be at home too
	persist func(ctx context.Context, do func() error) error

	mu    sync.Mutex
	open  map[string]*drive // by number and token: another token is another drive
	asked map[string]time.Time
	why   map[string]string // it did not answer
}

func cloudClient(allowed func(netip.Addr) bool) *http.Client {
	client := NewClient(allowed)
	client.Transport.(*http.Transport).ResponseHeaderTimeout = 5 * time.Minute // once a large file is sent, it takes time to put it together
	follow := client.CheckRedirect
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if slices.Contains([]string{"COPY", "MOVE", "DELETE", "MKCOL", "PUT"}, via[0].Method) { // it would go on as a question, whose answer is taken for a success
			return http.ErrUseLastResponse
		}
		if r.URL.Scheme != "https" && via[0].URL.Scheme == "https" {
			return permanent("too many redirections")
		}

		return follow(r, via)
	}

	return client
}

func NewClouds(m *Manager, state string) *Clouds {
	return &Clouds{ctx: m.ctx, persist: m.persist, state: state, client: cloudClient(allowedAddress), near: cloudClient(atHome),
		far: cloudClient(func(ip netip.Addr) bool { return allowedAddress(ip) || atHome(ip) }), open: map[string]*drive{}, asked: map[string]time.Time{}, why: map[string]string{}}
}

func isCloud(root string) bool { return strings.HasPrefix(root, cloudMark) }

// file is where those of a kind are kept. Those of WebDAV are apart: a server from before them takes all that is in clouds.json for a kDrive, and would send
// their passwords there.
func (c *Clouds) file(kind string) string {
	if kind == webDAV {
		return c.state + "/webdav.json"
	}

	return c.state + "/clouds.json"
}

func (c *Clouds) List() (all []Cloud) {
	for _, kind := range []string{kDriveKind, webDAV} {
		var some []Cloud

		if err := readJSON(c.file(kind), &some); err != nil {
			log.Printf("the clouds: %v", err)
		}
		all = append(all, some...)
	}

	return all
}

// place opens the cloud of "@/name".
func (c *Clouds) place(root string) (*drive, error) {
	for _, one := range c.List() {
		if cloudMark+one.Name == root {
			return c.drive(one)
		}
	}

	return nil, errors.New("unknown cloud")
}

// store is how to speak to a cloud of its kind.
func (c *Clouds) store(one Cloud) (store, error) {
	if one.Kind != webDAV {
		return &kDrive{one.Token, one.Drive, c.client}, nil
	}
	client := c.far

	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(one.Address)), "http:") {
		client = c.near
	}

	box, err := newDav(one.Address, one.User, one.Token, client)
	if err != nil {
		return nil, err
	}

	return box, nil
}

func (c *Clouds) drive(one Cloud) (*drive, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	known := one.ID + "|" + one.Token

	if c.open[known] == nil {
		store, err := c.store(one)
		if err != nil {
			return nil, err
		}
		c.open[known] = &drive{store: store, ctx: c.ctx, persist: c.persist, lists: map[int64]listed{}, uploads: map[string]*sending{}}
	}

	return c.open[known], nil
}

// about says which one it is, to its owner.
func (one Cloud) about() string {
	if one.Kind != webDAV {
		return "kDrive · " + strconv.FormatInt(one.Drive, 10)
	}
	to, err := url.Parse(one.Address)
	if err != nil {
		return "WebDAV"
	}

	return "WebDAV · " + to.Host
}

// Look says how they all are, asking those that were not asked lately.
func (c *Clouds) Look(ctx context.Context) []map[string]any {
	var waiting sync.WaitGroup

	for _, one := range c.List() {
		c.mu.Lock()
		late := time.Since(c.asked[one.ID]) > lookEvery
		c.mu.Unlock()

		if late {
			waiting.Go(func() { c.look(ctx, one) })
		}
	}
	waiting.Wait()
	all := []map[string]any{}

	for _, one := range c.List() {
		c.mu.Lock()
		why := c.why[one.ID]
		c.mu.Unlock()
		all = append(all, map[string]any{"id": one.ID, "name": one.Name, "kind": one.Kind, "drive": one.Drive, "about": one.about(), "total": one.Total, "used": one.Used, "online": why == "", "error": why})
	}

	return all
}

func (c *Clouds) look(ctx context.Context, one Cloud) {
	ctx, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	var space kSpace
	there, err := c.drive(one)

	if err == nil {
		space, err = there.space(ctx)
	}
	c.mu.Lock()
	c.asked[one.ID] = time.Now()

	if delete(c.why, one.ID); err != nil {
		c.why[one.ID] = errCloudSilent.Error()

		if final := permanent(""); errors.As(err, &final) {
			c.why[one.ID] = err.Error()
		}
	}
	c.mu.Unlock()

	if err == nil && (space.Total != one.Total || space.Used != one.Used) {
		editJSON(c.file(one.Kind), func(all *[]Cloud) error {
			for i := range *all {
				if (*all)[i].ID == one.ID {
					(*all)[i].Total, (*all)[i].Used = space.Total, space.Used
				}
			}

			return nil
		})
	}
}

// davPlaces are where the most common ones have it, for those who only give the address of the site.
var davPlaces = []string{"", "remote.php/dav/files/%s/", "remote.php/webdav/", "webdav/", "dav/"}

// Add keeps a cloud that its token, or its password, opens. One that is there already only gets another token: its place stays.
func (c *Clouds) Add(ctx context.Context, name string, one Cloud) (Cloud, error) {
	var space kSpace
	there, err := c.store(one)

	if err == nil {
		space, err = there.space(ctx)
	}

	if box, isDav := there.(*dav); isDav {
		for _, place := range davPlaces[1:] {
			if !errors.Is(err, errDavNot) && !errors.Is(err, errNotThere) && !errors.Is(err, errNameExists) {
				break
			}

			if strings.Contains(place, "%s") {
				place = fmt.Sprintf(place, one.User)
			}
			begin := box.address.Path
			box.address.Path = begin + place

			if space, err = box.space(ctx); err != nil {
				box.address.Path = begin
			}
		}

		if errors.Is(err, errNotThere) || errors.Is(err, errNameExists) { // of a page, not of a file
			err = errDavNot
		}
		one.Address = box.address.String()
	} else if errors.Is(err, errCloudDenied) { // what is not allowed here is the token
		err = errCloudToken
	}
	if err != nil {
		return Cloud{}, late(ctx, err)
	}

	if strings.TrimSpace(name) == "" {
		name = space.Name
	}
	one.ID, one.Total, one.Used, one.Added = newID(), space.Total, space.Used, time.Now()
	err = editJSON(c.file(one.Kind), func(all *[]Cloud) error {
		if i := slices.IndexFunc(*all, func(other Cloud) bool {
			return other.Kind == one.Kind && other.Drive == one.Drive && other.Address == one.Address && other.User == one.User
		}); i >= 0 {
			one.ID, one.Name, one.Added = (*all)[i].ID, (*all)[i].Name, (*all)[i].Added
			(*all)[i] = one

			return nil
		}

		others := c.List() // of both kinds

		if len(others) >= mostClouds {
			return errors.New("too many clouds")
		}
		one.Name = free(friendName(name), func(name string) bool {
			return slices.ContainsFunc(others, func(other Cloud) bool { return other.Name == name })
		})
		*all = append(*all, one)

		return nil
	})
	c.again(one.ID)

	return one, err
}

// again forgets what is known of a cloud, after a change.
func (c *Clouds) again(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.asked, id)
	delete(c.why, id)
	maps.DeleteFunc(c.open, func(known string, _ *drive) bool { return strings.HasPrefix(known, id+"|") })
}

func (c *Clouds) Remove(id string) (name string, err error) {
	defer c.again(id)
	all := c.List()
	i := slices.IndexFunc(all, func(one Cloud) bool { return one.ID == id })

	if i < 0 {
		return "", errors.New("unknown cloud")
	}

	return all[i].Name, editJSON(c.file(all[i].Kind), func(some *[]Cloud) error {
		*some = slices.DeleteFunc(*some, func(one Cloud) bool { return one.ID == id })

		return nil
	})
}

// cloud is what the phones do with the list itself. The tokens only ever go in.
func (api *API) cloud(device Device, r Request) (any, error) {
	c := api.manager.clouds
	ctx, stop := context.WithTimeout(api.manager.ctx, 25*time.Second)
	defer stop()

	switch r.Op {
	case "clouds":
		all := c.Look(ctx)

		for _, one := range all {
			one["error"] = translate(r.Lang, one["error"].(string))
		}

		return map[string]any{"clouds": all}, nil
	case "cloudremove":
		name, err := c.Remove(r.Cloud)
		api.journal.Write(device.Name, r.Op, name, err)

		return nil, err
	}

	if r.Op == "clouddav" { // not "cloudadd": a server from before it takes the password for the token of a kDrive
		if len(r.Address)+len(r.User)+len(r.Token) > 4096 {
			return nil, permanent("invalid address")
		}
		wanted := Cloud{Kind: webDAV, Address: r.Address, User: strings.TrimSpace(r.User), Token: r.Token}

		for _, known := range c.List() { // only its password is new
			if known.ID == r.Cloud && known.Kind == webDAV {
				wanted.Address, wanted.User = known.Address, known.User
			}
		}
		one, err := c.Add(ctx, r.Name, wanted)
		api.journal.Write(device.Name, r.Op, one.Name, err)

		return map[string]string{"id": one.ID, "name": one.Name}, err
	}
	token := strings.Join(strings.Fields(r.Token), "")

	if token == "" || len(token) > 4096 || strings.ContainsFunc(token, func(letter rune) bool { return letter < '!' || letter > '~' }) {
		return nil, errCloudToken
	}

	if r.Op == "cloudlook" { // which drives this token opens
		all, err := (&kDrive{token, 0, c.client}).drives(ctx)
		if errors.Is(err, errCloudDenied) { // it is a good one, for the files only
			return map[string]any{"drives": []kSpace{}}, nil
		}

		return map[string]any{"drives": all}, err
	}
	one, err := c.Add(ctx, r.Name, Cloud{Kind: kDriveKind, Drive: r.Drive, Token: token})
	api.journal.Write(device.Name, r.Op, one.Name, err)

	return map[string]string{"id": one.ID, "name": one.Name}, err
}
