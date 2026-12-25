//go:build !windows

package herd

// The attachConn the terminal is given must ride the attach's stream: an
// adapter that dials for itself pays the core's first-read poll on every
// interaction, and opens a connection per interaction instead of one per
// attach.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"sternelee/herdr-go/internal/hc"
)

// raceCoreState is what the fake core saw: connections accepted (one per
// dial), first reads that found nothing (a poll waited out), and keys echoed.
type raceCoreState struct {
	mu      sync.Mutex
	accepts int
	misses  int
	keys    int
	first   string
}

func (s *raceCoreState) accepted() {
	s.mu.Lock()
	s.accepts++
	s.mu.Unlock()
}

func (s *raceCoreState) miss() {
	s.mu.Lock()
	s.misses++
	s.mu.Unlock()
}

func (s *raceCoreState) sawFirst(line []byte) {
	s.mu.Lock()
	if s.first == "" {
		s.first = strings.TrimSuffix(string(line), "\n")
	}
	s.mu.Unlock()
}

func (s *raceCoreState) key() {
	s.mu.Lock()
	s.keys++
	s.mu.Unlock()
}

func (s *raceCoreState) Accepts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepts
}

func (s *raceCoreState) Misses() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.misses
}

func (s *raceCoreState) FirstLine() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.first
}

// raceFakeCore listens like herdr-core: accept, then the poll loop's first
// read lands a poll later. Its first read is one non-blocking read, as
// herdr's poll_local_stream_read; nothing there means it sleeps a poll before
// looking again. The client's hello is written the moment it dials, so it is
// already on the wire when that first read runs.
func raceFakeCore(t *testing.T, poll time.Duration) (string, *raceCoreState) {
	t.Helper()
	// A short path: macOS caps a unix socket path at 104 bytes, and t.TempDir
	// can be longer than that.
	dir, err := os.MkdirTemp("/tmp", "herdr-race-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "h.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	state := &raceCoreState{}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			state.accepted()
			go raceServeCore(c, poll, state)
		}
	}()
	return sock, state
}

