package relay

// The desktop's relay agent: an outbound WebSocket to /agent?th=…, one
// Durable Object's client sockets bridged onto local core sockets. The
// relay moves bytes; the herdr-core protocol rides inside opaquely.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/coder/websocket"

	"sternelee/herdr-go/internal/hc"
)

// Wire kinds of the alma-relay binary frames.
const (
	kindHCHUNK = 1 // ack bytes the agent consumed (relay → agent)
	kindHBODY  = 2
	kindWBIN   = 3 // client bytes as binary (either way)
	kindWTEXT  = 4
)

// Agent dials out to the relay and bridges phone sockets.
type Agent struct {
	// Pairing is the connect code and relay URL.
	Pairing Pairing
	// TestDial, when set, replaces the local core dial (tests use it).
	TestDial func() (net.Conn, error)

	mu      sync.Mutex
	ws      *websocket.Conn
	wmu     sync.Mutex // serializes writes
	bridges map[string]*bridge
	window  int
	stop    chan struct{}
}

type bridge struct {
	id   string
	conn net.Conn
	mu   sync.Mutex
	// In flight to the relay, released by ack frames (protocol 3).
	sent   int
	acked  int
	cond   *sync.Cond
	closed bool
}

// Run dials the relay and keeps the agent socket up, reconnecting until
// stop closes. It returns when stopped.
func (a *Agent) Run(ctx context.Context) error {
	if a.stop == nil {
		a.stop = make(chan struct{})
	}
	if a.bridges == nil {
		a.bridges = map[string]*bridge{}
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-a.stop:
			return nil
		default:
		}
		if err := a.dialOnce(ctx); err != nil {
			log.Printf("relay: %v; retrying in 3 s", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-a.stop:
			return nil
		case <-time.After(3 * time.Second):
		}
	}
}

func (a *Agent) dialOnce(ctx context.Context) error {
	p := a.Pairing
	if p.Code == "" || p.Relay == "" {
		return nil // not turned on
	}
	u := p.Relay
	if i := len(u) - 1; u[i] == '/' {
		u = u[:i]
	}
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(dialCtx, u+"/agent?th="+TokenHash(p.Code), nil)
	if err != nil {
		return err
	}
	defer ws.Close(websocket.StatusNormalClosure, "bye")

	// register, with the sockets we kept alive for a resume.
	register := map[string]any{"t": "register", "tokenHash": TokenHash(p.Code), "proto": 3, "resume": a.resumeIDs()}
	if p.Token != "" {
		register["key"] = p.Token
	}
	a.writeJSON(ws, register)

	// Forget the old bridges: a fresh register means a fresh set.
	a.mu.Lock()
	for id, b := range a.bridges {
		b.closeNow()
		delete(a.bridges, id)
	}
	a.mu.Unlock()

	readCtx := ctx
	for {
		msgType, data, err := ws.Read(readCtx)
		if err != nil {
			return err
		}
		switch msgType {
		case websocket.MessageText:
			if err := a.onText(ws, data); err != nil {
				return err
			}
		case websocket.MessageBinary:
			a.onBinary(data)
		}
	}
}

// resumeIDs names the bridges still alive, kept for RESUME_GRACE_S after
// a socket drop; the agent keeps them across reconnects.
func (a *Agent) resumeIDs() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var ids []string
	for id, b := range a.bridges {
		if !b.isClosed() {
			ids = append(ids, id)
		}
	}
	return ids
}

func (a *Agent) writeJSON(ws *websocket.Conn, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	a.wmu.Lock()
	defer a.wmu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws.Write(ctx, websocket.MessageText, b)
}

func (a *Agent) writeBinary(kind byte, id string, payload []byte) {
	a.mu.Lock()
	ws := a.ws
	a.mu.Unlock()
	if ws == nil {
		return
	}
	idb := []byte(id)
	out := make([]byte, 0, 2+len(idb)+len(payload))
	out = append(out, kind, byte(len(idb)))
	out = append(out, idb...)
	out = append(out, payload...)
	a.wmu.Lock()
	defer a.wmu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws.Write(ctx, websocket.MessageBinary, out)
}

func (a *Agent) onText(ws *websocket.Conn, data []byte) error {
	var frame struct {
		T       string   `json:"t"`
		ID      string   `json:"id"`
		Path    string   `json:"path"`
		Method  string   `json:"method"`
		S       string   `json:"s"`
		B       string   `json:"b"`
		N       int      `json:"n"`
		Proto   int      `json:"proto"`
		Window  int      `json:"window"`
		Code    int      `json:"code"`
		Reason  string   `json:"reason"`
		Resumed []string `json:"resumed"`
	}
	if json.Unmarshal(data, &frame) != nil {
		return nil
	}
	a.mu.Lock()
	a.ws = ws
	if frame.Proto >= 3 && frame.Window > 0 {
		a.window = frame.Window
	}
	a.mu.Unlock()
	switch frame.T {
	case "registered":
		// The relay answers which sockets it kept.
		return nil
	case "wopen":
		a.openBridge(frame.ID, frame.Path)
	case "wclose":
		a.mu.Lock()
		b := a.bridges[frame.ID]
		delete(a.bridges, frame.ID)
		a.mu.Unlock()
		if b != nil {
			b.closeNow()
		}
	case "wmsg":
		payload := []byte(frame.S)
		if frame.B != "" {
			var err error
			payload, err = base64.StdEncoding.DecodeString(frame.B)
			if err != nil {
				return nil
			}
		}
		if b := a.bridgeOf(frame.ID); b != nil {
			b.conn.Write(payload)
		}
	case "ack":
		// The relay released n bytes of credit on a bridged stream.
		if b := a.bridgeOf(frame.ID); b != nil {
			b.release(frame.N)
		}
	case "error":
		return errRelay(frame.Reason)
	}
	return nil
}

