package relay

// The phone's side of the relay: a WebSocket to /c/<code>/nano carries
// the raw bytes of the desktop herdr-core's socket, so the phone speaks
// the same protocol a local window does. Each of the three hc
// connections (calls, events, attach) opens its own WebSocket.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// PhoneLink normalizes a link a phone opens into the WebSocket URL the
// relay serves:
//
//	wss://herdr.leeapp.dev/c/<code>/nano      (the relay)
//	ws://192.168.1.5:8788/c/<code>/nano        (the desktop's LAN endpoint)
//	herdrgo://pair?code=<code>&relay=wss://…  (the pairing payload)
//
// http(s) is accepted and mapped to ws(s).
func PhoneLink(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("empty link")
	}
	if strings.HasPrefix(raw, "herdrgo://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", errors.New("invalid pairing link")
		}
		q := u.Query()
		code := q.Get("code")
		if code == "" {
			return "", errors.New("pairing link has no code")
		}
		if lan := q.Get("lan"); lan != "" && q.Get("relay") == "" {
			return PhoneLink(lan)
		}
		base := q.Get("relay")
		if base == "" {
			return "", errors.New("pairing link has no relay")
		}
		return PhoneLink(strings.TrimRight(base, "/") + "/c/" + code + "/nano")
	}
	switch {
	case strings.HasPrefix(raw, "https://"):
		raw = "wss://" + strings.TrimPrefix(raw, "https://")
	case strings.HasPrefix(raw, "http://"):
		raw = "ws://" + strings.TrimPrefix(raw, "http://")
	}
	if !strings.HasPrefix(raw, "wss://") && !strings.HasPrefix(raw, "ws://") {
		return "", errors.New("link must start with wss:// or ws://")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("invalid link")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "c" {
		return "", errors.New("link has no /c/<code>/ path")
	}
	code := parts[1]
	if !validCode(code) {
		return "", errors.New("link's code is not valid")
	}
	rest := "nano"
	if len(parts) >= 3 {
		rest = strings.Join(parts[2:], "/")
	}
	u.Path = "/c/" + code + "/" + rest
	u.RawPath = ""
	return u.String(), nil
}

// IsPhoneLink reports whether a URL is a phone link (its path is
// /c/<code>…): the relay's pair code rides in the path, unlike a relay
// server address.
func IsPhoneLink(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	return len(parts) >= 2 && parts[0] == "c" && validCode(parts[1])
}

func validCode(s string) bool {
	if len(s) < 16 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// PhoneConn is one link's connection: Read returns the desktop core's
// bytes and Write sends bytes to it. It satisfies hc.Link (Read, Write,
// Close).
type PhoneConn struct {
	ws     *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc

	mu     sync.Mutex
	buf    []byte
	closed bool
}

// DialPhone opens one WebSocket to a normalized phone link.
func DialPhone(parent context.Context, link string) (*PhoneConn, error) {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	dialCtx, dialCancel := context.WithTimeout(ctx, 15*time.Second)
	defer dialCancel()
	ws, resp, err := websocket.Dial(dialCtx, link, nil)
	if err != nil {
		cancel()
		if resp != nil {
			// The relay refuses with 502 when the desktop is offline and
			// 404 for an unknown code.
			switch resp.StatusCode {
			case 404:
				return nil, errors.New("unknown pairing link")
			case 502:
				return nil, errors.New("desktop is offline")
			}
			return nil, fmt.Errorf("link refused: %s", resp.Status)
		}
		return nil, err
	}
	// Attach bursts and first paints can be large.
	ws.SetReadLimit(64 << 20)
	return &PhoneConn{ws: ws, ctx: ctx, cancel: cancel}, nil
}

// Read hands over the core's next bytes, blocking until some arrive.
func (c *PhoneConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.mu.Lock()
	if len(c.buf) > 0 {
		n := copy(p, c.buf)
		c.buf = c.buf[n:]
		c.mu.Unlock()
		return n, nil
	}
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return 0, io.EOF
	}
	// Text and binary frames both carry core bytes (the LAN endpoint
	// sends JSON lines as text).
	_, data, err := c.ws.Read(c.ctx)
	if err != nil {
		return 0, io.EOF
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0, io.EOF
	}
	c.buf = append(c.buf[:0], data...)
	n := copy(p, c.buf)
	c.buf = c.buf[n:]
	c.mu.Unlock()
	return n, nil
}

// Write sends bytes to the desktop core as one binary frame.
func (c *PhoneConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return 0, io.ErrClosedPipe
	}
	ctx, cancel := context.WithTimeout(c.ctx, 15*time.Second)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageBinary, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Close ends the link's socket.
func (c *PhoneConn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.mu.Unlock()
	c.cancel()
	// CloseNow ends the socket without waiting for the relay's close
	// handshake: Close blocks seconds on a slow network and this runs on
	// the UI goroutine when a link drops or is stopped.
	_ = c.ws.CloseNow()
	return nil
}
