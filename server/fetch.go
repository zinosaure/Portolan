package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"os"
	"path"
	"strings"
	"syscall"
	"time"
)

const (
	tries      = 6 // in a row without receiving anything
	spaceEvery = 64 << 20
)

// permanent errors are shown as they are and never retried.
type permanent string

func (e permanent) Error() string { return string(e) }

var special = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), // 6to4 can wrap a private IPv4 address
}

var globalIPv6 = netip.MustParsePrefix("2000::/3")

// publicAddress refuses this machine, the LAN, the containers and the VPN.
func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || (ip.Is6() && !globalIPv6.Contains(ip)) {
		return false
	}

	for _, p := range special {
		if p.Contains(ip) {
			return false
		}
	}

	return true
}

// NewClient checks the address actually connected to, after DNS and on every redirect: checking the
// link instead would miss a public name that points inside.
func NewClient(allowed func(netip.Addr) bool) *http.Client {
	dialer := &net.Dialer{Timeout: 20 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		to, err := netip.ParseAddrPort(address)
		if err != nil || !allowed(to.Addr()) {
			return permanent("address on the internal network refused")
		}

		return nil
	}}

	return &http.Client{
		Transport: &http.Transport{
			DialContext:           dialer.DialContext,
			ForceAttemptHTTP2:     true,
			TLSHandshakeTimeout:   20 * time.Second,
			ResponseHeaderTimeout: time.Minute,
			IdleConnTimeout:       time.Minute,
		},
		// net/http already drops the cookies when a redirect leaves the site.
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return permanent("too many redirections")
			}

			if r.URL.Scheme != "https" && via[0].URL.Scheme == "https" {
				r.Header.Del("Cookie")
			}

			return nil
		},
	}
}

// fetch downloads until the file is complete, and returns the name it ended up with.
func (m *Manager) fetch(ctx context.Context, r *record) (string, error) {
	root, err := m.goal(r)
	if err != nil {
		return "", err
	}
	defer root.Close()

	if r.Sound { // a folder, for the video and then its sound
		if err := root.MkdirAll(r.part(), 0o755); err != nil {
			return "", explain(err)
		}
	}
	client := *m.out(ctx)
	client.Jar, _ = cookiejar.New(nil) // some sites hand out a cookie on the way to the file

	for failures := 0; ; {
		before := r.received.Load()
		err := m.attempt(ctx, &client, r, root)
		if err == nil && r.Sound {
			return m.soundOf(ctx, root, r)
		}
		if err == nil {
			return place(root, r.part(), root, r.Name)
		}
		var final permanent
		if errors.As(err, &final) {
			return "", final
		}

		if ctx.Err() != nil {
			return "", ctx.Err()
		}

		if r.received.Load() > before {
			failures = 0
		}

		if failures++; failures >= tries {
			return "", fmt.Errorf("connection lost: %w", err)
		}

		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(m.backoff << failures):
		}
	}
}

// file is what is being written, which the sound of a video needs a folder around.
func (r *record) file() string {
	if r.Sound {
		return path.Join(r.part(), "whole")
	}

	return r.part()
}

func (m *Manager) attempt(ctx context.Context, client *http.Client, r *record, root *os.Root) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	file, err := exactly(root, r.file(), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return permanent("this folder cannot be written to")
	}
	defer file.Close()
	offset, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	r.received.Store(offset)

	request, err := http.NewRequestWithContext(ctx, "GET", r.URL, nil)
	if err != nil {
		return permanent("invalid address")
	}

	for name, value := range r.Headers {
		request.Header.Set(name, value)
	}
	request.Header.Set("Accept-Encoding", "identity") // offsets only mean something uncompressed

	if offset > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))

		if r.Validator != "" {
			request.Header.Set("If-Range", r.Validator)
		}
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	size := int64(0)

	switch code := response.StatusCode; {
	case code == http.StatusPartialContent && offset > 0:
		var from, to int64

		if n, _ := fmt.Sscanf(response.Header.Get("Content-Range"), "bytes %d-%d/%d", &from, &to, &size); n < 2 || from != offset {
			return permanent("the site answered with the wrong part of the file")
		}

		if r.Size > 0 && size > 0 && size != r.Size {
			return restart(file, r) // another file since the last time
		}
	case code == http.StatusOK:
		if html(response.Header.Get("Content-Type")) && !html(r.Type) {
			return permanent("the site sent a page instead of the file: expired link, closed session or different IP address")
		}

		if response.Header.Get("Content-Encoding") != "" {
			return permanent("the site compresses this file, unsupported format")
		}
		if err := restart(file, r); !errors.Is(err, errRestarted) {
			return err
		}
		size = max(response.ContentLength, 0)
	case code == http.StatusRequestedRangeNotSatisfiable && offset > 0:
		if offset == r.Size {
			return nil // it was complete, only not renamed yet
		}

		return restart(file, r)
	case code == http.StatusTooManyRequests || code == http.StatusRequestTimeout || code >= 500:
		return fmt.Errorf("the site answers %s", response.Status)
	default:
		return permanent("the site refuses the file: " + response.Status)
	}

	m.mu.Lock()

	if size > 0 {
		r.Size = size
	}

	if disposition := response.Header.Get("Content-Disposition"); disposition != "" && !r.Named {
		r.Name = fileName("", disposition, r.URL)
	}

	if r.Validator = response.Header.Get("ETag"); r.Validator == "" || strings.HasPrefix(r.Validator, "W/") {
		r.Validator = response.Header.Get("Last-Modified")
	}
	m.save()
	m.mu.Unlock()

	return m.copy(cancel, file, response.Body, r)
}

var errRestarted = errors.New("the file has changed")

// restart empties the partial file, then asks for another attempt.
func restart(file *os.File, r *record) error {
	if err := file.Truncate(0); err != nil {
		return err
	}
	_, err := file.Seek(0, io.SeekStart)
	if err != nil {
		return err
	}
	r.received.Store(0)

	return errRestarted
}

func html(contentType string) bool {
	return strings.HasPrefix(strings.ToLower(contentType), "text/html")
}

func (m *Manager) copy(cancel context.CancelFunc, file *os.File, body io.Reader, r *record) error {
	silence := time.AfterFunc(m.stall, cancel)
	defer silence.Stop()
	buffer, disk := make([]byte, 256<<10), steadily(file, r.received.Load())
	sinceCheck, sampled, sample := int64(spaceEvery), time.Now(), int64(0)

	for {
		if sinceCheck >= spaceEvery {
			sinceCheck = 0

			if free := m.room(r); free == 0 || r.Size-r.received.Load() > int64(free) {
				return permanent("not enough space left on this disk")
			}
		}
		n, err := body.Read(buffer)
		silence.Reset(m.stall)

		if n > 0 {
			if _, err := disk.Write(buffer[:n]); err != nil {
				if errors.Is(err, syscall.ENOSPC) {
					return permanent("not enough space left on this disk")
				}

				return permanent("it cannot be written: " + path.Base(r.Name))
			}
			r.received.Add(int64(n))
			sinceCheck += int64(n)
			sample += int64(n)
		}

		if elapsed := time.Since(sampled); elapsed >= time.Second {
			r.measured(int64(float64(sample) / elapsed.Seconds()))
			sampled, sample = time.Now(), 0
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}

	if r.Size > 0 && r.received.Load() != r.Size {
		return io.ErrUnexpectedEOF
	}

	return file.Sync()
}
