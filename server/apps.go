package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The applications of this computer, each shown on a phone by itself. They are in containers, with an agent that films them and moves their mouse
// (apps/base/agent): one is made for a program, another holds all those of a kind that are put in its folder. This server is the only one that can speak
// to the agents. It stands between them and the phone: it checks who asks, and seals what goes by.
type Apps struct {
	key     string
	address []string // of the agents
	client  *http.Client
}

// box is what an agent says of its container.
type box struct {
	Holds    string `json:"holds"` // "appimage" or "windows" when programs can be added to it
	Programs []App  `json:"programs"`
}

// App is one of them, as the phones see it.
type App struct {
	ID      string `json:"id"` // the number of its container, then its own name there
	Name    string `json:"name"`
	Kind    string `json:"kind,omitempty"`
	Running bool   `json:"running"`
	Watched bool   `json:"watched"`         // on a phone, perhaps another one
	Added   bool   `json:"added,omitempty"` // by a phone, which can take it away
	Error   string `json:"error,omitempty"`
}

// Showing is the part of an order that opens an application.
type Showing struct {
	App    string  `json:"app"`
	Width  int     `json:"width"`
	Height int     `json:"height"`
	Scale  float64 `json:"scale"`
}

var errUnknownApp = errors.New("unknown application")

func NewApps(addresses, key string) *Apps {
	// To take a program away, an agent closes it, then deletes all that it kept. Any longer, and this server would hang up on the phone.
	a := &Apps{key: key, client: &http.Client{Timeout: 25 * time.Second}}

	for _, one := range strings.Split(addresses, ",") {
		if one = strings.TrimRight(strings.TrimSpace(one), "/"); one == "" {
			continue
		}

		if !strings.Contains(one, "://") { // the name of a container is enough
			one = "http://" + one + ":8090"
		}
		a.address = append(a.address, one)
	}

	return a
}

func (a *Apps) there() bool { return a != nil && len(a.address) > 0 }

// find gives the address of an application, and what to add there to name it.
func (a *Apps) find(id string) (address, program string, err error) {
	number, program, _ := strings.Cut(id, "/")

	if i, err := strconv.Atoi(number); err == nil && a != nil && i >= 0 && i < len(a.address) {
		return a.address[i], "program=" + url.QueryEscape(program), nil
	}

	return "", "", errUnknownApp
}

func (a *Apps) ask(ctx context.Context, method, address string, value any) error {
	request, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		return err
	}
	request.Header.Set("X-Key", a.key)
	response, err := a.client.Do(request)
	if err != nil {
		return errors.New("this application does not answer")
	}
	defer response.Body.Close()

	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return errors.New("this application refuses the key of this server")
	case http.StatusNotFound:
		return errUnknownApp
	default:
		return errors.New("this application could not do it: the journal of its container says why")
	}

	if value == nil {
		return nil
	}

	return json.NewDecoder(io.LimitReader(response.Body, 1<<16)).Decode(value)
}

// List asks all of them how they are, and says whether a phone can add some.
func (a *Apps) List(ctx context.Context) (all []App, adds bool) {
	all = []App{}

	for i, one := range a.boxes(ctx) {
		adds = adds || one.Holds != ""

		for _, app := range one.Programs {
			app.ID, app.Name, app.Added = strconv.Itoa(i)+"/"+app.ID, deviceName(app.Name), one.Holds != ""
			all = append(all, app)
		}
	}

	return all, adds
}

func (a *Apps) boxes(ctx context.Context) []box {
	ctx, stop := context.WithTimeout(ctx, 5*time.Second) // the others do not wait for one that is down
	defer stop()
	all := make([]box, len(a.address))
	var waiting sync.WaitGroup

	for i, address := range a.address {
		waiting.Go(func() {
			if err := a.ask(ctx, "GET", address+"/", &all[i]); err != nil {
				all[i] = box{Programs: []App{{Name: hostOf(address), Error: err.Error()}}}
			}
		})
	}
	waiting.Wait()

	return all
}

