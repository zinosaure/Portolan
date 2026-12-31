package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A friend is the Portolan of someone else. The two servers speak to each other with the envelopes of the phones, but with keys of their
// own and through another door (POST /friends), where little can be asked: see shares.go for what a friend may do here, and copies.go for
// the files that go from one to the other. A phone only ever speaks to its own server, which passes the question on: the friend knows
// nothing of it.
//
// They meet as a phone does, with six digits (pairing.go). Two keys come out of it, one for each direction: with a single one, what
// one side asks could be sent back to it as if the other had asked it.
const (
	friendMark  = "@" // begins the places of a friend, as the phones have them: "@name/share"
	meeting     = "portolan friends 1"
	inviteLife  = time.Hour
	helloEvery  = 30 * time.Second
	maxAnswer   = 32 << 20
	mostFriends = 100
	mostShares  = 50
)

type Friend struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`            // no two have the same
	Server string    `json:"server"`          // the number it gives itself
	Typed  string    `json:"typed,omitempty"` // its address, from the owner: it may be on their own network
	Told   string    `json:"told,omitempty"`  // the one it says, which is only tried on the internet
	In     []byte    `json:"in"`              // opens what it asks
	Out    []byte    `json:"out"`             // seals what is asked of it
	Gives  []Share   `json:"gives"`
	Offers []Offered `json:"offers"` // the last time it said
	Added  time.Time `json:"added"`
}

// Offered is a share as the other side sees it.
type Offered struct {
	Name  string `json:"name"`
	Right string `json:"right"`
}

// Friendship is the part of a request that is about friends.
type Friendship struct {
	Friend  string  `json:"friend,omitempty"`
	Address string  `json:"address,omitempty"`
	Gives   []Share `json:"gives,omitempty"`
}

// Meet is what the two servers tell each other as they meet, and with every hello.
type Meet struct {
	Name    string    `json:"name"`
	Server  string    `json:"server"`
	Address string    `json:"address"`
	Offers  []Offered `json:"offers"`
}

type Friends struct {
	path      string
	phone     *Phone
	near, far *http.Client // for an address the owner typed, and for one that a friend told

	mu     sync.Mutex
	clocks map[string]time.Duration // friend -> its clock minus this one
	asked  map[string]time.Time     // the last hello
	silent map[string]string        // why it did not answer
	noted  map[string]time.Time     // what it read lately, for the journal
}

var (
	errUnknownFriend = errors.New("unknown friend")
	errFriendSilent  = errors.New("the server of this friend does not answer")
	errFriendForgot  = permanent("the server of this friend does not know this one any more")
)

func NewFriends(phone *Phone) *Friends {
	stay := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	near := &http.Client{CheckRedirect: stay, Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 6 * time.Second}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: time.Minute, IdleConnTimeout: time.Minute, ForceAttemptHTTP2: true}}
	far := NewClient(allowedAddress)
	far.CheckRedirect = stay

	return &Friends{path: phone.state + "/friends.json", phone: phone, near: near, far: far,
		clocks: map[string]time.Duration{}, asked: map[string]time.Time{}, silent: map[string]string{}, noted: map[string]time.Time{}}
}

func (f *Friends) List() (all []Friend) {
	if err := readJSON(f.path, &all); err != nil {
		log.Printf("friends.json: %v", err)
	}

	return all
}

func (f *Friends) Get(id string) (Friend, bool) {
	all := f.List()

	if i := slices.IndexFunc(all, func(one Friend) bool { return one.ID == id }); i >= 0 {
		return all[i], true
	}

	return Friend{}, false
}

// place finds the friend and the share of "@name/share".
func (f *Friends) place(root string) (Friend, string, error) {
	name, share, _ := strings.Cut(strings.TrimPrefix(root, friendMark), "/")

	for _, one := range f.List() {
		if one.Name == name {
			return one, share, nil
		}
	}

	return Friend{}, "", errUnknownFriend
}

func (f *Friends) edit(id string, change func(*Friend)) error {
	return editJSON(f.path, func(all *[]Friend) error {
		i := slices.IndexFunc(*all, func(one Friend) bool { return one.ID == id })
		if i < 0 {
			return errUnknownFriend
		}
		change(&(*all)[i])

		return nil
	})
}

func (f *Friends) remove(id string) error {
	return editJSON(f.path, func(all *[]Friend) error {
		kept := slices.DeleteFunc(slices.Clone(*all), func(one Friend) bool { return one.ID == id })
		if len(kept) == len(*all) {
			return errUnknownFriend
		}
		*all = kept

		return nil
	})
}

// add keeps a friend just met. The one who invites is asked with one key and asks with the other.
func (f *Friends) add(key []byte, met Meet, typed string, gives []Share, invites bool) (Friend, error) {
	toHost, toGuest := directed(key, "to the one who invites"), directed(key, "to the one who joins")
	one := Friend{ID: hexID(directed(key, "number")), Name: friendName(met.Name), Server: met.Server, Typed: typed, Told: toldAddress(met.Address),
		In: toGuest, Out: toHost, Gives: gives, Offers: offered(met.Offers), Added: time.Now()}

	if invites {
		one.In, one.Out = toHost, toGuest
	}
	err := editJSON(f.path, func(all *[]Friend) error {
		if len(*all) >= mostFriends {
			return errors.New("too many friends")
		}
		one.Name = free(one.Name, func(name string) bool {
			return slices.ContainsFunc(*all, func(other Friend) bool { return other.Name == name })
		})
		*all = append(*all, one)

		return nil
	})

	return one, err
}

func directed(key []byte, what string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(meeting + ", " + what))

	return mac.Sum(nil)
}

func hexID(sum []byte) string {
	const digits = "0123456789abcdef"
	id := make([]byte, 12)

	for i := range id {
		id[i] = digits[sum[i]&15]
	}

	return string(id)
}

// friendName fits between the mark and the slash of a place.
func friendName(name string) string {
	return strings.TrimLeft(strings.ReplaceAll(deviceName(name), "/", "-"), friendMark+". ")
}

// free is this name, or "name (2)" and so on.
func free(name string, taken func(string) bool) string {
	if name == "" {
		name = "?"
	}
	final := name

	for i := 2; taken(final); i++ {
		final = name + " (" + strconv.Itoa(i) + ")"
	}

	return final
}

// offered keeps of what a friend says what can be shown.
func offered(all []Offered) []Offered {
	kept := []Offered{}

	for _, one := range all[:min(len(all), mostShares)] {
		if name := shareName(one.Name); name == one.Name && name != "" && slices.Contains(rights, one.Right) {
			kept = append(kept, one)
		}
	}

	return kept
}

func toldAddress(text string) string {
	if u, err := url.Parse(text); err == nil && len(text) < 300 && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil {
		return u.Scheme + "://" + u.Host + strings.TrimRight(u.EscapedPath(), "/")
	}

	return ""
}

// friendAddress is one that the owner typed. Without its beginning, a name of the internet has HTTPS.
func friendAddress(text string) string {
	text = strings.TrimRight(strings.TrimSpace(text), "/")

	if text == "" || strings.Contains(text, "://") {
		return toldAddress(text)
	}
	host := text

	if name, _, err := net.SplitHostPort(text); err == nil {
		host = name
	}

	if nearbyAddress(host) || host != text || !strings.Contains(host, ".") {
		return toldAddress("http://" + text)
	}

	return toldAddress("https://" + text)
}

// self is what this server says of itself to this friend.
func (f *Friends) self(gives []Share) Meet {
	address := f.phone.public
	if address == "" {
		address = f.phone.local
	}
	offers := []Offered{}

	for _, one := range gives {
		offers = append(offers, Offered{one.Name, one.Right})
	}

	return Meet{Name: f.phone.Name(), Server: f.phone.Server(), Address: address, Offers: offers}
}

// Asking

// reply is an answer with its data still closed, and the bytes that came with it.
type reply struct {
	Error string          `json:"error"`
	Now   int64           `json:"now"`
	Data  json.RawMessage `json:"data"`
	raw   []byte
}

// ask has a friend do something, at the first of its addresses that answers. What it refuses is permanent; the rest may pass.
func (f *Friends) ask(ctx context.Context, who Friend, r Request) (reply, error) {
	plain, err := json.Marshal(r)
	if err != nil {
		return reply{}, err
	}

	if r.piece != nil {
		plain = append(append(binary.BigEndian.AppendUint32(nil, uint32(len(plain))), plain...), r.piece...)
	}
	last := error(errFriendSilent)

	for _, way := range []struct {
		address string
		client  *http.Client
	}{{who.Typed, f.near}, {who.Told, f.far}} {
		if way.address == "" {
			continue
		}
		answer, err := f.exchange(ctx, way.client, way.address, who, plain)
		if err == nil || ctx.Err() != nil {
			return answer, err
		}
		var final permanent

		if errors.As(err, &final) && final != errFriendForgot {
			return answer, err
		}
		last = err
	}

	return reply{}, last
}

func (f *Friends) exchange(ctx context.Context, client *http.Client, address string, who Friend, plain []byte) (reply, error) {
	for range 2 {
		answer, err := f.send(ctx, client, address, who, plain)
		if err != nil {
			return reply{}, err
		}

		if answer.Now == 0 {
			if answer.Error != "" {
				return answer, permanent(answer.Error)
			}

			return answer, nil
		}
		// Nothing was done: one of the two clocks is off, or that server has just started.
		f.mu.Lock()
		f.clocks[who.ID] = time.Until(time.UnixMilli(answer.Now))
		f.mu.Unlock()
	}

	return reply{}, errFriendSilent
}

func (f *Friends) send(ctx context.Context, client *http.Client, address string, who Friend, plain []byte) (reply, error) {
	number := newID() + newID()
	body := seal(who.Out, plain, "request|"+who.ID+"|"+number)
	f.mu.Lock()
	now := time.Now().Add(f.clocks[who.ID])
	f.mu.Unlock()
	order, _ := json.Marshal(Announce{number, now.UnixMilli(), int64(len(body))})
	request, err := http.NewRequestWithContext(ctx, "POST", address+"/friends", bytes.NewReader(body))
	if err != nil {
		return reply{}, errFriendSilent
	}
	request.Header.Set("X-Device", who.ID)
	request.Header.Set("X-Order", base64.StdEncoding.EncodeToString(seal(who.Out, order, "order|"+who.ID)))
	request.Header.Set("Content-Type", "application/octet-stream")
	request.Header.Set("User-Agent", "Portolan")
	response, err := client.Do(request)
	if err != nil {
		return reply{}, errFriendSilent
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusUnauthorized {
		return reply{}, errFriendForgot
	}

	if response.StatusCode != http.StatusOK {
		return reply{}, errFriendSilent
	}
	sealed, err := io.ReadAll(io.LimitReader(response.Body, maxAnswer))
	if err != nil {
		return reply{}, errFriendSilent
	}
	opened, err := unseal(who.Out, sealed, "answer|"+number)
	if err != nil {
		return reply{}, errFriendSilent // another server, or someone in between
	}
	var answer reply

	if len(opened) > 4 && opened[0] == 0 { // with the bytes of a file
		size := int(binary.BigEndian.Uint32(opened))
		if size > len(opened)-4 {
			return reply{}, errFriendSilent
		}
		answer.raw, opened = opened[4+size:], opened[4:4+size]
	}

	if err := json.Unmarshal(opened, &answer); err != nil {
		return reply{}, errFriendSilent
	}

	return answer, nil
}

// get asks, and reads the answer into a value.
func (f *Friends) get(ctx context.Context, who Friend, r Request, value any) error {
	answer, err := f.ask(ctx, who, r)
	if err != nil {
		return err
	}

	if value == nil {
		return nil
	}

	if json.Unmarshal(answer.Data, value) != nil {
		return errFriendSilent
	}

	return nil
}

// Seen is a friend as the phones see it.
type Seen struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Address string    `json:"address"`
	Gives   []Share   `json:"gives"`
	Offers  []Offered `json:"offers"`
	Online  bool      `json:"online"`
	Error   string    `json:"error,omitempty"`
}

// Look says how they all are, asking those that were not asked lately.
func (f *Friends) Look(ctx context.Context) []Seen {
	var waiting sync.WaitGroup

	for _, one := range f.List() {
		f.mu.Lock()
		late := time.Since(f.asked[one.ID]) > helloEvery
		f.mu.Unlock()

		if late {
			waiting.Go(func() { f.hello(ctx, one) })
		}
	}
	waiting.Wait()
	all := []Seen{}

	for _, one := range f.List() {
		f.mu.Lock()
		why := f.silent[one.ID]
		f.mu.Unlock()
		address := one.Typed
		if address == "" {
			address = one.Told
		}
		all = append(all, Seen{one.ID, one.Name, address, one.Gives, one.Offers, why == "", why})
	}

	return all
}

func (f *Friends) hello(ctx context.Context, one Friend) {
	ctx, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	var met Meet
	mine := f.self(nil).Address
	err := f.get(ctx, one, Request{Op: "hello", Friendship: Friendship{Address: mine}}, &met)
	f.mu.Lock()
	f.asked[one.ID] = time.Now()

	if delete(f.silent, one.ID); err != nil {
		f.silent[one.ID] = err.Error()
	}
	f.mu.Unlock()

	if err != nil {
		return
	}

	if offers, told := offered(met.Offers), toldAddress(met.Address); !slices.Equal(offers, one.Offers) || told != one.Told {
		f.edit(one.ID, func(kept *Friend) { kept.Offers, kept.Told = offers, told })
	}
}

// again forgets what is known of how a friend is, after a change.
func (f *Friends) again(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.asked, id)
}

// Meeting

// invitation is the pairing mode of friends, with what the next one will be given.
func (f *Friends) invitation() pairingMode {
	return pairingMode{path: f.phone.state + "/invitation.json", life: inviteLife}
}

// Join meets the server that invites, at the address and with the code its owner sent.
func (f *Friends) Join(ctx context.Context, address, code string, gives []Share) (Friend, error) {
	address = friendAddress(address)
	if address == "" {
		return Friend{}, errors.New("invalid address")
	}
	ctx, stop := context.WithTimeout(ctx, 25*time.Second)
	defer stop()
	session, share, finish, err := askPairing(meeting, strings.Join(strings.Fields(code), ""))
	if err != nil {
		return Friend{}, err
	}
	var begun struct {
		ID    string
		Share []byte
	}
	body, _ := json.Marshal(map[string][]byte{"session": session, "share": share})
	answer, err := f.knock(ctx, address+"/join", body)
	if err != nil {
		return Friend{}, err
	}

	if json.Unmarshal(answer, &begun) != nil || !identifier.MatchString(begun.ID) {
		return Friend{}, errors.New("no Portolan at this address")
	}
	key, err := finish(begun.Share)
	if err != nil {
		return Friend{}, errors.New("no Portolan at this address")
	}
	mine, _ := json.Marshal(f.self(gives))
	sealed, err := f.knock(ctx, address+"/join/"+begun.ID, seal(key, mine, "pair|"+begun.ID))
	if err != nil {
		return Friend{}, err
	}
	var met Meet

	if plain, err := unseal(key, sealed, "paired|"+begun.ID); err != nil || json.Unmarshal(plain, &met) != nil {
		return Friend{}, errors.New("no Portolan at this address")
	}

	if met.Server == f.phone.Server() {
		return Friend{}, errors.New("this is your own server")
	}

	return f.add(key, met, address, gives, false)
}

func (f *Friends) knock(ctx context.Context, address string, body []byte) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, "POST", address, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid address")
	}
	request.Header.Set("User-Agent", "Portolan")
	response, err := f.near.Do(request)
	if err != nil {
		return nil, errFriendSilent
	}
	defer response.Body.Close()

	switch response.StatusCode {
	case http.StatusOK:
		return io.ReadAll(io.LimitReader(response.Body, 1<<20))
	case http.StatusConflict:
		return nil, errors.New("this server does not wait for a friend: ask for a new code")
	case http.StatusUnauthorized:
		return nil, errors.New("wrong code")
	}

	return nil, errors.New("no Portolan at this address")
}

// Asked by a phone

// passed is what a phone may ask about files that are away. A friend decides, by the rights it gave.
var passed = []string{"browse", "folders", "search", "read", "info", "probe", "convert", "mkdir", "write", "rename", "trash"}

// beyond answers a phone about the places of a friend, and those of the clouds.
func (api *API) beyond(device Device, r Request) (any, error) {
	patience := 25 * time.Second // the phone gets an answer before this server hangs up

	if r.Op == "read" || r.Op == "write" || r.Op == "segment" {
		patience = 4 * time.Minute
	}
	ctx, stop := context.WithTimeout(api.manager.ctx, patience)
	defer stop()

	if isAway(r.Convert) {
		id, conversion, _ := strings.Cut(strings.TrimPrefix(r.Convert, friendMark), ":")
		who, found := api.friends.Get(id)
		if !found {
			return nil, errUnknownFriend
		}
		answer, err := api.friends.ask(ctx, who, Request{Op: r.Op, Lang: r.Lang, Convert: conversion, View: View{Offset: r.Offset}})
		if err != nil || r.Op != "segment" {
			return nil, err
		}

		return answer.chunk()
	}

	within := isCloud(r.Root) && r.Root == r.ToRoot && (r.Op == "move" || r.Op == "copy") // the cloud does it by itself

	if r.Op == "copy" && !within {
		folders := api.folders.as(api.guard.open(device.ID))

		return api.each(device, r, r.Items, func(i Item) string { return detail(r.Root, i.Dir, i.Name) }, func(i Item) (string, error) {
			job, err := api.manager.Exchange(folders, r.Root, i, Folder{r.ToRoot, r.ToDir})

			return job.ID, err
		})
	}
	there, share, err := api.manager.away(r.Root)
	if err != nil {
		return nil, err
	}

	if !within && (!slices.Contains(passed, r.Op) || isAway(r.ToRoot)) {
		return nil, errors.New("not possible with files that are elsewhere: copy them to your server first")
	}
	passes := Request{Op: r.Op, Folder: Folder{share, r.Dir}, Order: Order{Name: r.Name}, View: r.View,
		Change: Change{Items: r.Items, To: r.To, Upload: r.Upload, Size: r.Size, Modified: r.Modified, Sure: r.Sure}, Lang: r.Lang, Height: r.Height, Audio: r.Audio, piece: r.piece}

	if within {
		passes.ToDir = r.ToDir
	}
	var answer reply

	if within {
		answer, err = api.patiently(ctx, there, passes)
	} else {
		answer, err = there.ask(ctx, passes)
	}

	switch r.Op {
	case "mkdir", "rename":
		api.journal.Write(device.Name, r.Op, detail(r.Root, r.Dir, r.Name), err)
	case "trash", "move", "copy":
		for _, i := range r.Items {
			api.journal.Write(device.Name, r.Op, detail(r.Root, i.Dir, i.Name), err)
		}
	}
	if err != nil {
		return nil, err
	}

	switch r.Op {
	case "read":
		return answer.chunk()
	case "convert":
		var c Conversion

		if json.Unmarshal(answer.Data, &c) != nil {
			return nil, errFriendSilent
		}
		c.ID = friendMark + there.(friendly).who.ID + ":" + c.ID // a cloud converts nothing

		return c, nil
	}

	return answer.Data, nil
}

// patiently lets a cloud move or copy by itself for as long as it takes: some only answer once a film is copied whole. The phone does not wait that long. It
// is then told that it goes on, as for a job, and sees the result when it looks again.
func (api *API) patiently(ctx context.Context, there keeper, r Request) (reply, error) {
	type result struct {
		answer reply
		err    error
	}
	done := make(chan result, 1)
	go func() {
		long, stop := context.WithTimeout(api.manager.ctx, time.Hour)
		defer stop()
		answer, err := there.ask(long, r)
		if err != nil {
			log.Printf("%s inside a cloud: %v", r.Op, err)
		}
		done <- result{answer, err}
	}()

	select {
	case one := <-done:
		return one.answer, one.err
	case <-ctx.Done():
		data, err := json.Marshal(Outcome{Done: len(r.Items), Failed: []string{}, Jobs: []string{newID()}})

		return reply{Data: data}, err
	}
}

func (a reply) chunk() (Chunk, error) {
	var c Chunk

	if json.Unmarshal(a.Data, &c) != nil {
		return Chunk{}, errFriendSilent
	}
	c.data = a.raw

	return c, nil
}

// befriend is what the phones do with the list itself.
func (api *API) befriend(device Device, r Request) (any, error) {
	f := api.friends

	switch r.Op {
	case "friends":
		all := f.Look(api.manager.ctx)
		answer := map[string]any{"friends": all}

		for i := range all {
			all[i].Error = translate(r.Lang, all[i].Error)
		}

		if now := f.invitation().read(); now.active() {
			answer["invitation"] = f.shown(now)
		}

		return answer, nil
	case "uninvite":
		return nil, f.invitation().turnOff()
	case "unfriend":
		who, found := f.Get(r.Friend)
		if !found {
			return nil, errUnknownFriend
		}
		err := f.remove(who.ID)
		api.journal.Write(device.Name, r.Op, who.Name, err)
		go func() { // it does not matter if it cannot be reached: the keys are gone here
			ctx, stop := context.WithTimeout(api.manager.ctx, 20*time.Second)
			defer stop()
			f.ask(ctx, who, Request{Op: "leave"})
		}()

		return nil, err
	}
	gives, err := api.folders.shareable(r.Gives)
	if err != nil {
		return nil, err
	}

	switch r.Op {
	case "invite":
		now, err := f.invitation().invite(gives)
		api.journal.Write(device.Name, r.Op, told(gives), err)

		return f.shown(now), err
	case "join":
		who, err := f.Join(api.manager.ctx, r.Address, r.Code, gives)
		api.journal.Write(device.Name, r.Op, who.Name+": "+told(gives), err)

		return map[string]string{"id": who.ID, "name": who.Name}, err
	case "friend": // other folders, other rights, another address
		address := friendAddress(r.Address)
		if address == "" && strings.TrimSpace(r.Address) != "" {
			return nil, errors.New("invalid address")
		}
		err := f.edit(r.Friend, func(one *Friend) {
			if one.Gives = gives; address != one.Told {
				one.Typed = address
			}
		})
		f.again(r.Friend)
		api.journal.Write(device.Name, r.Op, told(gives), err)

		return nil, err
	}

	return nil, errors.New("unknown operation")
}

// shown is an invitation as the owner sends it: the address and the code, and both in one link.
func (f *Friends) shown(now pairingState) map[string]any {
	address := f.self(nil).Address

	return map[string]any{"code": now.Code, "until": now.Until, "address": address,
		"link": "portolan://friend?" + url.Values{"address": {address}, "code": {now.Code}}.Encode()}
}

func told(gives []Share) string {
	all := []string{}

	for _, one := range gives {
		all = append(all, path.Join(one.Root, one.Dir)+" ("+one.Right+")")
	}

	return strings.Join(all, ", ")
}
