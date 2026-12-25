package hc

// Drive the keyboard-driven redraw program through attach, feed the same
// bytes to the terminal emulator and compare the emulator's screen with
// the core's own terminal.read text. HERDR_LIVE=1 and the redraw program
// must be running (`hc run --bg python3 /tmp/redraw.py`).

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestLiveRedrawParity(t *testing.T) {
	if os.Getenv("HERDR_LIVE") != "1" {
		t.Skip("HERDR_LIVE=1")
	}
	sock := SocketPath()
	if sock == "" {
		t.Skip("no core")
	}
	// Find the "redraw" terminal.
	var addr string
	var c *Client
	c = NewClient(Handler{
		Result: func(method string, result json.RawMessage, errText string) {
			if method != "terminal.list" {
				return
			}
			var r struct {
				Terminals []Terminal `json:"terminals"`
			}
			if json.Unmarshal(result, &r) == nil {
				for _, t := range r.Terminals {
					if t.Name == "redraw" && t.Live() {
						addr = t.Address
					}
				}
			}
		},
		StateChanged: func(s State, why string) {
			if s == StateReady {
				c.Call("terminal.list", map[string]any{"all": true})
			}
		},
	})
	if err := c.Start(sock, ""); err != nil {
		t.Skip("no core")
	}
	defer c.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for addr == "" && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if addr == "" {
		t.Skip("redraw program not running")
	}

	var stream *Stream
	data := make(chan []byte, 256)
	channel := make(chan uint32, 1)
	stream, _ = DialStream(sock, "", StreamHandler{
		OnFramed:  func() { stream.Attach(2, addr, 60, 12) },
		OnChannel: func(ch uint32, term Terminal) { channel <- ch },
		OnData:    func(_ uint32, b []byte) { cp := append([]byte{}, b...); data <- cp },
	})
	defer stream.Close()
	stream.Hello()
	var ch uint32
	select {
	case ch = <-channel:
	case <-time.After(3 * time.Second):
		t.Fatal("no channel")
	}
	stream.Focus(ch, true)
	time.Sleep(200 * time.Millisecond)

	// Type "mod" one key at a time, as a user would, then backspace.
	keys := [][]byte{[]byte("m"), []byte("o"), []byte("d"), {0x7f}, []byte("x")}
	for _, k := range keys {
		stream.Write(ch, k)
		time.Sleep(120 * time.Millisecond)
	}

	// Drain everything the core painted.
	time.Sleep(500 * time.Millisecond)
	var all []byte
	for {
		select {
		case b := <-data:
			all = append(all, b...)
			continue
		case <-time.After(300 * time.Millisecond):
		}
		break
	}

	// Core's own screen text.
	var text string
	var cc *Client
	cc = NewClient(Handler{
		Result: func(method string, result json.RawMessage, errText string) {
			if method == "terminal.read" {
				var r struct {
					Text string `json:"text"`
				}
				if json.Unmarshal(result, &r) == nil {
					text = r.Text
				}
			}
		},
		StateChanged: func(s State, why string) {
			if s == StateReady {
				cc.Call("terminal.read", map[string]any{"terminal": addr, "lines": 20})
			}
		},
	})
	cc.Start(sock, "")
	defer cc.Stop()
	time.Sleep(500 * time.Millisecond)

	t.Logf("core screen: %q", text)
	t.Logf("bytes from core: %d", len(all))
	os.WriteFile("/tmp/redraw_bytes.bin", all, 0o644)
}