func raceServeCore(c net.Conn, poll time.Duration, state *raceCoreState) {
	defer c.Close()
	// Herdr's poll loop lands its first read a poll after the accept.
	time.Sleep(poll)
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return
	}
	rc, err := uc.SyscallConn()
	if err != nil {
		return
	}
	var line []byte
	b := make([]byte, 1)
	first := true
	for {
		// One read that never waits, as herdr's poll_local_stream_read.
		var n int
		var rerr error
		_ = rc.Read(func(fd uintptr) bool {
			n, rerr = syscall.Read(int(fd), b)
			return true
		})
		wasFirst := first
		first = false
		if n == 1 {
			line = append(line, b[0])
			if b[0] == '\n' {
				break
			}
			continue
		}
		if rerr == syscall.EAGAIN {
			if wasFirst {
				state.miss()
			}
			time.Sleep(poll)
			continue
		}
		return
	}
	state.sawFirst(line)

	var hello struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal([]byte(strings.TrimSuffix(string(line), "\n")), &hello)
	w := bufio.NewWriter(c)
	if _, err := w.WriteString(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"framed":true}}`, hello.ID) + "\n"); err != nil {
		return
	}
	if err := w.Flush(); err != nil {
		return
	}

	// Framed from here: the core streams, it no longer polls.
	r := bufio.NewReader(c)
	head := make([]byte, 9)
	for {
		if _, err := io.ReadFull(r, head); err != nil {
			return
		}
		ch := binary.LittleEndian.Uint32(head[0:4])
		kind := head[4]
		n := binary.LittleEndian.Uint32(head[5:9])
		payload := make([]byte, n)
		if _, err := io.ReadFull(r, payload); err != nil {
			return
		}
		switch {
		case kind != hc.KindData:
			// credit, resize, focus, close: nothing to answer.
		case ch == 0:
			if err := raceAttachReply(w, payload); err != nil {
				return
			}
		default:
			state.key()
			if err := raceWriteFrame(w, ch, hc.KindData, payload); err != nil {
				return
			}
		}
	}
}

func raceAttachReply(w *bufio.Writer, payload []byte) error {
	var msg struct {
		ID     int64  `json:"id"`
		Method string `json:"method"`
	}
	if json.Unmarshal(payload, &msg) != nil || msg.Method != "terminal.attach" {
		return nil
	}
	reply, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": msg.ID,
		"result": map[string]any{
			"channel": 7,
			"terminal": map[string]any{
				"address": "t7", "name": "echo", "state": "live", "cols": 80, "rows": 24,
			},
		},
	})
	if err != nil {
		return err
	}
	return raceWriteFrame(w, 0, hc.KindData, reply)
}

func raceWriteFrame(w *bufio.Writer, ch uint32, kind byte, payload []byte) error {
	h := make([]byte, 9)
	binary.LittleEndian.PutUint32(h[0:4], ch)
	h[4] = kind
	binary.LittleEndian.PutUint32(h[5:9], uint32(len(payload)))
	if _, err := w.Write(h); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return w.Flush()
}

func raceWaitEcho(t *testing.T, echoes <-chan []byte, want []byte) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case got := <-echoes:
			if bytes.Equal(got, want) {
				return
			}
		case <-deadline:
			t.Fatalf("no echo of %q within 3s", want)
		}
	}
}

// raceP95 is the 95th percentile of the latencies, the 19th of twenty.
func raceP95(d []time.Duration) time.Duration {
	sorted := append([]time.Duration(nil), d...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	i := int(math.Ceil(0.95*float64(len(sorted)))) - 1
	if i < 0 {
		i = 0
	}
	return sorted[i]
}

// The conn nsgo's base/terminal is given must ride the attach's stream: a
// terminal that dials for itself pays the core's poll on every interaction.
func TestAttachConnRidesTheAttachStream(t *testing.T) {
	sock, core := raceFakeCore(t, 100*time.Millisecond)
	// Anything else that dials "the core's socket" lands on this fake too,
	// so an adapter that opens a connection of its own is counted.
	t.Setenv("HC_SOCKET", sock)

	conn := newAttachConn()
	defer conn.Close()

	channel := make(chan uint32, 1)
	var stream *hc.Stream
	stream, err := hc.DialStream(sock, "", hc.StreamHandler{
		ManualCredit: true,
		OnFramed:     func() { stream.Attach(2, "t7", 80, 24) },
		OnChannel: func(ch uint32, _ hc.Terminal) {
			conn.setChannel(ch)
			channel <- ch
		},
		OnData: func(_ uint32, b []byte) { conn.push(b) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	conn.setStream(stream)
	stream.Hello()

	select {
	case ch := <-channel:
		conn.setChannel(ch)
	case <-time.After(3 * time.Second):
		t.Fatalf("the core never answered terminal.attach: it read %q and waited out %d polls",
			core.FirstLine(), core.Misses())
	}

	echoes := make(chan []byte, 64)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := conn.Read(buf)
			if n > 0 {
				echoes <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				return
			}
		}
	}()

	const keys = 20
	lat := make([]time.Duration, 0, keys)
	for i := 0; i < keys; i++ {
		key := []byte{'a' + byte(i)}
		start := time.Now()
		if _, err := conn.Write(key); err != nil {
			t.Fatal(err)
		}
		raceWaitEcho(t, echoes, key)
		lat = append(lat, time.Since(start))
		// The view's fit goes out the same stream.
		if err := conn.ResizePixels(80, 24, 8, 16); err != nil {
			t.Fatal(err)
		}
	}

	if n := core.Accepts(); n != 1 {
		t.Fatalf("one attach cycle through the conn cost %d connections; the conn must not open one of its own", n)
	}
	if n := core.Misses(); n != 0 {
		t.Fatalf("%d first reads found nothing: hello was not on the wire at the core's first read", n)
	}
	if got := raceP95(lat); got >= 50*time.Millisecond {
		t.Fatalf("p95 echo %v over %d keys through the conn (worst %v): typing must not pay the core's poll",
			got, keys, lat[len(lat)-1])
	}
}
