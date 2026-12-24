# HerdrGo

Herdr, in [NSGo](https://nsgo.dev): one Go codebase for the Herdr desktop
client that runs native on **macOS, Windows, Linux, iOS, Android, watchOS,
tvOS, HarmonyOS and the web**, with a **relay** that carries the same herd —
machines, agents and conversations — to the phone in your pocket.

## What it does

- **Machines** — every machine the core knows, its agents as one row with a
  status dot: blocked in red, working in amber, done in green.
- **Workspaces** — agents grouped by the folder they run in, the blocked
  ones counted.
- **Terminal** — the real thing: a framed attach to herdr-core and an
  xterm-style emulator (cursor, scroll regions, SGR 16/256/truecolour,
  alternate screen, UTF-8, wide characters) drawn as monospace rows with
  per-cell colours. The keyboard belongs to the program (arrows in SS3 when
  it asked, Ctrl chords, bracketed paste); resizing the window resizes the
  program.
- **Conversation** — or the same screen as a transcript: your `❯` lines,
  its prose, fenced code as cards, `⏺` tool calls, `⎿` output. One
  composer with `/` commands. The header toggles between the two.
- **Remote access** — the desktop dials **out** to an
  [`alma-relay`](https://github.com/yetone/alma-relay) Cloudflare Worker
  (wire-compatible with nanoherdr's, `herdr.leeapp.dev` by default), so a
  phone on any network reaches it with no port forwarding and no VPN; the
  relay only ever sees the connect code's SHA-256. On the same Wi-Fi the
  phone connects directly to the desktop's LAN endpoint instead.

## Talking to herdr-core

Three connections, as the clients before it: one for calls
(`hello`, `terminal.list/read/send/run/kill`…), one for the event stream
(`events.subscribe`), and a framed one for the live screen
(`terminal.attach`, `[channel u32][kind u8][len u32][payload]`). The core's
own socket is preferred; `hc connect` children stand in where there is none.
With no core at all the **demo** stands in.

## Run

```sh
nsgo dev                       # this machine
nsgo dev -target web           # in the browser
nsgo dev -target ios_simulator
nsgo build                     # every target in nsgo.yaml
```

Tests:

```sh
go test ./...                  # the protocol, the transcript parser, the relay
nsgo test                      # the UI, headless (HERDR_DEMO=1 stands in)
```

## Source map

| file | what |
|---|---|
| `app.go` | the app: the sidebar, the conversation, the composer, the watch's round screen |
| `remote.go` | the relay agent and the LAN endpoint, started at boot |
| `internal/hc/` | herdr-core's protocol: socket discovery, JSON-RPC, the frame codec |
| `internal/herd/` | the app's state as signals; the transcript parser; the live attach; the demo herd |
| `internal/term/` | the terminal emulator: the VT parser, the cell grid, key encoding |
| `internal/relay/` | the relay agent (outbound WSS, `wopen`↔core bridge, credit), the LAN bridge, pairing |

## Phone pairing

The desktop keeps a 256-bit connect code in
`<config>/herdrgo/relay.json`. The phone opens
`wss://<relay>/c/<code>/nano`, the relay sends `wopen` to the desktop, and
the desktop pipes that socket to the local core — the phone then speaks the
very same JSON lines and frames as a local window.

## Layout of the rewrite

This rewrites [herdr-app](https://github.com/herdrdev/herdr-app) (Rust +
GPUI) and follows the transport design of
[nanoherdr](https://github.com/justrach/nanoherdr) (Zig), in Go. The
protocol layer (`internal/hc`) is a direct port of the wire protocol
nanoherdr's `docs/herdr.md` describes.