func hostOf(address string) string {
	host, err := url.Parse(address)
	if err != nil {
		return ""
	}

	return host.Hostname()
}

// Do closes an application, or takes away one that a phone had added, with all that it kept.
func (a *Apps) Do(ctx context.Context, what, id string) error {
	address, program, err := a.find(id)
	if err != nil {
		return err
	}

	return a.ask(ctx, "POST", address+"/"+what+"?"+program, nil)
}

// installing is the job that copies a program into the folder of a container. Its agent shows it once it is whole.
const installing = "app"

// chosenNote is a file that the copy of a whole folder gets, since it can hold several programs: the one that was chosen, by its path there. The agent opens
// that one, see chosen in apps/base/agent/programs.go.
const chosenNote = ourMark + "-program"

// programFolders only hold the programs of the folder above, where the files that these need are.
var programFolders = regexp.MustCompile(`(?i)(/(bin|binaries|win32|win64|x86|x64))+$`)

// wholeFolder is what is copied with a program of this folder, and never a shared place itself. The app names it beforehand: FilesActivity.java has the same
// rule.
func wholeFolder(dir string) string {
	return programFolders.ReplaceAllString(path.Clean(clean(dir)), "")
}

// Install puts a program among the applications: a file .AppImage or .exe, or the whole folder of the latter.
func (m *Manager) Install(f *Folders, apps *Apps, from string, item Item, whole bool) (Job, error) {
	source, err := f.path(item)
	if err != nil {
		return Job{}, err
	}
	name, extension, chosen := path.Base(source), path.Ext(source), ""
	wanted := map[string]string{".appimage": "appimage", ".exe": "windows"}[strings.ToLower(extension)]

	if wanted == "" {
		return Job{}, errors.New("only a .AppImage or a .exe can become an application")
	}

	if whole {
		folder := wholeFolder(path.Dir(source))
		if folder == "." {
			return Job{}, errors.New("this program is not in a folder of its own")
		}

		// It has the name of the program, since others can come from the same folder. One whose programs are in a folder apart is a single application.
		if name = strings.TrimSuffix(name, extension); folder != path.Dir(source) {
			name = path.Base(folder)
		}
		source, chosen = folder, strings.TrimPrefix(source, folder+"/")
	}

	if !apps.there() {
		return Job{}, errors.New("the applications are not turned on: see docs/apps.md")
	}
	i := slices.IndexFunc(apps.boxes(m.ctx), func(one box) bool { return one.Holds == wanted })

	if i < 0 {
		return Job{}, errors.New("the applications are not turned on: see docs/apps.md")
	}

	if !isAway(from) {
		folder, err := f.reach(from, path.Dir(source), false)
		if err != nil {
			return Job{}, explain(err)
		}
		defer folder.Close()

		if info, err := folder.Lstat(path.Base(source)); err != nil {
			return Job{}, explain(err)
		} else if info.Mode()&fs.ModeSymlink != 0 { // it would be copied as it is, and lead nowhere there
			return Job{}, errors.New("this is only a link: add the program from where it really is")
		}
	}

	return m.enqueue(f, &record{Job: Job{Kind: installing, Name: fileName(name, "", "")}, From: from, Source: source, App: hostOf(apps.address[i]), Chosen: chosen}), nil
}

// shelf is the folder of a container, that it shares with this server.
func (m *Manager) shelf(app string) (*os.Root, error) {
	folder := filepath.Join(filepath.Dir(m.path), "apps", filepath.Base(app), "program")

	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}

	return os.OpenRoot(folder)
}

