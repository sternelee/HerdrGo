package hc

// The herdr-core API: JSON-RPC 2.0, one message per line, on two
// connections — one for calls, one for the event stream. The core's own
// socket is preferred; `hc connect` children stand in where there is none.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sync"
)

// State of the whole client: off, connecting, ready or failed.
type State int

const (
	StateOff State = iota
	StateConnecting
	StateReady
	StateFailed
)

func (s State) String() string {
	switch s {
	case StateOff:
		return "off"
	case StateConnecting:
		return "connecting"
	case StateReady:
		return "ready"
	}
	return "failed"
}

// Handler receives the client's outcomes.
type Handler struct {
	// A reply to one of our calls; errText is herdr's message when it failed.
	Result func(method string, result json.RawMessage, errText string)
	// An `event` notification's params.
	Event func(params json.RawMessage)
	// The connection went ready, failed, or closed.
	StateChanged func(state State, why string)
}

// Link is one byte stream: a unix socket or an `hc connect` child.
type Link interface {
	io.ReadWriteCloser
}

type pendingEntry struct {
	method string
	fn     func(result json.RawMessage, errText string)
	fnKind func(result json.RawMessage, errText, kind string)
}

type conn struct {
	w      io.Writer
	r      *bufio.Reader
	mu     sync.Mutex
	alive  bool
	name   string
	onLine lineFn

	pending map[int64]pendingEntry
}

func newConn(l Link, name string, onLine lineFn) *conn {
	c := &conn{w: l, r: bufio.NewReaderSize(l, 64*1024), alive: true, name: name, onLine: onLine,
		pending: map[int64]pendingEntry{}}
	go func() {
		defer l.Close()
		for {
			c.mu.Lock()
			alive := c.alive
			c.mu.Unlock()
			if !alive {
				return
			}
			line, err := c.r.ReadBytes('\n')
			if err != nil {
				c.mu.Lock()
				c.alive = false
				c.mu.Unlock()
				return
			}
			trim := trimSpace(line)
			if len(trim) > 0 && c.onLine != nil {
				c.onLine(c, trim)
			}
		}
	}()
	return c
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\r' || b[0] == '\n' || b[0] == '\t') {
		b = b[1:]
	}
	for len(b) > 0 && (b[len(b)-1] == ' ' || b[len(b)-1] == '\r' || b[len(b)-1] == '\n' || b[len(b)-1] == '\t') {
		b = b[:len(b)-1]
	}
	return b
}

func (c *conn) send(line []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.alive {
		c.w.Write(append(line, '\n'))
	}
}

func (c *conn) close() {
	c.mu.Lock()
	c.alive = false
	c.mu.Unlock()
}

// Client speaks to herdr-core on two connections. Its callbacks run on the
// reader goroutines; the caller marshals them onto its own goroutine
// (nsgo's Scope.Post) before touching reactive state.
type Client struct {
	handler Handler

	mu      sync.Mutex
	calls   *conn
	events  *conn
	nextID  int64
	pending map[int64]pendingEntry
	state   State
	exe     string
	sock    string
	exited  bool
}

// NewClient returns a client; Start opens the connections.
func NewClient(h Handler) *Client {
	return &Client{handler: h}
}

// Alive reports whether the calls connection is up.
func (c *Client) Alive() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls != nil && c.calls.alive
}

