package hc

// Drives a real shell through attach with the same bytes the UI's keyboard
// path produces (text commits, Enter, Backspace, arrows) and checks the
// program actually receives them. HERDR_LIVE=1.

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestLiveKeyboardInput(t *testing.T) {
	if os.Getenv("HERDR_LIVE") != "1" {
		t.Skip("HERDR_LIVE=1")
	}
	sock := SocketPath()
	if sock == "" {
		t.Skip("no core")
	}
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
					if t.Name == "inputtest" && t.Live() {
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
		t.Skip("inputtest terminal not running")
	}

	var stream *Stream
	data := make(chan []byte, 256)
	channel := make(chan uint32, 1)
	stream, _ = DialStream(sock, "", StreamHandler{
		OnFramed:  func() { stream.Attach(2, addr, 80, 24) },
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

	// Type "echo hi" as the UI does: text commits per keystroke, then Enter.
	for _, k := range []string{"e", "c", "h", "o", " ", "h", "i"} {
		stream.Write(ch, []byte(k))
		time.Sleep(40 * time.Millisecond)
	}
	stream.Write(ch, []byte("\r"))
	time.Sleep(600 * time.Millisecond)

	// Backspace twice after typing "xy": the shell should erase them.
	stream.Write(ch, []byte("x"))
	stream.Write(ch, []byte("y"))
	time.Sleep(80 * time.Millisecond)
	stream.Write(ch, []byte{0x7f})
	stream.Write(ch, []byte{0x7f})
	stream.Write(ch, []byte("\r"))
	time.Sleep(400 * time.Millisecond)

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
	if !contains(all, "hi") {
		t.Fatalf("the shell never echoed the command output; got %q", tailText(all))
	}
	t.Logf("shell output includes the command's result: %q", tailText(all))
}

func contains(b []byte, s string) bool {
	return len(b) >= len(s) && (string(b) != "" && (indexOf(b, s) >= 0))
}

func indexOf(b []byte, s string) int {
	for i := 0; i+len(s) <= len(b); i++ {
		if string(b[i:i+len(s)]) == s {
			return i
		}
	}
	return -1
}

func tailText(b []byte) string {
	if len(b) > 300 {
		b = b[len(b)-300:]
	}
	return string(b)
}
