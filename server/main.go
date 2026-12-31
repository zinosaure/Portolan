// Portolan lets a paired phone browse, change, play and fill the folders of this machine. See ../docs.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // the image has none, and TZ would silently mean UTC
)

// Only the "testsites" build changes this, for the emulator test.
var allowedAddress = publicAddress

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}

	return fallback
}

// release is set by the build, from the file VERSION.
var release = "dev"

const usage = `usage: portolan <command>

  serve               what the container runs
  password            a new password for the pairing page, unless PORTOLAN_PASSWORD gives it
  pair                turns pairing mode on: the code to type in the app
  list                the paired phones
  revoke <id>         removes one
  code                a new key for the one-time codes of protected folders
  version`

func main() {
	log.SetFlags(0)
	syscall.Umask(0o022)
	state := env("PORTOLAN_STATE", "/state")
	devices, codes := &Devices{path: state + "/devices.json"}, &Codes{path: state + "/codes.json", now: time.Now}
	phone := &Phone{state: state, name: strings.TrimSpace(os.Getenv("PORTOLAN_NAME")), app: env("PORTOLAN_APP", "/usr/share/portolan"), wireguard: env("PORTOLAN_WIREGUARD", "/wireguard"), local: serverAddress(os.Getenv("PORTOLAN_LOCAL")),
		public: serverAddress(os.Getenv("PORTOLAN_PUBLIC"))}
	command, argument := "", ""

	if len(os.Args) > 1 {
		command = os.Args[1]
	}

	if len(os.Args) > 2 {
		argument = os.Args[2]
	}
	var err error

	switch command {
	case "serve":
		err = serve(state, phone, devices, codes)
	case "password":
		if os.Getenv("PORTOLAN_PASSWORD") != "" {
			err = errors.New("the password is PORTOLAN_PASSWORD, in the settings: change it there")

			break
		}
		var password string

		if password, err = newPassword(state + pagePassword); err == nil {
			fmt.Println(password)
		}
	case "pair":
		err = pair(phone)
	case "list":
		err = list(devices)
	case "code":
		var link string

		if link, err = codes.New(phone.host()); err == nil {
			err = drawn(link, "Scan it with an authenticator app. The key before this one stops working.")
		}
	case "revoke":
		err = devices.Revoke(argument)
	case "version":
		fmt.Println(release)
	case "confined": // see confine.go
		err = confinedCommand(os.Args[2:])
	default:
		err = errors.New(usage)
	}
	if err != nil {
		log.Fatal(err)
	}
}

const pagePassword = "/password.json"

func serve(state string, phone *Phone, devices *Devices, codes *Codes) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	folders := &Folders{base: env("PORTOLAN_ROOTS", "/browsable"), readOnly: env("PORTOLAN_READONLY", "/readonly"), reserve: 10 << 30, part: 20,
		host: hostPaths(os.Getenv("PORTOLAN_HOST_PATHS")), all: env("PORTOLAN_HIDDEN", "off") == "on"}
	folders.keeps(state)

	if err := folders.useBin(env("PORTOLAN_TRASH", "/trash")); err != nil {
		return fmt.Errorf("the folder of the trash: %w", err)
	}
	manager, err := NewManager(ctx, state+"/jobs.json", folders, NewClient(allowedAddress))
	if err != nil {
		return err
	}

	manager.exits = NewExits(os.Getenv("PORTOLAN_GLUETUN"), os.Getenv("PORTOLAN_GLUETUN_KEY"), os.Getenv("PORTOLAN_GLUETUN_PROXY"), env("PORTOLAN_GLUETUN_LISTS", "/gluetun"), devices)

	if manager.sites = env("PORTOLAN_SITES", "off") == "on"; manager.sites {
		go manager.tools.Keep(ctx)
	}
	days, err := strconv.Atoi(env("PORTOLAN_TRASH_DAYS", "30"))
	if err != nil || days < 1 {
		return errors.New("PORTOLAN_TRASH_DAYS is a number of days")
	}
	phone.trashDays = days
	phone.apps = NewApps(os.Getenv("PORTOLAN_APPS"), os.Getenv("PORTOLAN_APPS_KEY"))
	phone.shell = NewShell(os.Getenv("PORTOLAN_SSH"), phone.local)
	go func() {
		for ; ctx.Err() == nil; time.Sleep(time.Hour) {
			folders.PurgeOld(time.Duration(days)*24*time.Hour, manager.Holds)
		}
	}()
	guard := &Guard{until: map[string]time.Time{}, verify: codes.Verify}
	api := NewAPI(devices, manager, folders, phone, NewConverter(ctx, state+"/convert"), guard, env("PORTOLAN_DEFAULT_ROOT", ""))
	manager.Begin() // not before this line: it has given the friends and the clouds to the queue
	page := NewPage(&PairingPage{devices: devices, codes: codes, phone: phone, password: state + pagePassword, chosen: os.Getenv("PORTOLAN_PASSWORD"), logs: state + "/logs"})
	ended := make(chan error, 2)
	servers := []*http.Server{{Addr: env("PORTOLAN_LISTEN", ":8096"), Handler: api}, {Addr: env("PORTOLAN_PAGE_LISTEN", ":8097"), Handler: page}}

	for _, server := range servers {
		server.ReadHeaderTimeout = 10 * time.Second
		server.ReadTimeout = 30 * time.Second
		server.WriteTimeout = 30 * time.Second
		server.IdleTimeout = 2 * time.Minute
		go func() { ended <- server.ListenAndServe() }()
	}
	log.Printf("Portolan %s: phones on %s, pairing page on %s", release, servers[0].Addr, servers[1].Addr)

	if phone.local == "" && phone.public == "" {
		log.Print("PORTOLAN_LOCAL and PORTOLAN_PUBLIC are empty: the pairing page cannot say where this server is")
	}

	select {
	case err = <-ended:
		stop()
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		for _, server := range servers {
			server.Shutdown(shutdown)
		}
	}
	manager.Wait()

	return err
}

func pair(phone *Phone) error {
	now, err := phone.phones().turnOn()
	if err != nil {
		return err
	}
	note := "Code: " + now.Code

	if phone.local != "" {
		note += "\nLocal address: " + phone.local
	}

	if phone.public != "" {
		note += "\nPublic address: " + phone.public
	}

	return drawn(phone.pairingLink(now.Code), note+fmt.Sprintf("\n\nGood once, for %d minutes.", int(time.Until(now.Until).Minutes()+0.99)))
}

// drawn prints a link as a QR code for the terminal, then as text.
func drawn(link, note string) error {
	qr := exec.Command("qrencode", "-t", "ANSIUTF8")
	qr.Stdin, qr.Stdout = strings.NewReader(link), os.Stdout
	if err := qr.Run(); err != nil {
		log.Printf("(no QR code: %v)", err)
	}
	fmt.Printf("\n%s\n\n%s\n", link, note)

	return nil
}

func list(devices *Devices) error {
	all, err := devices.List()

	for _, d := range all {
		fmt.Printf("%s  %s\n", d.ID, d.Name)
	}

	return err
}