// open begins to look at an application.
func (a *Apps) open(s Showing) (net.Conn, *bufio.Reader, error) {
	address, program, err := a.find(s.App)
	if err != nil {
		return nil, nil, err
	}
	where, err := url.Parse(address)
	if err != nil {
		return nil, nil, err
	}
	conn, err := net.DialTimeout("tcp", where.Host, 5*time.Second)
	if err != nil {
		return nil, nil, errors.New("this application does not answer")
	}
	request, _ := http.NewRequest("GET", address+"/stream?"+url.Values{"width": {strconv.Itoa(s.Width)}, "height": {strconv.Itoa(s.Height)},
		"scale": {strconv.FormatFloat(s.Scale, 'f', 2, 64)}}.Encode()+"&"+program, nil)
	request.Header.Set("X-Key", a.key)
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", "portolan")
	conn.SetDeadline(time.Now().Add(20 * time.Second)) // it may have to start
	in := bufio.NewReaderSize(conn, 1<<16)
	var response *http.Response

	if err = request.Write(conn); err == nil {
		response, err = http.ReadResponse(in, request)
	}

	if err != nil { // the phone shows the reason: not that of the network
		err = errors.New("this application does not answer")
	} else if response.StatusCode != http.StatusSwitchingProtocols {
		err = errors.New("this application does not start")
	}
	if err != nil {
		conn.Close()

		return nil, nil, err
	}
	conn.SetDeadline(time.Time{})

	return conn, in, nil
}

const mostShown = 16 << 20

// stream shows an application to a phone, until one of the two leaves. The phone proves who it is before anything is opened, with an order of the
// same kind as for any request (see api.go).
func (api *API) stream(w http.ResponseWriter, r *http.Request) {
	device, known := api.devices.Get(r.Header.Get("X-Device"))
	var order struct {
		Announce
		Showing
		Lang string `json:"lang"` // of the phone, for the messages
	}
	raw, err := base64.StdEncoding.DecodeString(r.Header.Get("X-Order"))
	if !known || err != nil {
		refuse(w)

		return
	}
	plain, err := unseal(device.Key, raw, "stream|"+device.ID)
	now := time.Now()

	if err != nil || json.Unmarshal(plain, &order) != nil || order.ID == "" {
		refuse(w)

		return
	}

	if sent := time.UnixMilli(order.Time); sent.Before(api.started) || now.Sub(sent).Abs() > maxSkew || !api.fresh(device.ID, order.ID, now) {
		refuse(w)

		return
	}
	phone, err := upgrade(w, r)
	if err != nil {
		return
	}
	defer phone.conn.Close()
	out, in := oneWay(device.Key, order.ID, "to the phone"), oneWay(device.Key, order.ID, "from the phone")
	app, film, err := api.apps.open(order.Showing)
	api.journal.Write(device.Name, "app", order.App, err)
	if err != nil {
		phone.write(socketBytes, out.seal(append([]byte{appEnd}, translate(order.Lang, err.Error())...)))

		return
	}
	defer app.Close()

	// A phone that is removed stops seeing at once, or nearly.
	still := time.NewTicker(5 * time.Second)
	defer still.Stop()
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-done:
				return
			case <-still.C:
				if _, known := api.devices.Get(device.ID); !known {
					phone.conn.Close()
					app.Close()
				}
			}
		}
	}()
	go func() {
		defer app.Close()

		for {
			message, err := phone.read()
			if err != nil {
				return
			}
			plain, err := in.open(message)
			if err != nil || len(plain) == 0 {
				log.Printf("a phone said something that does not open: %v", err)

				return
			}
			head := binary.BigEndian.AppendUint32([]byte{plain[0]}, uint32(len(plain)-1))
			app.SetWriteDeadline(time.Now().Add(20 * time.Second))

			if _, err := app.Write(append(head, plain[1:]...)); err != nil {
				return
			}
		}
	}()

	for {
		head := make([]byte, 5)

		if _, err := io.ReadFull(film, head); err != nil {
			break
		}
		size := binary.BigEndian.Uint32(head[1:])
		if size > mostShown {
			break
		}
		message := make([]byte, 1+size)
		message[0] = head[0]

		if _, err := io.ReadFull(film, message[1:]); err != nil {
			break
		}

		if phone.write(socketBytes, out.seal(message)) != nil {
			break
		}
	}
	phone.write(socketClose, nil)
}

const appEnd = 6 // see apps/base/agent/film.go
