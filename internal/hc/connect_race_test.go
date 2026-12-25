//go:build !windows

package hc

// The connect race, pinned by three assertions:
//
//  1. A link's first bytes are its hello, and they are on the wire before the
//     core's first read. A link that reads first waits for a greeting the
//     core never sends.
//  2. One attach cycle costs exactly one dial. Keys, resize and focus ride
//     the stream the attach already has; a conn that opens a connection of
//     its own pays the core's poll again on every interaction.
//  3. Against a core whose first read lands a poll late, twenty keys echo
//     with a p95 under 50ms.
//
// The fake is herdr's own shape (alma server-go/internal/herdrsock/
// herdrsock_test.go:90): a connection's first read is one non-blocking read,
// as herdr's poll_local_stream_read, and nothing there means the core sleeps
// a poll before looking again. Herdr's poll loop lands that first read a
// poll after the accept, so whatever a client wrote the moment it dialled is
// already there. The core says nothing until it has read a request line.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// herdrFake is what the fake core saw: the first reads that found nothing
// (a poll waited out), the connections it accepted (one per dial), the bytes
// it read before the pipe turned framed, and the keys it was sent.
type herdrFake struct {
	mu      sync.Mutex
	misses  int
	accepts int
	first   string
	keys    int
}

func (f *herdrFake) accepted() {
	f.mu.Lock()
	f.accepts++
	f.mu.Unlock()
}

func (f *herdrFake) miss() {
	f.mu.Lock()
	f.misses++
	f.mu.Unlock()
}

func (f *herdrFake) sawFirst(line []byte) {
	f.mu.Lock()
	if f.first == "" {
		f.first = strings.TrimSuffix(string(line), "\n")
	}
	f.mu.Unlock()
}

func (f *herdrFake) key() {
	f.mu.Lock()
	f.keys++
	f.mu.Unlock()
}

// Misses is how many first reads found nothing: each one is a poll waited.
func (f *herdrFake) Misses() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.misses
}

// Accepts is how many connections the core took: one per dial.
func (f *herdrFake) Accepts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.accepts
}

// FirstLine is what the core read first on the link.
func (f *herdrFake) FirstLine() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.first
}

// Keys is how many DATA frames the core took on the attached channel.
func (f *herdrFake) Keys() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.keys
}

// fakeHerdr listens like herdr-core. The pre-framing request line is
// answered by answer; from the hello answer on the core speaks frames:
// terminal.attach answers with a channel, and DATA on that channel comes
// straight back, the way a program echoes what you type.
func fakeHerdr(t *testing.T, poll time.Duration, answer func(line string) string) (sock string, f *herdrFake) {
	t.Helper()
	dir := t.TempDir()
	sock = filepath.Join(dir, "h.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f = &herdrFake{}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			f.accepted()
			go serveFakeHerdr(c, poll, answer, f)
		}
	}()
	return sock, f
}

// serveFakeHerdr is one connection: the polled first read, the answer, then
// the framed conversation.
func serveFakeHerdr(c net.Conn, poll time.Duration, answer func(line string) string, f *herdrFake) {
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
				f.miss()
			}
			time.Sleep(poll)
			continue
		}
		return
	}
	f.sawFirst(line)

	w := bufio.NewWriter(c)
	if _, err := w.WriteString(answer(strings.TrimSuffix(string(line), "\n")) + "\n"); err != nil {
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
		case kind != KindData:
			// credit, resize, focus, close: nothing to answer.
		case ch == 0:
			if err := fakeAttach(w, payload); err != nil {
				return
			}
		default:
			f.key()
			if err := fakeWriteFrame(w, ch, KindData, payload); err != nil {
				return
			}
		}
	}
}

// fakeAttach answers terminal.attach with a channel of its own.
func fakeAttach(w *bufio.Writer, payload []byte) error {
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
	return fakeWriteFrame(w, 0, KindData, reply)
}

