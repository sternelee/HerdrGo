package hc

// The live test dials this machine's real herdr-core. It runs only when
// HERDR_LIVE=1 and the core's socket is there.

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestLiveCore(t *testing.T) {
	if os.Getenv("HERDR_LIVE") != "1" {
		t.Skip("HERDR_LIVE=1 activates the real herdr-core test")
	}
	sock := SocketPath()
	if sock == "" {
		t.Skip("no herdr-core socket on this machine")
	}
	t.Logf("socket: %s", sock)

	// Calls: hello then terminal.list decodes the real records.
	got := make(chan []Terminal, 1)
	var address string
	var c *Client
	c = NewClient(Handler{
		Result: func(method string, result json.RawMessage, errText string) {
			if method != "terminal.list" {
				return
			}
			if errText != "" {
				t.Errorf("terminal.list: %s", errText)
				return
			}
			var reply struct {
				Terminals []Terminal `json:"terminals"`
			}
			if err := json.Unmarshal(result, &reply); err != nil {
				t.Errorf("parsing terminal.list: %v; %s", err, result)
				return
			}
			got <- reply.Terminals
		},
		StateChanged: func(s State, why string) {
			if s == StateReady {
				c.Call("terminal.list", map[string]any{"all": true})
			}
		},
	})
	if err := c.Start(sock, ""); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	select {
	case terms := <-got:
		if len(terms) == 0 {
			t.Skip("the core has no live terminals to attach")
		}
		t.Logf("%d terminals; first %s name=%q workspace=%q state=%s cols=%d rows=%d",
			len(terms), terms[0].Address, terms[0].DisplayName(), terms[0].Workspace(),
			terms[0].State, terms[0].Cols, terms[0].Rows)
		address = terms[0].Address
	case <-time.After(5 * time.Second):
		t.Fatal("no terminal.list reply")
	}

	// Attach: framed hello then terminal.attach paints the screen bytes.
	channel := make(chan uint32, 1)
	data := make(chan int, 16)
	var stream *Stream
	var err error
	stream, err = DialStream(sock, "", StreamHandler{
		OnFramed:  func() { stream.Attach(2, address, 100, 30) },
		OnChannel: func(ch uint32, term Terminal) { channel <- ch },
		OnData:    func(_ uint32, b []byte) { data <- len(b) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.Hello()
	var ch uint32
	select {
	case ch = <-channel:
		t.Logf("attached %s on channel %d", address, ch)
	case <-time.After(5 * time.Second):
		t.Fatal("no attach channel")
	}
	stream.Focus(ch, true)
	total := 0
	deadline := time.After(3 * time.Second)
	for total == 0 {
		select {
		case n := <-data:
			total += n
		case <-deadline:
			t.Fatal("no screen bytes after attach")
		}
	}
	t.Logf("first paint: %d bytes", total)
	stream.Focus(ch, false)
}
