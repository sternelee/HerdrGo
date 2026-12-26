package hc

import (
	"bufio"
	"encoding/json"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// startPipeCore answers hello and terminal.list on a net.Pipe, the way a
// phone link's WebSocket carries a core's bytes.
func startPipeCore(t *testing.T, closed *atomic.Bool) func() (Link, error) {
	t.Helper()
	return func() (Link, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			r := bufio.NewReader(server)
			w := bufio.NewWriter(server)
			for {
				line, err := r.ReadBytes('\n')
				if err != nil {
					closed.Store(true)
					return
				}
				var msg struct {
					ID     int64           `json:"id"`
					Method string          `json:"method"`
					Params json.RawMessage `json:"params"`
				}
				if json.Unmarshal(trimSpace(line), &msg) != nil {
					continue
				}
				var result any
				switch msg.Method {
				case "hello":
					result = map[string]any{"framed": false, "generation": 1}
				case "events.subscribe":
					result = map[string]any{}
				case "terminal.list":
					result = map[string]any{"terminals": []any{map[string]any{"address": "t9", "name": "claude", "state": "live"}}}
				default:
					result = map[string]any{}
				}
				if msg.ID != 0 {
					json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
					w.Flush()
				}
			}
		}()
		return client, nil
	}
}

// StartOpener dials through any opener (the phone's relay link) and runs
// the same hello / list flow as a local socket.
func TestStartOpener(t *testing.T) {
	var closed atomic.Bool
	open := startPipeCore(t, &closed)
	ready := make(chan struct{}, 1)
	gotList := make(chan string, 1)
	var c *Client
	c = NewClient(Handler{
		Result: func(method string, result json.RawMessage, errText string) {
			if method == "terminal.list" {
				gotList <- string(result)
			}
		},
		StateChanged: func(s State, why string) {
			if s == StateReady {
				ready <- struct{}{}
				c.Call("terminal.list", map[string]any{"all": true})
			}
		},
	})
	if err := c.StartOpener(open); err != nil {
		t.Fatalf("StartOpener: %v", err)
	}
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("never became ready through the opener")
	}
	select {
	case list := <-gotList:
		if !strings.Contains(list, "t9") {
			t.Fatalf("terminal.list = %s", list)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("terminal.list reply never came")
	}
	c.Stop()
}

// A link that drops without Stop reports Closed, so the store can
// reconnect a phone link.
func TestClosedOnLinkDrop(t *testing.T) {
	var closed atomic.Bool
	open := startPipeCore(t, &closed)
	// Wrap the calls link so the test can close it from the outside.
	drop := make(chan struct{})
	var callsLink Link
	wrapped := func() (Link, error) {
		l, err := open()
		if err != nil {
			return nil, err
		}
		if callsLink == nil {
			callsLink = l
			go func() {
				<-drop
				l.Close()
			}()
		}
		return l, nil
	}
	got := make(chan string, 1)
	c := NewClient(Handler{
		StateChanged: func(s State, why string) {},
		Closed: func(why string) {
			select {
			case got <- why:
			default:
			}
		},
	})
	if err := c.StartOpener(wrapped); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	time.Sleep(100 * time.Millisecond)
	close(drop)
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("Closed was not called when the link dropped")
	}
}

// A deliberate Stop does not report Closed.
func TestNoClosedOnStop(t *testing.T) {
	var closed atomic.Bool
	open := startPipeCore(t, &closed)
	called := make(chan struct{}, 1)
	c := NewClient(Handler{
		Closed: func(why string) {
			select {
			case called <- struct{}{}:
			default:
			}
		},
	})
	if err := c.StartOpener(open); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	c.Stop()
	select {
	case <-called:
		t.Fatal("Stop reported Closed")
	case <-time.After(150 * time.Millisecond):
	}
}

// LocalOpener is nil without a socket or hc executable.
func TestLocalOpenerNil(t *testing.T) {
	if LocalOpener("", "") != nil {
		t.Fatal("LocalOpener(\"\", \"\") should be nil")
	}
}
