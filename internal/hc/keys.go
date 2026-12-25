package hc

// terminal.keys: the core encodes named keys for the program's own keyboard
// modes, unlike raw bytes which guess the encoding.

import "sync/atomic"

// keysSeq hands every terminal.keys request a fresh JSON-RPC id; the attach
// handler ignores replies on channel 0.
var keysSeq atomic.Int64

const keysIDBase = 1000

// Keys asks the core to press named keys in a terminal's program. Names
// are lowercase, chords joined with "+" ("ctrl+c", "shift+tab", "alt+x").
// The request is a DATA frame on channel 0, like any JSON-RPC call after
// hello framed the connection; its reply carries no channel, so the attach
// handler leaves it alone.
func (s *Stream) Keys(terminal string, keys []string) {
	if len(keys) == 0 {
		return
	}
	s.SendJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      keysIDBase + keysSeq.Add(1),
		"method":  "terminal.keys",
		"params":  map[string]any{"terminal": terminal, "keys": keys},
	})
}
