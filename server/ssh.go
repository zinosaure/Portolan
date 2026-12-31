package main

import (
	"bufio"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

// The terminal of the phone speaks SSH with this machine itself: nothing of it passes through here. What the server adds is the
// answer to the question everyone skips, whether it is the right machine: it asks for the keys of the machine from next to it,
// and tells them to the phone in its envelopes.

// Shell is where the terminal goes.
type Shell struct {
	address string // host:port on the local network, empty when it is switched off

	mu   sync.Mutex
	keys [][]byte
	read time.Time
}

// NewShell takes "host:port" from the settings, "off", or nothing: the local address of this server then.
func NewShell(setting, local string) *Shell {
	switch {
	case setting == "off":
		return &Shell{}
	case setting == "":
		u, err := url.Parse(local)
		if err != nil || u.Hostname() == "" {
			return &Shell{}
		}

		return &Shell{address: net.JoinHostPort(u.Hostname(), "22")}
	case !strings.Contains(setting, ":"):
		return &Shell{address: net.JoinHostPort(setting, "22")}
	}

	return &Shell{address: setting}
}

type ShellInfo struct {
	Host string   `json:"host"`
	Port string   `json:"port"`
	Keys [][]byte `json:"keys"` // none when it does not answer
}

func (s *Shell) Info(ctx context.Context) (ShellInfo, error) {
	if s.address == "" {
		return ShellInfo{}, errors.New("the terminal is switched off on this server")
	}
	host, port, err := net.SplitHostPort(s.address)
	if err != nil {
		return ShellInfo{}, errors.New("invalid address")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if time.Since(s.read) > time.Minute {
		s.keys, s.read = [][]byte{}, time.Now()
		ctx, stop := context.WithTimeout(ctx, 6*time.Second)
		defer stop()

		for _, kind := range []string{"ssh-ed25519", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521", "rsa-sha2-512"} {
			if key, err := machineKey(ctx, s.address, kind); err == nil {
				s.keys = append(s.keys, key)
			} else if ctx.Err() != nil || errors.Is(err, errNobody) {
				break
			}
		}
	}

	return ShellInfo{host, port, s.keys}, nil
}

func field(text string) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(text))), text...)
}

func packet(payload []byte) []byte {
	padding := 8 - (5+len(payload))%8

	if padding < 4 {
		padding += 8
	}
	out := binary.BigEndian.AppendUint32(nil, uint32(1+len(payload)+padding))

	return append(append(append(out, byte(padding)), payload...), make([]byte, padding)...)
}

func readPacket(in io.Reader) ([]byte, error) {
	var head [5]byte

	if _, err := io.ReadFull(in, head[:]); err != nil {
		return nil, err
	}
	size, padding := int(binary.BigEndian.Uint32(head[:])), int(head[4])

	if size < 2+padding || size > 35000 {
		return nil, errNoKey
	}
	rest := make([]byte, size-1)

	if _, err := io.ReadFull(in, rest); err != nil {
		return nil, err
	}

	return rest[:size-1-padding], nil
}

// Why does not matter to anyone: the phone then asks the person.
var errNoKey, errNobody = io.ErrUnexpectedEOF, io.ErrClosedPipe

const (
	sshDisconnect, sshIgnore, sshDebug = 1, 2, 4
	sshOffers, sshShare, sshShared     = 20, 30, 31
)

// machineKey begins an exchange and leaves once the machine has shown its key, which it does before anything is encrypted. That
// it really holds this key is for the phone to check, when it connects.
func machineKey(ctx context.Context, address, kind string) ([]byte, error) {
	connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, errNobody
	}
	defer connection.Close()

	if deadline, ok := ctx.Deadline(); ok {
		connection.SetDeadline(deadline)
	}

	if _, err := io.WriteString(connection, "SSH-2.0-Portolan\r\n"); err != nil {
		return nil, err
	}
	in := bufio.NewReader(connection)

	for lines := 0; ; lines++ { // it may greet first
		line, err := in.ReadString('\n')
		if err != nil {
			return nil, err
		}

		if strings.HasPrefix(line, "SSH-2.0-") || strings.HasPrefix(line, "SSH-1.99-") {
			break
		}

		if lines > 50 || len(line) > 1000 {
			return nil, errNoKey
		}
	}
	offers := append([]byte{sshOffers}, make([]byte, 16)...)
	rand.Read(offers[1:])
	ciphers, sums := "aes128-ctr,aes256-ctr,aes128-gcm@openssh.com,aes256-gcm@openssh.com,chacha20-poly1305@openssh.com", "hmac-sha2-256,hmac-sha2-512"

	for _, one := range []string{"curve25519-sha256,curve25519-sha256@libssh.org", kind, ciphers, ciphers, sums, sums, "none", "none", "", ""} {
		offers = append(offers, field(one)...)
	}
	share, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}

	if _, err := connection.Write(packet(append(offers, 0, 0, 0, 0, 0))); err != nil {
		return nil, err
	}
	sent := false

	for range 20 {
		message, err := readPacket(in)
		if err != nil {
			return nil, err
		}

		if len(message) == 0 {
			return nil, errNoKey
		}

		switch message[0] {
		case sshOffers:
			if !sent {
				sent = true

				if _, err := connection.Write(packet(append([]byte{sshShare}, field(string(share.PublicKey().Bytes()))...))); err != nil {
					return nil, err
				}
			}
		case sshShared:
			if len(message) < 5 {
				return nil, errNoKey
			}
			size := int(binary.BigEndian.Uint32(message[1:]))

			if size <= 0 || size > len(message)-5 {
				return nil, errNoKey
			}

			return message[5 : 5+size], nil
		case sshIgnore, sshDebug:
		case sshDisconnect:
			return nil, errNoKey
		default:
			return nil, errNoKey
		}
	}

	return nil, errNoKey
}