// Start dials the core: the socket when there is one, else two
// `hc connect` children.
func (c *Client) Start(sock, exe string) error {
	c.mu.Lock()
	if c.state == StateConnecting || c.state == StateReady {
		c.mu.Unlock()
		return fmt.Errorf("already started")
	}
	c.exited = false
	c.exe = exe
	c.sock = sock
	c.nextID = 1
	c.setStateLocked(StateConnecting, "")
	sockOK := sock != ""
	c.mu.Unlock()

	if sockOK {
		callsLink, err := dialUnix(sock)
		if err != nil {
			c.mu.Lock()
			c.setStateLocked(StateFailed, "herdr-core is not listening")
			c.mu.Unlock()
			return err
		}
		eventsLink, err := dialUnix(sock)
		if err != nil {
			callsLink.Close()
			c.mu.Lock()
			c.setStateLocked(StateFailed, "herdr-core is not listening")
			c.mu.Unlock()
			return err
		}
		c.startLinks(callsLink, eventsLink)
		return nil
	}

	if exe == "" {
		c.mu.Lock()
		c.setStateLocked(StateFailed, "no herdr-core socket and no hc on PATH")
		c.mu.Unlock()
		return fmt.Errorf("no core")
	}
	callsLink, err := startChild(exe)
	if err != nil {
		c.mu.Lock()
		c.setStateLocked(StateFailed, "could not start hc connect")
		c.mu.Unlock()
		return err
	}
	eventsLink, err := startChild(exe)
	if err != nil {
		callsLink.Close()
		c.mu.Lock()
		c.setStateLocked(StateFailed, "could not start hc connect")
		c.mu.Unlock()
		return err
	}
	c.startLinks(callsLink, eventsLink)
	return nil
}

func (c *Client) startLinks(callsLink, eventsLink Link) {
	var calls, events *conn
	calls = newConn(callsLink, "calls", func(cc *conn, line []byte) { c.dispatchConn(cc, line, true) })
	events = newConn(eventsLink, "events", func(cc *conn, line []byte) { c.dispatchConn(cc, line, false) })
	c.mu.Lock()
	c.calls = calls
	c.events = events
	c.mu.Unlock()

	hello := map[string]any{"framed": false, "generation": 1, "features": []any{}}
	// The calls side says hello as a request (its reply makes us ready);
	// the events side's hello is a notification.
	c.mu.Lock()
	id := c.nextID
	c.nextID++
	calls.pending[id] = pendingEntry{method: "hello"}
	c.mu.Unlock()
	c.calls.send(mustJSON(map[string]any{"jsonrpc": "2.0", "id": id, "method": "hello", "params": hello}))
	c.events.send(mustJSON(map[string]any{"jsonrpc": "2.0", "method": "hello", "params": hello}))
	// The event stream; the first snapshot follows hello's reply.
	c.events.send(mustJSON(map[string]any{"jsonrpc": "2.0", "method": "events.subscribe", "params": map[string]any{}}))
}

// On line is set after the conn starts; a plain function field.
type lineFn = func(c *conn, line []byte)

func (c *Client) dispatch(line []byte, callsSide bool) { c.dispatchConn(nil, line, callsSide) }

func (c *Client) dispatchConn(conn *conn, line []byte, callsSide bool) {
	var msg struct {
		ID     int64           `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Error  *struct {
			Message string `json:"message"`
			Data    struct {
				Kind string `json:"kind"`
			} `json:"data"`
		} `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(line, &msg) != nil {
		return
	}
	switch {
	case msg.Method == "event":
		if c.handler.Event != nil {
			c.handler.Event(msg.Params)
		}
		return
	case msg.Method == "missed":
		// A fresh snapshot follows on the calls side.
		c.Call("terminal.list", map[string]any{"all": true})
		return
	case msg.Method == "heartbeat":
		return
	case msg.Method != "":
		// A request from the core: nothing to do with it.
		return
	}
	if msg.ID == 0 {
		return
	}
	c.mu.Lock()
	entry, ok := conn.pending[msg.ID]
	delete(conn.pending, msg.ID)
	c.mu.Unlock()
	if !ok {
		return
	}
	if msg.Error != nil {
		text := "error"
		if msg.Error.Message != "" {
			text = msg.Error.Message
		}
		kind := msg.Error.Data.Kind
		if entry.fnKind != nil {
			entry.fnKind(nil, text, kind)
		} else if entry.fn != nil {
			entry.fn(nil, text)
		} else if c.handler.Result != nil {
			c.handler.Result(entry.method, nil, text)
		}
		return
	}
	if callsSide && entry.method == "hello" && c.state != StateReady {
		// hello's reply makes us ready before the Result callback runs:
		// it starts the first calls (terminal.list), which need a ready
		// state and a live connection.
		c.setStateLocked(StateReady, "")
	}
	if entry.fnKind != nil {
		entry.fnKind(msg.Result, "", "")
		return
	}
	if entry.fn != nil {
		entry.fn(msg.Result, "")
		return
	}
	if c.handler.Result != nil {
		c.handler.Result(entry.method, msg.Result, "")
	}
}

// Call sends a request on the calls connection. The reply goes to
// handler.Result with its method.
func (c *Client) Call(method string, params any) error {
	c.mu.Lock()
	calls := c.calls
	if calls == nil || !calls.alive {
		c.mu.Unlock()
		return fmt.Errorf("closed")
	}
	id := c.nextID
	c.nextID++
	calls.pending[id] = pendingEntry{method: method}
	c.mu.Unlock()
	calls.send(mustJSON(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}))
	return nil
}

