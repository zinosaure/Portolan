package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Phone is what the app needs besides downloads: who this server is, the VPN profile and its own updates.
type Phone struct {
	state  string // may hold vpn.conf, see vpn.go
	name   string // of this server, among those of a phone
	app    string // holds update.json and portolan.apk, put in the image by release.sh
	local  string // address at home, and through a VPN: the only one that will do for SSH
	public string // address from anywhere, through a proxy

	trashDays int // what the app says of the trash
	shell     *Shell
	apps      *Apps
	wireguard string // the folder of a WireGuard container, see vpn.go
}

// Update describes the APK that goes with this server. The page installs it on a new phone. Later versions come from GitHub, where they are
// published, unless this server is one in development (Dev): it then offers its own to the phones, see "release.sh dev".
type Update struct {
	Dev    bool   `json:"dev,omitempty"`
	Code   int    `json:"code"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Server tells this server from the others a phone may be paired with, whatever its addresses and its name become.
func (p *Phone) Server() string {
	var id string
	err := editJSON(p.state+"/server.json", func(kept *string) error {
		if !identifier.MatchString(*kept) {
			*kept = newID()
		}
		id = *kept

		return nil
	})
	if err != nil {
		log.Printf("server.json: %v", err)
	}

	return id
}

func (p *Phone) Name() string {
	if p.name != "" {
		return p.name
	}

	return p.host()
}

func (p *Phone) Update() Update {
	var u Update

	if data, err := os.ReadFile(filepath.Join(p.app, "update.json")); err == nil {
		json.Unmarshal(data, &u)
	}

	return u
}

// ServeAPK needs no key: the checksum in the address is only told to paired phones, and Android
// checks the signature.
func (p *Phone) ServeAPK(w http.ResponseWriter, r *http.Request) {
	if u := p.Update(); u.SHA256 == "" || r.PathValue("sha256") != u.SHA256 {
		http.NotFound(w, r)

		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Hour))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	http.ServeFile(w, r, filepath.Join(p.app, "portolan.apk"))
}
