package relay

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// A fake core on a pipe: echoes JSON lines back, counts raw bytes.
type fakeCore struct {
	got chan []byte
}

func startFakeCore(t *testing.T) (*fakeCore, func() (net.Conn, error)) {
	client, server := net.Pipe()
	fc := &fakeCore{got: make(chan []byte, 16)}
	go func() {
		defer server.Close()
		buf := make([]byte, 4096)
		for {
			n, err := server.Read(buf)
			if n > 0 {
				select {
				case fc.got <- buf[:n]:
				default:
				}
				server.Write(append([]byte(`{"jsonrpc":"2.0","result":"pong"}`), '\n'))
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { client.Close() })
	return fc, func() (net.Conn, error) { return client, nil }
}

func TestPairing(t *testing.T) {
	code := NewCode()
	if len(code) != 43 {
		t.Fatalf("code %q is %d long, want 43", code, len(code))
	}
	p := Pairing{Code: code, Relay: "wss://herdr.leeapp.dev/"}
	if got := Link(p); got != "wss://herdr.leeapp.dev/c/"+code+"/nano" {
		t.Fatalf("link %q", got)
	}
	if TokenHash(code) == TokenHash("other") || len(TokenHash(code)) != 64 {
		t.Fatal("the hash is not a sha256 hex")
	}
}

func TestLANBridge(t *testing.T) {
	fc, dial := startFakeCore(t)
	l := &LAN{Code: NewCode(), Dial: dial}
	if err := l.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer l.Stop()
	wsURL := "ws://" + l.Addr() + "/c/" + l.Code + "/nano"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close(websocket.StatusNormalClosure, "bye")
	ws.Write(ctx, websocket.MessageText, []byte(`{"jsonrpc":"2.0","method":"terminal.list"}`))
	select {
	case got := <-fc.got:
		var m map[string]any
		if json.Unmarshal(got, &m) != nil || m["method"] != "terminal.list" {
			t.Fatalf("core got %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the core never received the line")
	}
	_, data, err := ws.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != `{"jsonrpc":"2.0","result":"pong"}` {
		t.Fatalf("phone got %s", data)
	}
}

// fakeRelay is a WebSocket server speaking the relay's agent side: it
// answers the register, sends wopen and relays bytes.
type fakeRelay struct {
	agent  *websocket.Conn
	got    chan string
	frames chan string
}

func startFakeRelay(t *testing.T) (*fakeRelay, string) {
	fr := &fakeRelay{got: make(chan string, 16), frames: make(chan string, 32)}
	mux := http.NewServeMux()
	mux.HandleFunc("/agent", func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "bye")
		ctx := r.Context()
		fr.agent = ws
		for {
			typ, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageText {
				var m map[string]any
				if json.Unmarshal(data, &m) == nil && m["t"] == "register" {
					reply, _ := json.Marshal(map[string]any{"t": "registered", "proto": 3, "window": 1024 * 1024})
					ws.Write(ctx, websocket.MessageText, reply)
					// Open a bridge straight away.
					wopen, _ := json.Marshal(map[string]any{"t": "wopen", "id": "w1", "path": "/c/x/nano"})
					ws.Write(ctx, websocket.MessageText, wopen)
					continue
				}
				select {
				case fr.frames <- string(data):
				default:
				}
			}
			if typ == websocket.MessageBinary && len(data) > 2 {
				idLen := int(data[1])
				payload := data[2+idLen:]
				if data[0] == kindWBIN {
					select {
					case fr.frames <- "bin:" + string(payload):
					default:
					}
					// What the core wrote back: turn it around to the agent.
					out := []byte{kindWBIN, byte(len("w1"))}
					out = append(out, "w1"...)
					out = append(out, payload...)
					ws.Write(ctx, websocket.MessageBinary, out)
				}
			}
		}
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return fr, "ws" + ts.URL[len("http"):]
}

func TestAgentBridge(t *testing.T) {
	fc, dial := startFakeCore(t)
	fr, relayURL := startFakeRelay(t)

	a := &Agent{Pairing: Pairing{Code: NewCode(), Relay: relayURL}, TestDial: dial}
	done := make(chan struct{})
	go func() { a.Run(context.Background()); close(done) }()
	defer a.Stop()

	// The agent dials, registers, and answers wopened on w1; the relay
	// handler's frames channel carries what it sent.
	var opened bool
	for !opened {
		select {
		case frame := <-fr.frames:
			var m map[string]any
			if json.Unmarshal([]byte(frame), &m) == nil && m["t"] == "wopened" {
				opened = true
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no wopened")
		}
	}
	// Client bytes ride as binary WBIN; the core gets them.
	wbin := []byte{kindWBIN, 2, 'w', '1'}
	wbin = append(wbin, []byte("hello core\n")...)
	writeCtx, writeCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer writeCancel()
	fr.agent.Write(writeCtx, websocket.MessageBinary, wbin)
	select {
	case got := <-fc.got:
		if string(got) != "hello core\n" {
			t.Fatalf("core got %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the core never received the bytes")
	}
	// The core's JSON reply comes back to the relay as binary WBIN.
	select {
	case frame := <-fr.frames:
		if !strings.HasPrefix(frame, "bin:") {
			t.Fatalf("relay got %q", frame)
		}
		var m map[string]any
		payload := strings.TrimPrefix(frame, "bin:")
		if json.Unmarshal([]byte(payload), &m) != nil || m["result"] != "pong" {
			t.Fatalf("relay got %s", payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the core's reply never reached the relay")
	}
}
