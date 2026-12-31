# HerdrGo

Herdr, in [NSGo](https://nsgo.dev): one Go codebase for the Herdr desktop
client that runs native on **macOS, Windows, Linux, iOS, Android, watchOS,
tvOS, HarmonyOS and the web**, with a **relay** that carries the same herd —
machines, agents and conversations — to the phone in your pocket.

## What it does

- **Machines** — every machine the core knows, its agents as one row with a
  status dot: blocked in red, working in amber, done in green.
- **Workspaces** — agents grouped by the folder they run in, the blocked
  ones counted, workers listed under the agent that started them, a filter
  over the list, and a green dot on an agent that finished while you looked
  elsewhere (looking at it clears the dot). Each agent's context menu peeks
  it over the workspace, opens it in a split, or stops it.
- **Peek** — a floating card over the tab (herdr-app's peek): the agent's
  live terminal with *Keep as tab* and close.
- **Machines** — add an SSH machine from the sidebar's plus or the palette
  (`machine.add`), remove it from its context menu; new tabs and agents
  start in the focused terminal's folder (`terminal.run` with `cwd`), and
  stopping an agent kills it then removes its terminal once the program has
  exited (retried for a few seconds).
- **Tabs and split panes** — after gorex: a rounded pill track of tabs with
  each tab's program tiles in their own colours, its name and folder, a green
  dot while a pane prints, an amber dot when an agent needs you; double-click
  a tab to rename it. Split right or down, drag the dividers (double-click
  halves), zoom a pane, close it, or flip any pane between the terminal grid
  and the agent transcript. Panes are rounded cards with a program header
  that drops the name and title as the pane narrows; every pane attaches its
  terminal live, so a split shows both screens at once.
- **Command palette** — ⌘⇧P / ⌘P / Ctrl+Shift+P (or the Commands button):
  every action, agent, tab and terminal theme, fuzzy-matched; ⌘T, ⌘D, ⌘W,
  ⌘N, ⌘B, ⌘K clear, ⌘+ / ⌘− / ⌘0 text size, ⌘1…9 and Ctrl+Tab tabs, ⌥arrows
  move between panes, ⇧⌘R rename — bound as shortcuts (Ctrl+Shift on
  Windows/Linux where Control belongs to the terminal).
- **Terminal** — the real thing: a framed attach to herdr-core and an
  xterm-style emulator (cursor styles, scroll regions, SGR 16/256/truecolour
  in semicolon and colon forms, alternate screen, DEC line drawing,
  combining marks, UTF-8, wide characters, insert/origin mode, tab stops)
  drawn in the bundled **JetBrains Mono Nerd Font** (JetBrains Mono plus
  Nerd Fonts' icons, OFL) with per-cell colours from a
  **theme** (Auto, Ink, Paper, Solarized Dark/Light, Nord, Dracula) and
  scrollback you can wheel or PageUp/PageDown through. Bold brightens the
  named colours; dim, italic, strikethrough, single/double/curly/dotted/
  dashed underlines with their own colour (SGR 58) and OSC 8 hyperlinks
  (click to open) all render; the cursor is an absolute overlay drawn as a
  block, bar or underline (DECSCUSR). Mouse reporting (1000/1002/1003,
  SGR 1006, urxvt 1015, X10), the wheel and focus reporting (?1004) go to
  programs that ask (vim, tmux, lazygit…); hold Shift to select text
  instead. Mouse drag selects text, double-click selects a word,
  Cmd/Ctrl+Shift+C copies and V pastes (bracketed when the program asked),
  Esc clears the selection. Programs
  are named and glyphed from their process (`Claude Code`, `Codex`,
  `Shell`, `lazygit`, `SSH`…). A dropped attach reconnects by itself.
- **Conversation** — or the same screen as a transcript, in `ui/chat`'s
  conversation: each prompt is a turn with your bubble, the agent's
  thinking folded apart, its tools as icons with expandable output
  folded behind a `Worked for 22s` row, and its reply rendered as
  Markdown (headings, lists, inline code, copyable code blocks, links)
  in a centred reading column. A hard-wrapped terminal reply is rejoined
  into paragraphs first. The composer offers `/` commands with Tab to
  accept (Esc, clear, compact, cost, model, init, review, status,
  terminal, stop…): the agent's own commands go to the agent as typed,
  and HerdrGo's (`/terminal`, `/stop`) run locally. The header toggles
  between the two.
- **Terminal details** — addresses in the text (`t7`, `vps/t7`) are
  clickable and peek that terminal; `Cmd+A` / `Ctrl+Shift+A` selects the
  screen and scrollback; OSC 7 (working directory) and OSC 7577 (program
  resume) are parsed and kept; text size, line height and cell width are
  adjustable in Settings (Look); notifications fire when an agent you are
  not looking at becomes blocked or done.
- **Personal setup** — `keys.json` in the config directory overrides any
  shortcut by action name; `settings.json` (theme and Look values) and
  `layout.json` (tabs, panes, split ratios, chat panes) are saved and
  restored on the next launch; built-in layout presets (Single pane, Two
  columns, 2×2 grid) rearrange the tab from the palette. `HERDR_PERSIST=off`
  turns the files off.
- **Remote access** — the desktop dials **out** to an
  [`alma-relay`](https://github.com/yetone/alma-relay) Cloudflare Worker
  (wire-compatible with nanoherdr's, `herdr.leeapp.dev` by default), so a
  phone on any network reaches it with no port forwarding and no VPN; the
  relay only ever sees the connect code's SHA-256. On the same Wi-Fi the
  phone connects directly to the desktop's LAN endpoint instead.

### File icons in `ls`

The terminal shows whatever the program prints, so icons in a directory
listing come from the listing program. With the bundled Nerd Font every
icon glyph renders: install [eza](https://eza.rocks) and use `eza --icons`
(or alias `ls` to it), or GNU coreutils' `ls --icons`. macOS's own BSD
`ls` prints no icons. Agent TUIs' own marks (Claude Code's logo, codex's
marks, git and folder icons) draw too.

## Talking to herdr-core

Three connections, as the clients before it: one for calls
(`hello`, `terminal.list/read/send/run/kill`…), one for the event stream
(`events.subscribe`), and a framed one for the live screen
(`terminal.attach`, `[channel u32][kind u8][len u32][payload]`). The core's
own socket is preferred; `hc connect` children stand in where there is none.
With no core at all the **demo** stands in.

## Use from a phone

1. **Desktop** — Settings → Relay: set the relay server (`wss://herdr.leeapp.dev`),
   press *Enable relay*, and copy the **Mobile connect link**
   (`wss://herdr.leeapp.dev/c/<code>/nano`). The desktop dials out to the
   relay; nothing listens on a public port.
2. **Phone** — the HerdrGo app (Android, iOS, HarmonyOS…) → Settings →
   **Connect to a desktop**: paste the link and press *Connect*. The phone
   dials the relay, the relay bridges to the desktop's herdr-core, and the
   phone shows the same machines, agents and live terminals. On the same
   Wi-Fi a `ws://<desktop>:8788/c/<code>/nano` LAN link works with no relay.

The link is saved: the next launch connects on its own. A dropped link
reconnects with backoff (1.5 s → 10 s) and the terminal re-attaches when
the desktop is back. `HERDR_LINK=wss://…/c/<code>/nano` overrides the
saved link (handy for `adb shell am start`).

On a phone the app has its own layout and terminal behaviour:

- **One screen at a time.** The herd list is the first screen (the sidebar,
  expanded by default); picking an agent opens the workspace at the full
  window width with a toggle back to the list. Settings is a full screen of
  its own, and the desktop-only Relay section is left out on phones (a phone
  cannot host a core; it only has *Connect to a desktop*).
- **The same compact layout on any narrow window.** Below 960 points (the
  240-point sidebar plus the workspace's 720-point floor) — a portrait
  tablet, a narrow desktop window, the web build — the app switches to the
  one-screen layout, and back to sidebar-beside-workspace when widened or
  rotated. The mode follows the window width live. In the wide layout the
  sidebar gives way before the workspace: dragging its edge stops at the
  window minus 720 points, so the tabs and panes are never squeezed.
- **The phone never resizes the desktop's terminal.** A terminal has one
  grid size in herdr-core, shared by every viewer. The desktop is the size
  leader; the phone attaches at the core's current size and follows the
  core's `size` events — so opening or closing anything on the phone (the
  list, the keyboard, its own text size) never changes the terminal's width
  on the desktop.
- **Pan instead of shrink.** The phone draws the core's whole grid at the
  user's text size; a finger drag pans right/down over it (a large desktop
  terminal stays readable on a small screen). A fixed key bar under the
  grid sends Esc, Tab, ^C, ^D, ^L and the arrows without needing the
  software keyboard, and stays put while the grid pans.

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
| `app.go` | the app: the sidebar, header, composer, settings, the watch's round screen |
| `panes.go`, `palette.go` | the tab strip and split-pane tree, the command palette and shortcuts |
| `remote.go` | the relay agent and the LAN endpoint, started at boot |
| `internal/hc/` | herdr-core's protocol: socket discovery, JSON-RPC, the frame codec |
| `internal/herd/` | the app's state as signals; the layout (tabs + splits); the transcript parser; the live attaches; the demo herd |
| `theme.go`, `fonts.go`, `programs.go` | terminal palettes, the embedded font, program names and glyphs |
| `keys.go`, `persist.go` | keys.json overrides; settings and layout persistence |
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
