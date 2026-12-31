package main

import (
	"bufio"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// A WebSocket (RFC 6455), for what has to go both ways without waiting: the proxies in front of a server let it through. Only the part that is needed
// here: messages of bytes.
type socket struct {
	conn net.Conn
	in   *bufio.Reader
	mu   sync.Mutex // of what is written
}

const (
	socketWhole  = 0x80
	socketMore   = 0
	socketBytes  = 2
	socketClose  = 8
	socketPing   = 9
	socketPong   = 10
	mostInSocket = 16 << 20
)

// upgrade turns a request into a WebSocket. What came before it has been checked.
func upgrade(w http.ResponseWriter, r *http.Request) (*socket, error) {
	key := r.Header.Get("Sec-WebSocket-Key")

	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || r.Header.Get("Sec-WebSocket-Version") != "13" || key == "" {
		http.Error(w, "a WebSocket is expected here", http.StatusUpgradeRequired)

		return nil, errors.New("not a WebSocket")
	}
	conn, both, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) // as the standard wants it: this protects nothing
	_, err = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+
		base64.StdEncoding.EncodeToString(sum[:])+"\r\n\r\n")
	if err != nil {
		conn.Close()

		return nil, err
	}

	return &socket{conn: conn, in: both.Reader}, nil
}

func (s *socket) write(kind byte, message []byte) error {
	head := []byte{socketWhole | kind}

	switch size := len(message); {
	case size < 126:
		head = append(head, byte(size))
	case size < 1<<16:
		head = binary.BigEndian.AppendUint16(append(head, 126), uint16(size))
	default:
		head = binary.BigEndian.AppendUint64(append(head, 127), uint64(size))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conn.SetWriteDeadline(time.Now().Add(20 * time.Second))
	_, err := s.conn.Write(append(head, message...))

	return err
}

// read gives the next message, whole. It answers by itself to what only keeps the connection.
func (s *socket) read() (message []byte, err error) {
	for begun := false; ; {
		s.conn.SetReadDeadline(time.Now().Add(time.Minute)) // the phone says something every twenty seconds
		head := make([]byte, 2)

		if _, err := io.ReadFull(s.in, head); err != nil {
			return nil, err
		}
		kind, size := head[0]&15, uint64(head[1]&127)

		if size >= 126 {
			long := make([]byte, 2)

			if size == 127 {
				long = make([]byte, 8)
			}
			if _, err := io.ReadFull(s.in, long); err != nil {
				return nil, err
			}

			if size = uint64(binary.BigEndian.Uint16(long)); len(long) == 8 {
				size = binary.BigEndian.Uint64(long)
			}
		}

		if size > mostInSocket || uint64(len(message))+size > mostInSocket || head[1]&128 == 0 || head[0]&0x70 != 0 {
			return nil, errors.New("not as a WebSocket should be")
		}
		part := make([]byte, 4+size)

		if _, err := io.ReadFull(s.in, part); err != nil {
			return nil, err
		}

		for i := range part[4:] {
			part[4+i] ^= part[i&3]
		}

		switch {
		case kind == socketPing:
			if err := s.write(socketPong, part[4:]); err != nil {
				return nil, err
			}
		case kind == socketPong:
		case kind == socketClose:
			s.write(socketClose, nil)

			return nil, io.EOF
		case kind == socketBytes && !begun, kind == socketMore && begun:
			begun = true

			if message = append(message, part[4:]...); head[0]&socketWhole != 0 {
				return message, nil
			}
		default:
			return nil, errors.New("not as a WebSocket should be")
		}
	}
}

// sealed is one direction of such a connection. Each message has the next number, which is not sent: one that is lost, repeated or moved does not open.
type sealed struct {
	aead cipher.AEAD
	next uint64
}

// oneWay makes the key of a direction from that of the phone and from the number of the request, which is never the same twice.
func oneWay(key []byte, id, direction string) *sealed {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("portolan stream 1|" + id + "|" + direction))

	return &sealed{aead: gcm(mac.Sum(nil))}
}

func (s *sealed) nonce() []byte {
	s.next++

	return binary.BigEndian.AppendUint64(make([]byte, 4, 12), s.next)
}

func (s *sealed) seal(message []byte) []byte { return s.aead.Seal(nil, s.nonce(), message, nil) }

func (s *sealed) open(message []byte) ([]byte, error) {
	return s.aead.Open(nil, s.nonce(), message, nil)
}
