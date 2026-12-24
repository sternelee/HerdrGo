package relay

// The desktop's own endpoint on the Wi-Fi: the same /c/<code>/nano bridge
// the relay serves, plus GET /pair. A phone on the Wi-Fi uses this and
// never touches Cloudflare.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// LAN serves the bridge and the pairing page on the local network.
type LAN struct {
	Code string
	// Dial opens the core connection a socket bridges to.
	Dial func() (net.Conn, error)

	mu   sync.Mutex
	srv  *http.Server
	addr string
}

// Addr is the address the server actually bound, after Start.
func (l *LAN) Addr() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.addr
}

// Start listens on addr and serves until Stop.
func (l *LAN) Start(addr string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		fmt.Fprint(w, `{"ok":true,"edition":"herdrgo"}`)
	})
	mux.HandleFunc("/pair", func(w http.ResponseWriter, r *http.Request) {
		payload := fmt.Sprintf("herdrgo://pair?code=%s&lan=ws://%s/c/%s/nano", l.Code, hostOf(r), l.Code)
		page := strings.Replace(PairPage, "PAYLOAD", fmt.Sprintf("%q", payload), 1)
		w.Header().Set("content-type", "text/html; charset=utf-8")
		fmt.Fprint(w, page)
	})
	mux.HandleFunc("/c/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/nano") {
			http.NotFound(w, r)
			return
		}
		if _, _, err := net.SplitHostPort(r.Host); err == nil {
			// the code is in the path, checked below
		}
		if !strings.Contains(r.URL.Path, l.Code+"/nano") {
			http.NotFound(w, r)
			return
		}
		l.bridge(w, r)
	})
	l.mu.Lock()
	l.srv = &http.Server{Addr: addr, Handler: mux}
	srv := l.srv
	l.mu.Unlock()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.addr = ln.Addr().String()
	l.mu.Unlock()
	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

func hostOf(r *http.Request) string {
	host := r.Host
	if i := strings.LastIndex(host, ":"); i > 0 && !strings.Contains(host[i:], "]") {
		host = host[:i]
	}
	return host
}

// Stop shuts the server down.
func (l *LAN) Stop() {
	l.mu.Lock()
	srv := l.srv
	l.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

// bridge upgrades a phone's WebSocket and pipes it to the core.
func (l *LAN) bridge(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close(websocket.StatusNormalClosure, "bye")
	coreConn, err := l.Dial()
	if err != nil {
		ws.Close(websocket.StatusInternalError, "no local core")
		return
	}
	defer coreConn.Close()

	ctx := r.Context()
	// The phone's bytes to the core.
	go func() {
		defer coreConn.Close()
		for {
			typ, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageText || typ == websocket.MessageBinary {
				if _, err := coreConn.Write(data); err != nil {
					return
				}
			}
		}
	}()
	// The core's bytes to the phone, as text when the lines are JSON.
	buf := make([]byte, 32*1024)
	for {
		n, err := coreConn.Read(buf)
		if n > 0 {
			typ := websocket.MessageBinary
			if isJSONLine(buf[:n]) {
				typ = websocket.MessageText
			}
			cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if err := ws.Write(cctx, typ, buf[:n]); err != nil {
				cancel()
				return
			}
			cancel()
		}
		if err != nil {
			return
		}
	}
}

// isJSONLine guesses whether the chunk is a JSON-RPC line, so the phone
// sees text frames for the lines and binary for the screen's bytes.
func isJSONLine(b []byte) bool {
	for _, c := range b {
		switch c {
		case '{':
			return true
		case ' ', '\n', '\r', '\t':
		default:
			return false
		}
	}
	return false
}