// CallFunc sends a request whose reply goes to fn on the reader goroutine,
// not to the shared handler.
func (c *Client) CallFunc(method string, params any, fn func(result json.RawMessage, errText string)) error {
	c.mu.Lock()
	calls := c.calls
	if calls == nil || !calls.alive {
		c.mu.Unlock()
		return fmt.Errorf("closed")
	}
	id := c.nextID
	c.nextID++
	calls.pending[id] = pendingEntry{method: method, fn: fn}
	c.mu.Unlock()
	calls.send(mustJSON(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}))
	return nil
}

// CallFuncKind is CallFunc with the RPC error's data.kind, which tells a
// conflict from another failure.
func (c *Client) CallFuncKind(method string, params any, fn func(result json.RawMessage, errText, kind string)) error {
	c.mu.Lock()
	calls := c.calls
	if calls == nil || !calls.alive {
		c.mu.Unlock()
		return fmt.Errorf("closed")
	}
	id := c.nextID
	c.nextID++
	calls.pending[id] = pendingEntry{method: method, fnKind: fn}
	c.mu.Unlock()
	calls.send(mustJSON(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}))
	return nil
}

// Notify sends a notification (no reply) on the calls connection.
func (c *Client) Notify(method string, params any) {
	c.mu.Lock()
	calls := c.calls
	c.mu.Unlock()
	if calls != nil && calls.alive {
		calls.send(mustJSON(map[string]any{"jsonrpc": "2.0", "method": method, "params": params}))
	}
}

func (c *Client) setStateLocked(s State, why string) {
	if c.state == s {
		return
	}
	c.state = s
	if c.handler.StateChanged != nil {
		go c.handler.StateChanged(s, why)
	}
}

func (c *Client) failPending(why string) {
	c.mu.Lock()
	var all []pendingEntry
	if calls := c.calls; calls != nil {
		for _, e := range calls.pending {
			all = append(all, e)
		}
		calls.pending = map[int64]pendingEntry{}
	}
	c.mu.Unlock()
	for _, entry := range all {
		if entry.fnKind != nil {
			entry.fnKind(nil, why, "")
		} else if entry.fn != nil {
			entry.fn(nil, why)
		} else if c.handler.Result != nil {
			c.handler.Result(entry.method, nil, why)
		}
	}
}

// Stop closes both connections. Pending calls fail with "closed".
func (c *Client) Stop() {
	c.mu.Lock()
	calls, events := c.calls, c.events
	c.calls, c.events = nil, nil
	c.mu.Unlock()
	c.failPending("closed")
	if calls != nil {
		calls.close()
	}
	if events != nil {
		events.close()
	}
	c.mu.Lock()
	c.exited = true
	c.setStateLocked(StateOff, "")
	c.mu.Unlock()
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}

func dialUnix(path string) (Link, error) {
	return dialUnixSocket(path)
}

func startChild(exe string) (Link, error) {
	cmd := exec.Command(exe, "connect")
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
	return &childLink{cmd: cmd, in: in, out: out}, nil
}

type childLink struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out io.ReadCloser
}

func (l *childLink) Read(p []byte) (int, error)  { return l.out.Read(p) }
func (l *childLink) Write(p []byte) (int, error) { return l.in.Write(p) }
func (l *childLink) Close() error {
	l.in.Close()
	l.out.Close()
	if l.cmd.Process != nil {
		l.cmd.Process.Kill()
	}
	return l.cmd.Wait()
}
