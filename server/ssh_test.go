package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestShellAddress(t *testing.T) {
	for setting, want := range map[string]string{"": "192.0.2.1:22", "off": "", "192.0.2.9": "192.0.2.9:22", "nas:2222": "nas:2222"} {
		if got := NewShell(setting, "http://192.0.2.1:8096").address; got != want {
			t.Errorf("%q: %q", setting, got)
		}
	}

	if NewShell("", "").address != "" {
		t.Error("no local address, no terminal")
	}

	if _, err := NewShell("off", "").Info(context.Background()); err == nil {
		t.Error("switched off, and it answers")
	}
}

// A machine that shows one key, and refuses to speak of the others.
func fakeSSH(t *testing.T, kind string, key []byte) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				io.WriteString(c, "Welcome\r\nSSH-2.0-Fake\r\n")
				in := bufio.NewReader(c)
				in.ReadString('\n')
				offers, err := readPacket(in)

				if err != nil || !bytes.Contains(offers, field(kind)) {
					c.Write(packet([]byte{sshDisconnect, 0, 0, 0, 3}))

					return
				}
				c.Write(packet([]byte{sshIgnore, 0, 0, 0, 0}))
				c.Write(packet(append([]byte{sshOffers}, make([]byte, 60)...)))

				if share, err := readPacket(in); err != nil || share[0] != sshShare || len(share) != 37 {
					return
				}
				c.Write(packet(append([]byte{sshShared}, append(field(string(key)), 1, 2, 3)...)))
			}()
		}
	}()

	return listener.Addr().String()
}

func TestMachineKeys(t *testing.T) {
	for _, kind := range []string{"ecdsa-sha2-nistp256", "rsa-sha2-512"} { // the last one too, after four refusals
		info, err := NewShell(fakeSSH(t, kind, []byte("the key")), "").Info(context.Background())

		if err != nil || info.Host != "127.0.0.1" || len(info.Keys) != 1 || string(info.Keys[0]) != "the key" {
			t.Fatalf("%s %+v %v", kind, info, err)
		}
	}
	// Something else that listens there, or nothing at all.
	other, _ := net.Listen("tcp", "127.0.0.1:0")
	defer other.Close()
	go func() {
		for {
			c, err := other.Accept()
			if err != nil {
				return
			}
			io.WriteString(c, strings.Repeat("HTTP/1.1 400 Bad Request\r\n", 100))
			c.Close()
		}
	}()
	start := time.Now()

	for _, address := range []string{other.Addr().String(), "127.0.0.1:1"} {
		if info, err := NewShell(address, "").Info(context.Background()); err != nil || len(info.Keys) != 0 || time.Since(start) > 5*time.Second {
			t.Errorf("%+v %v", info, err)
		}
	}
}
