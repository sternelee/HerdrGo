package main

// A phone's whole path: the app dials HERDR_LINK (here a local WebSocket
// server standing in for the relay and the desktop's core), lists the
// desktop's terminals, attaches one's screen, and sends typing back. The
// server speaks herdr-core's protocol over the WebSocket, the way the
// desktop relay agent bridges its local core socket.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"sternelee/herdr-go/internal/herd"
	"sternelee/herdr-go/internal/relay"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type fakePhoneCore struct {
	code string

	mu      sync.Mutex
	typed   []byte
	attachN int
	lists   int
	conns   []*websocket.Conn
	// attachCols/Rows is the size the phone asked for when attaching.
	attachCols, attachRows int
	// keys are the key names terminal.keys was asked for, oldest first,
	// and sends the lines terminal.send typed: what the chat's choice
	// buttons answer a dialog with.
	keys  [][]string
	sends []string

	// resizes are the KindResize frames the phone sent (a follower sends
	// none).
	resizes [][2]int
	// events is the events connection's stream, to push notifications.
	events *wsStream
	// readText is what terminal.read answers, when set.
	readText string
}

// setReadText sets the screen terminal.read returns.
func (f *fakePhoneCore) setReadText(text string) {
	f.mu.Lock()
	f.readText = text
	f.mu.Unlock()
}

// dropAll closes every live link (a network drop or the desktop going
// away), so the phone has to reconnect on its own.
func (f *fakePhoneCore) dropAll() {
	f.mu.Lock()
	conns := f.conns
	f.conns = nil
	f.mu.Unlock()
	for _, c := range conns {
		_ = c.Close(websocket.StatusGoingAway, "drop")
	}
}

// screenTextNow reads an attached terminal's screen on the engine
// goroutine, where the emulator lives.
func screenTextNow(app *nsgotest.App, address string) string {
	ch := make(chan string, 1)
	app.Post(func() {
		if st := lastRootStore; st != nil {
			if t := st.GridTerminal(address); t != nil {
				ch <- t.Text()
				return
			}
		}
		ch <- ""
	})
	app.Settle()
	select {
	case s := <-ch:
		return s
	case <-time.After(time.Second):
		return ""
	}
}

// pushSize emits a core "size" event: the desktop resized the terminal.
func (f *fakePhoneCore) pushSize(address string, cols, rows int) {
	f.mu.Lock()
	ev := f.events
	f.mu.Unlock()
	if ev == nil {
		return
	}
	ev.writeJSON(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{
		"type": "size", "terminal": address, "data": map[string]any{"cols": cols, "rows": rows},
	}})
}

func (f *fakePhoneCore) resizeFrames() [][2]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][2]int(nil), f.resizes...)
}

func (f *fakePhoneCore) attachedSize() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attachCols, f.attachRows
}

func (f *fakePhoneCore) attached() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attachN
}

func (f *fakePhoneCore) typedBytes() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.typed...)
}

func startFakePhoneCore(t *testing.T) (*fakePhoneCore, string) {
	t.Helper()
	f := &fakePhoneCore{code: relay.NewCode()}
	mux := http.NewServeMux()
	mux.HandleFunc("/c/"+f.code+"/nano", f.serve)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, "ws" + strings.TrimPrefix(srv.URL, "http") + "/c/" + f.code + "/nano"
}

