package main

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"regexp"
)

var privateKey = regexp.MustCompile(`(?m)^\s*PrivateKey\s*=\s*(\S+)`)

// VPN is the WireGuard profile this phone comes home with. The one that the owner put in vpn.conf is for all the phones. The ones made
// by a WireGuard container (docker-compose.wireguard.yaml) go to one phone each, because two phones with the same one cut each other
// off. The profile of a phone that was removed goes to nobody else: that phone still has it, and the owner may be about to have it refused.
func (p *Phone) VPN(device string) string {
	if config, err := os.ReadFile(filepath.Join(p.state, "vpn.conf")); err == nil {
		return string(config)
	}
	found, _ := filepath.Glob(filepath.Join(p.wireguard, "peer*", "peer*.conf"))

	if len(found) == 0 {
		return ""
	}
	mine := ""
	err := editJSON(p.state+"/peers.json", func(given *map[string]string) error { // phone -> its profile
		if *given == nil {
			*given = map[string]string{}
		}
		taken := map[string]bool{}

		for _, profile := range *given {
			taken[profile] = true
		}
		free, name := "", ""

		for _, path := range found {
			config, err := os.ReadFile(path)
			key := privateKey.FindSubmatch(config)
			if err != nil || key == nil {
				continue
			}
			// By its key: the container may write the rest of a profile anew, or put another key under the same name.
			sum := sha256.Sum256(key[1])
			profile := hex.EncodeToString(sum[:8])

			if profile == (*given)[device] {
				mine = string(config)

				return nil
			}

			if free == "" && !taken[profile] {
				free, name = string(config), profile
			}
		}

		if mine = free; free != "" {
			(*given)[device] = name
		}

		return nil
	})
	if err != nil {
		log.Printf("peers.json: %v", err)

		return ""
	}

	if mine == "" {
		log.Print("no WireGuard profile left for another phone: see docs/vpn.md")
	}

	return mine
}
