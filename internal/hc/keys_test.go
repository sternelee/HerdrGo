package hc

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"
)

func TestStreamKeysFrameAndReplies(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	channels := make(chan uint32, 4)
	jsons := make(chan []byte, 8)
	s := NewStream(client, StreamHandler{
		OnJSON: func(line []byte) { jsons <- append([]byte(nil), line...) },
		OnChannel: func(channel uint32, _ Terminal) {
			channels <- channel
		},
	})
	defer s.Close()

	// hello reply frames the connection.
	if _, err := server.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"framed":true}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		framed := s.framed
		s.mu.Unlock()
		if framed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stream never framed")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// net.Pipe is unbuffered, so send while the core side reads the frame.
	keysDone := make(chan struct{})
	go func() {
		s.Keys("t1", []string{"up", "ctrl+c"})
		close(keysDone)
	}()

	// The core sees a DATA frame on channel 0 carrying terminal.keys.
	var head [9]byte
	if _, err := io.ReadFull(server, head[:]); err != nil {
		t.Fatal(err)
	}
	ch := binary.LittleEndian.Uint32(head[0:4])
	kind := head[4]
	n := binary.LittleEndian.Uint32(head[5:9])
	payload := make([]byte, n)
	if _, err := io.ReadFull(server, payload); err != nil {
		t.Fatal(err)
	}
	if ch != 0 || kind != KindData {
		t.Fatalf("frame channel=%d kind=%d, want channel 0 DATA", ch, kind)
	}
	var call struct {
		Method string `json:"method"`
		Params struct {
			Terminal string   `json:"terminal"`
			Keys     []string `json:"keys"`
		} `json:"params"`
	}
	if err := json.Unmarshal(payload, &call); err != nil {
		t.Fatalf("payload %s: %v", payload, err)
	}
	if call.Method != "terminal.keys" || call.Params.Terminal != "t1" ||
		len(call.Params.Keys) != 2 || call.Params.Keys[0] != "up" || call.Params.Keys[1] != "ctrl+c" {
		t.Fatalf("call %s", payload)
	}
	<-keysDone

	// A terminal.keys reply on channel 0 has no channel field and must not
	// be taken for an attach reply; an attach reply still opens its channel.
	writeFrame(server, 0, KindData, []byte(`{"jsonrpc":"2.0","id":1001,"result":{"status":null,"turn":0}}`))
	writeFrame(server, 0, KindData, []byte(`{"jsonrpc":"2.0","id":2,"result":{"channel":7,"terminal":{"address":"t1"}}}`))

	select {
	case got := <-channels:
		if got != 7 {
			t.Fatalf("OnChannel got channel %d, want 7", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("attach reply never opened its channel")
	}
	select {
	case got := <-channels:
		t.Fatalf("unexpected extra OnChannel(%d)", got)
	case <-time.After(100 * time.Millisecond):
	}
}