func (f *fakePhoneCore) serve(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close(websocket.StatusNormalClosure, "bye")
	ws.SetReadLimit(64 << 20)
	f.mu.Lock()
	f.conns = append(f.conns, ws)
	f.mu.Unlock()
	st := &wsStream{ws: ws, ctx: r.Context()}
	line, err := st.readLine()
	if err != nil {
		return
	}
	var hello struct {
		ID     int64  `json:"id"`
		Method string `json:"method"`
		Params struct {
			Framed bool `json:"framed"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &hello) != nil || hello.Method != "hello" {
		return
	}
	if hello.Params.Framed {
		// The framed attach connection: one JSON line answer, then frames.
		reply, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": hello.ID,
			"result": map[string]any{"framed": true, "generation": 1}})
		if st.write(append(reply, '\n')) != nil {
			return
		}
		f.serveFramed(st)
		return
	}
	if hello.ID != 0 {
		st.writeJSON(map[string]any{"jsonrpc": "2.0", "id": hello.ID,
			"result": map[string]any{"framed": false, "generation": 1}})
	}
	f.servePlain(st)
}

func (f *fakePhoneCore) servePlain(st *wsStream) {
	for {
		line, err := st.readLine()
		if err != nil {
			return
		}
		var msg struct {
			ID     int64           `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(line, &msg) != nil || msg.Method == "" {
			continue
		}
		switch msg.Method {
		case "hello":
			if msg.ID != 0 {
				st.writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
			}
		case "events.subscribe":
			// The event stream carries the core's notifications.
			f.mu.Lock()
			f.events = st
			f.mu.Unlock()
			if msg.ID != 0 {
				st.writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
			}
		case "terminal.list":
			f.mu.Lock()
			f.lists++
			f.mu.Unlock()
			st.writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{
				"terminals": []any{map[string]any{
					"address": "d1", "name": "claude", "agent": "claude", "cwd": "/repo",
					"state": "live", "cols": 120, "rows": 40,
					"status": map[string]any{"state": "working", "msg": "writing"},
				}},
				"machines": []any{},
			}})
		case "machine.list":
			st.writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"machines": []any{}}})
		case "doc.get":
			st.writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID,
				"error": map[string]any{"code": -32000, "message": "no doc"}})
		case "terminal.keys":
			var p struct {
				Params struct {
					Keys []string `json:"keys"`
				} `json:"params"`
			}
			_ = json.Unmarshal(line, &p)
			f.mu.Lock()
			f.keys = append(f.keys, p.Params.Keys)
			f.mu.Unlock()
			if msg.ID != 0 {
				st.writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
			}
		case "terminal.send":
			var p struct {
				Params struct {
					Text string `json:"text"`
				} `json:"params"`
			}
			_ = json.Unmarshal(line, &p)
			f.mu.Lock()
			f.sends = append(f.sends, p.Params.Text)
			f.mu.Unlock()
			if msg.ID != 0 {
				st.writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
			}
		case "terminal.read":
			f.mu.Lock()
			text := f.readText
			f.mu.Unlock()
			if text == "" {
				text = "❯ hi\nworking"
			}
			st.writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID,
				"result": map[string]any{"text": text}})
		default:
			if msg.ID != 0 {
				st.writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
			}
		}
	}
}