// fakeWriteFrame sends a frame the way the core does.
func fakeWriteFrame(w *bufio.Writer, ch uint32, kind byte, payload []byte) error {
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

// helloFramed answers the one request a link may send before framing.
func helloFramed(line string) string {
	var msg struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal([]byte(line), &msg)
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"framed":true,"generation":1}}`, msg.ID)
}

// attachCycle runs one attach cycle the way a grid pane does — dial, hello,
// terminal.attach — and hands back the open stream, its channel and the
// program's bytes as they arrive.
func attachCycle(t *testing.T, poll time.Duration) (*Stream, uint32, <-chan []byte, *herdrFake) {
	t.Helper()
	sock, f := fakeHerdr(t, poll, helloFramed)
	// Anything else that dials "the core's socket" lands on this fake too,
	// so a conn that opens a connection of its own is counted.
	t.Setenv("HC_SOCKET", sock)

	channel := make(chan uint32, 1)
	data := make(chan []byte, 64)
	var stream *Stream
	stream, err := DialStream(sock, "", StreamHandler{
		OnFramed:  func() { stream.Attach(2, "t7", 80, 24) },
		OnChannel: func(ch uint32, _ Terminal) { channel <- ch },
		OnData:    func(_ uint32, b []byte) { data <- append([]byte(nil), b...) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stream.Close)
	stream.Hello()
	select {
	case ch := <-channel:
		return stream, ch, data, f
	case <-time.After(3 * time.Second):
		t.Fatalf("the core never answered terminal.attach: it read %q and waited out %d polls",
			f.FirstLine(), f.Misses())
		return nil, 0, nil, f
	}
}

// waitEcho blocks until the program echoed want back.
func waitEcho(t *testing.T, data <-chan []byte, want []byte) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case got := <-data:
			if bytes.Equal(got, want) {
				return
			}
		case <-deadline:
			t.Fatalf("no echo of %q within 3s", want)
		}
	}
}

// p95 is the 95th percentile of the latencies, the 19th of twenty.
func p95(d []time.Duration) time.Duration {
	sorted := append([]time.Duration(nil), d...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	i := int(math.Ceil(0.95*float64(len(sorted)))) - 1
	if i < 0 {
		i = 0
	}
	return sorted[i]
}

// 1) The link's first bytes are its hello, and they are on the wire before
// the core's first read: no greeting is waited for, and no poll is paid.
func TestHelloBeatsTheCoresFirstRead(t *testing.T) {
	sock, f := fakeHerdr(t, 100*time.Millisecond, helloFramed)
	t.Setenv("HC_SOCKET", sock)

	framed := make(chan struct{}, 1)
	stream, err := DialStream(sock, "", StreamHandler{OnFramed: func() { framed <- struct{}{} }})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.Hello()

	select {
	case <-framed:
	case <-time.After(3 * time.Second):
		t.Fatalf("the core never answered: it read %q and waited out %d polls — a link that reads before it writes hello waits for a greeting the core never sends",
			f.FirstLine(), f.Misses())
	}
	if n := f.Misses(); n != 0 {
		t.Fatalf("hello was not on the wire at the core's first read: %d first reads found nothing, each costing a 100ms poll", n)
	}
	line := f.FirstLine()
	var msg struct {
		Method string `json:"method"`
		Params struct {
			Framed bool `json:"framed"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(line), &msg); err != nil || msg.Method != "hello" || !msg.Params.Framed {
		t.Fatalf("the first bytes on the link were %q, not a framed hello", line)
	}
}

// 2) One attach cycle costs one dial: keys, resize and focus all ride the
// stream the attach already has.
func TestOneAttachCycleDialsOnce(t *testing.T) {
	stream, ch, data, f := attachCycle(t, 100*time.Millisecond)

	stream.Focus(ch, true)
	stream.Resize(ch, 80, 24)
	for i := 0; i < 20; i++ {
		key := []byte{'a' + byte(i)}
		stream.Write(ch, key)
		waitEcho(t, data, key)
	}

	if n := f.Accepts(); n != 1 {
		t.Fatalf("one attach cycle cost %d connections; keys, resize and focus must ride the stream the attach already has", n)
	}
	if n := f.Misses(); n != 0 {
		t.Fatalf("%d first reads found nothing: the cycle re-dialled and paid the core's poll again", n)
	}
	if n := f.Keys(); n != 20 {
		t.Fatalf("the core took %d of 20 keys", n)
	}
}

// 3) Twenty keys against a core whose first read lands a poll late echo with
// a p95 under 50ms: no interaction re-dials.
func TestKeysBeatTheCoresPoll(t *testing.T) {
	stream, ch, data, f := attachCycle(t, 100*time.Millisecond)

	const keys = 20
	lat := make([]time.Duration, 0, keys)
	for i := 0; i < keys; i++ {
		key := []byte{'a' + byte(i)}
		start := time.Now()
		stream.Write(ch, key)
		waitEcho(t, data, key)
		lat = append(lat, time.Since(start))
	}

	got := p95(lat)
	if got >= 50*time.Millisecond {
		t.Fatalf("p95 echo %v over %d keys (worst %v, %d connections): every interaction must ride the attached stream, not a new dial",
			got, keys, lat[len(lat)-1], f.Accepts())
	}
	if n := f.Accepts(); n != 1 {
		t.Fatalf("the cycle cost %d connections", n)
	}
}
