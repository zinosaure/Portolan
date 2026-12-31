package main

import (
	"fmt"
	"os"
	"testing"
)

// Two phones with the same profile would cut each other off.
func TestOneProfileEach(t *testing.T) {
	state, folder := t.TempDir(), t.TempDir()
	put := func(name, key, more string) {
		os.MkdirAll(folder+"/"+name, 0o755)
		os.WriteFile(fmt.Sprintf("%s/%s/%s.conf", folder, name, name), []byte("[Interface]\nPrivateKey = "+key+"\n"+more), 0o600)
	}
	p := &Phone{state: state, wireguard: folder}

	if got := p.VPN("a"); got != "" {
		t.Error(got)
	}
	put("peer1", "AAA=", "")
	put("peer2", "BBB=", "")
	one, two := p.VPN("a"), p.VPN("b")

	if one != "[Interface]\nPrivateKey = AAA=\n" || two != "[Interface]\nPrivateKey = BBB=\n" || p.VPN("a") != one || p.VPN("b") != two {
		t.Error(one, two)
	}

	if got := p.VPN("c"); got != "" {
		t.Error("shared: ", got)
	}
	put("peer2", "BBB=", "# another address\n")

	if got := p.VPN("b"); got != two+"# another address\n" {
		t.Error(got)
	}
	put("peer1", "CCC=", "") // the owner had the key of a lost phone changed

	if got := p.VPN("c"); got != "[Interface]\nPrivateKey = CCC=\n" {
		t.Error(got)
	}

	if got := p.VPN("a"); got != "" {
		t.Error(got)
	}
	os.WriteFile(state+"/vpn.conf", []byte("mine"), 0o600)

	if got := p.VPN("a"); got != "mine" {
		t.Error(got)
	}
}