func (f *fakePhoneCore) serveFramed(st *wsStream) {
	for {
		ch, kind, payload, err := st.readFrame()
		if err != nil {
			return
		}
		switch {
		case ch == 0 && kind == 0:
			var msg struct {
				ID     int64  `json:"id"`
				Method string `json:"method"`
				Params struct {
					Terminal string   `json:"terminal"`
					Cols     int      `json:"cols"`
					Rows     int      `json:"rows"`
					Keys     []string `json:"keys"`
				} `json:"params"`
			}
			if json.Unmarshal(payload, &msg) != nil {
				continue
			}
			if msg.Method == "terminal.keys" {
				// Named keys, as the chat's choice buttons send them.
				f.mu.Lock()
				f.keys = append(f.keys, msg.Params.Keys)
				f.mu.Unlock()
				st.writeFrame(0, 0, []byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{}}`, msg.ID)))
				continue
			}
			if msg.Method == "terminal.attach" {
				f.mu.Lock()
				f.attachN++
				f.attachCols, f.attachRows = msg.Params.Cols, msg.Params.Rows
				f.mu.Unlock()
				res, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{
					"channel": 1,
					"terminal": map[string]any{
						"address": msg.Params.Terminal, "state": "live",
						"cols": msg.Params.Cols, "rows": msg.Params.Rows,
					},
				}})
				st.writeFrame(0, 0, res)
				// The first paint: what the program shows.
				st.writeFrame(1, 0, []byte("\x1b[2J\x1b[Hphone screen ready\r\n$ "))
			}
		case kind == 3:
			// KindResize: cols, rows (u16 each).
			if len(payload) >= 4 {
				f.mu.Lock()
				f.resizes = append(f.resizes, [2]int{int(binary.LittleEndian.Uint16(payload[0:2])), int(binary.LittleEndian.Uint16(payload[2:4]))})
				f.mu.Unlock()
			}
		case ch == 1 && kind == 0:
			// Typed bytes reach the desktop; echo them so the screen shows.
			f.mu.Lock()
			f.typed = append(f.typed, payload...)
			f.mu.Unlock()
			st.writeFrame(1, 0, payload)
		}
	}
}

// wsStream reads a byte stream off WebSocket messages, one or many.
type wsStream struct {
	ws  *websocket.Conn
	ctx context.Context
	buf []byte
}

func (s *wsStream) readMore() error {
	_, data, err := s.ws.Read(s.ctx)
	if err != nil {
		return err
	}
	s.buf = append(s.buf, data...)
	return nil
}

func (s *wsStream) readN(n int) ([]byte, error) {
	for len(s.buf) < n {
		if err := s.readMore(); err != nil {
			return nil, err
		}
	}
	out := append([]byte(nil), s.buf[:n]...)
	s.buf = s.buf[n:]
	return out, nil
}

func (s *wsStream) readLine() ([]byte, error) {
	for {
		if i := bytes.IndexByte(s.buf, '\n'); i >= 0 {
			line := append([]byte(nil), s.buf[:i]...)
			s.buf = s.buf[i+1:]
			return line, nil
		}
		if err := s.readMore(); err != nil {
			return nil, err
		}
	}
}

func (s *wsStream) readFrame() (uint32, byte, []byte, error) {
	h, err := s.readN(9)
	if err != nil {
		return 0, 0, nil, err
	}
	ch := binary.LittleEndian.Uint32(h[0:4])
	kind := h[4]
	n := binary.LittleEndian.Uint32(h[5:9])
	var payload []byte
	if n > 0 {
		payload, err = s.readN(int(n))
		if err != nil {
			return 0, 0, nil, err
		}
	}
	return ch, kind, payload, nil
}

func (s *wsStream) write(b []byte) error {
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	return s.ws.Write(ctx, websocket.MessageBinary, b)
}

func (s *wsStream) writeJSON(v any) {
	b, _ := json.Marshal(v)
	_ = s.write(append(b, '\n'))
}

func (s *wsStream) writeFrame(ch uint32, kind byte, payload []byte) {
	h := make([]byte, 9)
	binary.LittleEndian.PutUint32(h[0:4], ch)
	h[4] = kind
	binary.LittleEndian.PutUint32(h[5:9], uint32(len(payload)))
	_ = s.write(h)
	if len(payload) > 0 {
		_ = s.write(payload)
	}
}

// A phone with a desktop link: the herd lists over the link, the terminal
// attaches through it, typing goes to the desktop and comes back, and
// Settings reports the connection.
func TestPhoneLinkEndToEnd(t *testing.T) {
	t.Setenv("HERDR_DEMO", "")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	f, link := startFakePhoneCore(t)
	t.Setenv("HERDR_LINK", link)

	app := nsgotest.Start(t, Root)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-d1") })
	app.Press("id:agent-d1")
	app.WaitUntil(5*time.Second, func() bool { return f.attached() > 0 })
	// The terminal emulator's screen holds what the desktop painted.
	app.WaitUntil(5*time.Second, func() bool {
		return strings.Contains(screenTextNow(app, "d1"), "phone screen ready")
	})

	// Typing goes through the link to the desktop (the fake echoes it into
	// the screen, which the emulator shows).
	app.Key("x")
	app.WaitUntil(5*time.Second, func() bool { return strings.Contains(string(f.typedBytes()), "x") })
	app.WaitUntil(5*time.Second, func() bool {
		return strings.Contains(screenTextNow(app, "d1"), "x")
	})

	// Settings shows the desktop link connected.
	app.Press("role:button Machines and agents")
	app.Settle()
	app.Press("id:settings-button")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:phone-link-status") })
	if got := app.Find("id:phone-link-status").Text; !strings.Contains(got, "Connected to desktop") {
		t.Fatalf("phone status = %q, want Connected to desktop", got)
	}
	if got := app.Find("id:phone-link").Text; got != link {
		t.Fatalf("phone link field = %q, want %q", got, link)
	}
	// Disconnecting clears the link; connecting again with the link
	// reconnects.
	app.Press("id:phone-disconnect")
	app.Settle()
	if got := app.Find("id:phone-link-status").Text; !strings.Contains(got, "No desktop link") && !strings.Contains(got, "Not connected") {
		t.Fatalf("after disconnect phone status = %q", got)
	}
	app.Press("id:phone-connect")
	app.WaitUntil(5*time.Second, func() bool {
		return strings.Contains(app.Find("id:phone-link-status").Text, "Connected to desktop")
	})
}

// A phone link pasted into the desktop Relay server field is taken as the
// desktop link instead of starting a relay agent at a nonsense address.
func TestPhoneLinkPastedInRelayField(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	app := nsgotest.Start(t, Root)
	app.Press("id:settings-button")
	app.Settle()
	app.Type("id:relay-url", "wss://herdr.leeapp.dev/c/"+relay.NewCode()+"/nano")
	app.Settle()
	// The phone field took it; the relay field is empty again.
	if got := app.Find("id:phone-link").Text; !strings.Contains(got, "/c/") {
		t.Fatalf("phone link field = %q, want the pasted link", got)
	}
	if got := app.Find("id:relay-url").Text; got != "" {
		t.Fatalf("relay url = %q, want empty after adopting the phone link", got)
	}
}

// A dropped link reconnects by itself: the herd comes back and the grid
// re-attaches over a fresh link.
func TestPhoneLinkReconnect(t *testing.T) {
	t.Setenv("HERDR_DEMO", "")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	f, link := startFakePhoneCore(t)
	t.Setenv("HERDR_LINK", link)

	app := nsgotest.Start(t, Root)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-d1") })
	app.Press("id:agent-d1")
	app.WaitUntil(5*time.Second, func() bool { return f.attached() > 0 })
	first := f.attached()

	f.dropAll()
	// The reconnect brings the grid back on a fresh attach.
	app.WaitUntil(8*time.Second, func() bool { return f.attached() > first })
	app.WaitUntil(8*time.Second, func() bool {
		return strings.Contains(screenTextNow(app, "d1"), "phone screen ready")
	})
	// And the Connection-lost banner goes away once it is back.
	app.WaitUntil(5*time.Second, func() bool { return !app.Exists("id:conn-banner") })
}

// A desktop link saved in settings.json is used on the next launch, even
// without HERDR_LINK.
func TestPhoneLinkPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_CONFIG_DIR", dir)
	t.Setenv("HERDR_PERSIST", "on")
	t.Setenv("HERDR_DEMO", "")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	f, link := startFakePhoneCore(t)
	t.Setenv("HERDR_LINK", link)

	app := nsgotest.Start(t, Root)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-d1") })
	// Wait for settings.json to carry the link.
	deadline := time.Now().Add(3 * time.Second)
	for {
		b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
		if err == nil && strings.Contains(string(b), link) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("phone_link not saved: %v %s", err, b)
		}
		app.Advance(100 * time.Millisecond)
		app.Settle()
	}

	// Restart without HERDR_LINK: the saved link connects, lists the
	// herd and attaches a terminal.
	t.Setenv("HERDR_LINK", "")
	before := f.attached()
	app2 := nsgotest.Start(t, Root)
	app2.WaitUntil(5*time.Second, func() bool { return app2.Exists("id:agent-d1") })
	app2.Press("id:agent-d1")
	app2.WaitUntil(5*time.Second, func() bool { return f.attached() > before })
}

// The phone flow a real user takes: the app opened in the demo (there is
// no local core on a phone), the link is pasted in Settings and Connect
// pressed; the real herd replaces the demo, and its terminals attach
// through the link instead of drawing the demo screen.
func TestPhoneLinkFromDemo(t *testing.T) {
	t.Setenv("HERDR_DEMO", "")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	t.Setenv("HERDR_LINK", "")
	noLocalCore(t)
	f, link := startFakePhoneCore(t)

	app := nsgotest.Start(t, Root)
	// The demo herd stands in, with the hint banner to connect a desktop.
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-t1") })
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:conn-banner") })
	// Open settings and connect with the link.
	app.Press("id:settings-button")
	app.Settle()
	app.Type("id:phone-link", link)
	app.Press("id:phone-connect")
	app.WaitUntil(5*time.Second, func() bool {
		return strings.Contains(app.Find("id:phone-link-status").Text, "Connected to desktop")
	})
	app.Key("escape")
	app.Settle()
	// The desktop's herd replaced the demo's.
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-d1") })
	if app.Exists("id:agent-t1") {
		t.Fatal("the demo terminal is still listed after connecting")
	}
	// Selecting it opens the grid and attaches through the link.
	app.Press("id:agent-d1")
	app.WaitUntil(5*time.Second, func() bool { return f.attached() > 0 })
	app.WaitUntil(5*time.Second, func() bool {
		return strings.Contains(screenTextNow(app, "d1"), "phone screen ready")
	})
}

// noLocalCore hides this machine's herdr-core and hc from the test, the
// way a phone has neither: the app has to start in the demo.
func noLocalCore(t *testing.T) {
	t.Helper()
	t.Setenv("HC_SOCKET", "")
	t.Setenv("HERDR_HC", "")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("PATH", t.TempDir())
}

// storeTerminalsNow reads the store's terminal list on the engine
// goroutine.
func storeTerminalsNow(app *nsgotest.App) []herd.Terminal {
	ch := make(chan []herd.Terminal, 1)
	app.Post(func() {
		if st := lastRootStore; st != nil {
			ch <- st.Terminals.Get()
			return
		}
		ch <- nil
	})
	app.Settle()
	select {
	case ts := <-ch:
		return ts
	case <-time.After(2 * time.Second):
		return nil
	}
}

// The real thing: HERDR_LIVE_LINK=wss://herdr.leeapp.dev/c/<code>/nano
// drives the app headless against the live relay and the desktop core.
func TestLivePhoneRelayUI(t *testing.T) {
	link := os.Getenv("HERDR_LIVE_LINK")
	if link == "" {
		t.Skip("HERDR_LIVE_LINK not set")
	}
	t.Setenv("HERDR_DEMO", "")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	t.Setenv("HERDR_LINK", link)

	app := nsgotest.Start(t, Root)
	var addr string
	app.WaitUntil(20*time.Second, func() bool {
		ts := storeTerminalsNow(app)
		for _, term := range ts {
			if term.Live() {
				addr = term.Address
				return true
			}
		}
		return false
	})
	t.Logf("live terminal over the relay: %s", addr)
	row := "id:agent-" + addr
	app.WaitUntil(5*time.Second, func() bool { return app.Exists(row) })
	app.Press(row)
	app.WaitUntil(20*time.Second, func() bool {
		return strings.TrimSpace(screenTextNow(app, addr)) != ""
	})
	t.Logf("screen: %.200q", screenTextNow(app, addr))
}

// On a phone the Settings dialog has Connect to a desktop but no desktop
// Relay section: a phone cannot host a core, so those controls only
// confuse (the Mobile connect link belongs to the desktop's Settings).
func TestMobileSettingsHideDesktopRelay(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	app := nsgotest.Start(t, Root, nsgotest.Environment(core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone}))
	app.Press("id:settings-button")
	app.Settle()
	if !app.Exists("id:phone-link") || !app.Exists("id:phone-connect") {
		t.Fatal("Connect to a desktop is missing on a phone")
	}
	for _, id := range []string{"relay-url", "relay-toggle", "relay-status"} {
		if app.Exists("id:" + id) {
			t.Fatalf("desktop relay control %s is shown on a phone", id)
		}
	}
}

// A desktop still has the Relay section beside Connect to a desktop.
func TestDesktopSettingsKeepRelay(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	app := nsgotest.Start(t, Root, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Press("id:settings-button")
	app.Settle()
	if !app.Exists("id:relay-url") || !app.Exists("id:relay-toggle") {
		t.Fatal("the desktop Relay section is missing on a desktop")
	}
	if !app.Exists("id:phone-link") {
		t.Fatal("Connect to a desktop is missing on a desktop")
	}
}

// A phone is a follower of the desktop's terminal size: it attaches at the
// core's current size, never sends Resize frames when its own layout or
// text size changes, and follows a size event the desktop's viewer causes.
func TestPhoneFollowerSize(t *testing.T) {
	t.Setenv("HERDR_DEMO", "")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	f, link := startFakePhoneCore(t)
	t.Setenv("HERDR_LINK", link)

	app := nsgotest.Start(t, Root)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-d1") })
	app.Press("id:agent-d1")
	app.WaitUntil(5*time.Second, func() bool { return f.attached() > 0 })
	// The attach carried the core's own size (120x40), so attaching did not
	// resize the program.
	if c, r := f.attachedSize(); c != 120 || r != 40 {
		t.Fatalf("attach asked for %dx%d, want the core's 120x40", c, r)
	}
	// Changing the terminal's text size re-fits the view but sends no
	// Resize: the desktop's width stays as it is.
	app.Press("role:button Machines and agents")
	app.Settle()
	app.Press("id:settings-button")
	app.Settle()
	app.Press("id:scale-up")
	app.Press("id:scale-up")
	app.Settle()
	app.Key("escape")
	app.Settle()
	if rs := f.resizeFrames(); len(rs) != 0 {
		t.Fatalf("the phone sent Resize frames: %v", rs)
	}
	// The desktop resizes the terminal: the core sends a size event, and
	// the phone's emulator follows it.
	f.pushSize("d1", 90, 30)
	app.WaitUntil(5*time.Second, func() bool {
		cols, rows := gridDimsNow(app, "d1")
		return cols == 90 && rows == 30
	})
	if rs := f.resizeFrames(); len(rs) != 0 {
		t.Fatalf("following a core size sent Resize frames: %v", rs)
	}
}

// gridDimsNow reads an attached terminal's grid size on the engine.
func gridDimsNow(app *nsgotest.App, address string) (int, int) {
	type dims struct{ c, r int }
	ch := make(chan dims, 1)
	app.Post(func() {
		if st := lastRootStore; st != nil {
			c, r := st.GridDims(address)
			ch <- dims{c, r}
			return
		}
		ch <- dims{}
	})
	app.Settle()
	select {
	case d := <-ch:
		return d.c, d.r
	case <-time.After(2 * time.Second):
		return 0, 0
	}
}

// A finger drag pans a follower's terminal over the core's grid: the grid
// view moves opposite the finger inside a clipped viewport, without
// touching the core's size.
func TestPhoneFollowerPan(t *testing.T) {
	t.Setenv("HERDR_DEMO", "")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	f, link := startFakePhoneCore(t)
	t.Setenv("HERDR_LINK", link)

	app := nsgotest.Start(t, Root)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-d1") })
	app.Press("id:agent-d1")
	app.WaitUntil(5*time.Second, func() bool { return f.attached() > 0 })
	// A tall desktop terminal (the core resized it): the grid is larger
	// than the phone in both directions, so a drag pans both ways.
	f.pushSize("d1", 120, 120)
	app.WaitUntil(5*time.Second, func() bool {
		c, r := gridDimsNow(app, "d1")
		return c == 120 && r == 120
	})
	app.Settle()
	before := app.FindMounted("id:grid-canvas").Frame
	// Drag left by 160 pt and up by 90 pt: the terminal scrolls right/down.
	app.DragAt("id:grid-pan", core.Point{X: 320, Y: 200}, core.Point{X: -80, Y: -45}, core.Point{X: -160, Y: -90})
	app.Settle()
	after := app.FindMounted("id:grid-canvas").Frame
	if after.Origin.X >= before.Origin.X || after.Origin.Y >= before.Origin.Y {
		t.Fatalf("grid did not pan: before %+v after %+v", before, after)
	}
	if rs := f.resizeFrames(); len(rs) != 0 {
		t.Fatalf("panning sent Resize frames: %v", rs)
	}
}

// A wide desktop window keeps the sidebar beside the workspace: the
// compact one-screen layout is for narrow windows and phones.
func TestDesktopKeepsWorkspaceLayout(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	app := nsgotest.Start(t, Root,
		nsgotest.Size(1200, 800),
		nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	if !app.Exists("id:tabs") {
		t.Fatal("the desktop shell is missing the workspace tab strip")
	}
	if !app.Exists("id:agent-t1") {
		t.Fatal("the desktop shell is missing the sidebar agents")
	}
	if app.Exists("id:sidebar-toggle") {
		t.Fatal("the desktop shell is showing the compact sidebar screen")
	}
	if !app.Exists("id:sidebar-slot") {
		t.Fatal("the desktop shell is missing its sidebar")
	}
}

// The layout follows the window width: wide windows show the sidebar
// beside the workspace; narrowing the window switches to one screen at a
// time at full width (the herd list first, then the workspace); widening
// it again restores the side-by-side layout.
func TestResponsiveLayoutByWidth(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	app := nsgotest.Start(t, Root,
		nsgotest.Size(1200, 800),
		nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()
	if !app.Exists("id:sidebar-slot") || !app.Exists("id:tabs") {
		t.Fatal("a 1200 wide window should show the sidebar beside the workspace")
	}

	// Narrow to a tablet-portrait width (< 240 + 720): one screen at a time.
	app.Resize(820, 1180)
	app.Settle()
	if app.Exists("id:sidebar-slot") || app.Exists("id:tabs") {
		t.Fatal("an 820 wide window should show the herd list screen alone")
	}
	if !app.Exists("id:agent-t1") {
		t.Fatal("the compact herd list screen is missing the agents")
	}
	app.Press("id:agent-t1")
	app.Settle()
	if !app.Exists("id:tabs") || !app.Exists("id:sidebar-toggle") {
		t.Fatal("picking an agent should open the workspace screen at full width")
	}
	if w := app.FindMounted("id:workspace-area").Frame.Size.Width; w != 820 {
		t.Fatalf("compact workspace is %v wide, want the window's full 820", w)
	}

	// Widen again: the sidebar and the workspace sit side by side.
	app.Resize(1200, 800)
	app.Settle()
	if !app.Exists("id:sidebar-slot") {
		t.Fatal("widening the window should restore the sidebar")
	}
	if w := app.FindMounted("id:workspace-area").Frame.Size.Width; w < minContentWidth {
		t.Fatalf("wide workspace is %v wide, want at least %v", w, minContentWidth)
	}
}

// A phone idiom is always the compact layout, whatever width it reports,
// and a tablet idiom follows the same width breakpoint as a desktop
// window: portrait is compact, landscape wide enough for both is wide.
func TestPhoneAndTabletLayout(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")

	phone := nsgotest.Start(t, Root,
		nsgotest.Size(390, 844),
		nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}))
	if phone.Exists("id:sidebar-slot") || !phone.Exists("id:agent-t1") {
		t.Fatal("a phone should open on the full-width herd list")
	}
	phone.Press("id:agent-t1")
	phone.Settle()
	if !phone.Exists("id:tabs") || !phone.Exists("id:sidebar-toggle") {
		t.Fatal("a phone should open the workspace screen at full width after picking an agent")
	}
	if w := phone.FindMounted("id:workspace-area").Frame.Size.Width; w != 390 {
		t.Fatalf("phone workspace is %v wide, want the window's full 390", w)
	}

	ipad := nsgotest.Start(t, Root,
		nsgotest.Size(820, 1180),
		nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomTablet}))
	if ipad.Exists("id:sidebar-slot") || !ipad.Exists("id:agent-t1") {
		t.Fatal("a portrait tablet should show the herd list screen alone")
	}
	ipad.Resize(1180, 820)
	ipad.Settle()
	if !ipad.Exists("id:sidebar-slot") || !ipad.Exists("id:tabs") {
		t.Fatal("a landscape tablet wide enough for both should show the sidebar beside the workspace")
	}
}

// The workspace keeps its minimum width in the wide layout: dragging the
// sidebar wider stops at the window's edge minus minContentWidth instead
// of squeezing the tabs and panes.
func TestWorkspaceMinWidthWhenSidebarExpands(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	app := nsgotest.Start(t, Root,
		nsgotest.Size(1200, 800),
		nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()
	if w := app.FindMounted("id:workspace-area").Frame.Size.Width; w < minContentWidth {
		t.Fatalf("workspace starts %v wide, want at least %v", w, minContentWidth)
	}
	// Drag the sidebar's edge far to the right: the sidebar gives way and
	// the workspace stops at its floor.
	app.DragAt("id:sidebar-resize", core.Point{X: 1, Y: 400}, core.Point{X: 900, Y: 0})
	app.Settle()
	if w := app.FindMounted("id:workspace-area").Frame.Size.Width; w < minContentWidth {
		t.Fatalf("workspace squeezed to %v after expanding the sidebar, want at least %v", w, minContentWidth)
	}
}