type relayError string

func (e relayError) Error() string { return string(e) }

func errRelay(msg string) error {
	if msg == "" {
		return relayError("relay refused")
	}
	return relayError(msg)
}

func (a *Agent) bridgeOf(id string) *bridge {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.bridges[id]
}

func (a *Agent) onBinary(data []byte) {
	if len(data) < 2 {
		return
	}
	kind := data[0]
	idLen := int(data[1])
	if len(data) < 2+idLen {
		return
	}
	id := string(data[2 : 2+idLen])
	payload := data[2+idLen:]
	switch kind {
	case kindWBIN, kindWTEXT:
		if b := a.bridgeOf(id); b != nil {
			b.conn.Write(payload)
		}
	}
}

// openBridge dials the local core socket and pumps both ways.
func (a *Agent) openBridge(id, path string) {
	conn, err := a.dialCore()
	if err != nil {
		a.writeJSON(a.wsLocked(), map[string]any{"t": "wclose", "id": id, "code": 1011, "reason": "no local core"})
		return
	}
	b := &bridge{id: id, conn: conn}
	b.cond = sync.NewCond(&b.mu)
	a.mu.Lock()
	if a.window <= 0 {
		a.window = 1024 * 1024 // FLOW_STREAM_WINDOW_KB's default
	}
	a.bridges[id] = b
	a.mu.Unlock()
	a.writeJSON(a.wsLocked(), map[string]any{"t": "wopened", "id": id})

	// The socket's bytes to the relay, respecting the window.
	go func() {
		defer b.closeNow()
		buf := make([]byte, 32*1024)
		for {
			b.mu.Lock()
			for !b.closed && b.sent-b.acked >= a.windowOf() {
				b.cond.Wait()
			}
			closed := b.closed
			b.mu.Unlock()
			if closed {
				return
			}
			n, err := conn.Read(buf)
			if n > 0 {
				b.mu.Lock()
				b.sent += n
				b.mu.Unlock()
				a.writeBinary(kindWBIN, id, buf[:n])
			}
			if err != nil {
				a.writeJSON(a.wsLocked(), map[string]any{"t": "wclose", "id": id, "code": 1000, "reason": "socket closed"})
				return
			}
		}
	}()
	// The bridge dies with its socket.
	go func() {
		<-a.stop
		b.closeNow()
	}()
}

func (a *Agent) windowOf() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.window <= 0 {
		return 1024 * 1024
	}
	return a.window
}

func (a *Agent) wsLocked() *websocket.Conn {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ws
}

func (b *bridge) release(n int) {
	b.mu.Lock()
	b.acked += n
	b.mu.Unlock()
	b.cond.Broadcast()
}

func (b *bridge) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

func (b *bridge) closeNow() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	b.mu.Unlock()
	b.cond.Broadcast()
	b.conn.Close()
}

func (a *Agent) dialCore() (net.Conn, error) {
	if a.TestDial != nil {
		return a.TestDial()
	}
	return DialCore()
}

// DialCore opens a connection to the local core: the socket when there is
// one, else an `hc connect` child.
func DialCore() (net.Conn, error) {
	if path := hc.SocketPath(); path != "" {
		return net.Dial("unix", path)
	}
	exe := hc.FindHc()
	if exe == "" {
		return nil, os.ErrNotExist
	}
	cmd := child(exe)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &childConn{cmd: cmd, in: in, out: out}, nil
}

func child(exe string) *exec.Cmd {
	return exec.Command(exe, "connect")
}

// Stop ends the agent loop and every bridge.
func (a *Agent) Stop() {
	if a.stop != nil {
		select {
		case <-a.stop:
		default:
			close(a.stop)
		}
	}
	a.mu.Lock()
	for _, b := range a.bridges {
		b.closeNow()
	}
	a.mu.Unlock()
}

type childConn struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out io.ReadCloser
}

func (c *childConn) Read(p []byte) (int, error)         { return c.out.Read(p) }
func (c *childConn) LocalAddr() net.Addr                { return dummyAddr{} }
func (c *childConn) RemoteAddr() net.Addr               { return dummyAddr{} }
func (c *childConn) SetDeadline(t time.Time) error      { return nil }
func (c *childConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *childConn) SetWriteDeadline(t time.Time) error { return nil }

type dummyAddr struct{}

func (dummyAddr) Network() string                { return "pipe" }
func (dummyAddr) String() string                 { return "hc-connect" }
func (c *childConn) Write(p []byte) (int, error) { return c.in.Write(p) }
func (c *childConn) Close() error {
	c.in.Close()
	c.out.Close()
	if c.cmd.Process != nil {
		c.cmd.Process.Kill()
	}
	return c.cmd.Wait()
}
