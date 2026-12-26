package main

// Settings and workspace persistence, in the app's config directory
// (herdr-app's settings.json and personal layouts): Look values and the
// tabs and splits come back after a restart. A demo run or
// HERDR_PERSIST=off touches nothing, so tests and demos stay clean.

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sternelee/herdr-go/internal/herd"

	"github.com/nsgo-dev/nsgo/core"
)

// appConfigDir is NSGo's config directory for this app, set at Root. On
// Android and iOS os.UserConfigDir has no answer, so the app's own
// ConfigDir is the place settings live.
var appConfigDir string
var mobileConfig bool

// setConfigRoot remembers where this platform keeps app settings.
func setConfigRoot(cx *core.Scope) {
	if d := cx.ConfigDir(); d != "" {
		appConfigDir = filepath.Join(d, "herdrgo")
	}
	switch cx.Env().OS() {
	case core.OSAndroid, core.OSIOS:
		mobileConfig = true
	}
}

// configDir is the app's own config directory: $HERDR_CONFIG_DIR when set,
// else <config>/herdrgo on desktops and NSGo's ConfigDir on phones.
func configDir() string {
	if d := os.Getenv("HERDR_CONFIG_DIR"); d != "" {
		return d
	}
	if mobileConfig && appConfigDir != "" {
		return appConfigDir
	}
	if d, err := os.UserConfigDir(); err == nil && d != "" {
		return filepath.Join(d, "herdrgo")
	}
	return appConfigDir
}

// persistOn reports whether this run reads and writes the config files.
func persistOn() bool {
	if os.Getenv("HERDR_PERSIST") == "off" {
		return false
	}
	if os.Getenv("HERDR_DEMO") == "1" {
		return false
	}
	return configDir() != ""
}

// lookSettings are the persisted Look preferences. Scale is the older
// shared text size; loadSettings migrates it to TerminalScale.
type lookSettings struct {
	Theme         string  `json:"theme,omitempty"`
	Scale         float32 `json:"scale,omitempty"`
	TerminalScale float32 `json:"terminal_scale,omitempty"`
	ChatScale     float32 `json:"chat_scale,omitempty"`
	LineHeight    float32 `json:"line_height,omitempty"`
	CellWidth     float32 `json:"cell_width,omitempty"`
	TerminalFont  *string `json:"terminal_font,omitempty"`
	ChatFont      *string `json:"chat_font,omitempty"`
	SidebarMode   string  `json:"sidebar_mode,omitempty"`
	RelayURL      string  `json:"relay_url,omitempty"`
	RelayOn       bool    `json:"relay_on,omitempty"`
	// PhoneLink is the desktop link this app dials as a phone
	// (wss://relay/c/<code>/nano or a LAN ws:// address).
	PhoneLink string `json:"phone_link,omitempty"`
}

func loadSettings() lookSettings {
	var s lookSettings
	if !persistOn() {
		return s
	}
	b, err := os.ReadFile(filepath.Join(configDir(), "settings.json"))
	if err != nil {
		return s
	}
	_ = json.Unmarshal(b, &s)
	if s.TerminalScale == 0 && s.Scale > 0 {
		s.TerminalScale = s.Scale
	}
	s.Scale = 0
	s.RelayURL = normalizeRelayURL(s.RelayURL)
	return s
}

func saveSettings(s lookSettings) {
	if !persistOn() {
		return
	}
	path := filepath.Join(configDir(), "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	if b, err := json.MarshalIndent(s, "", "  "); err == nil {
		_ = os.WriteFile(path, b, 0o600)
	}
}

// --- layout persistence ---

type layoutFile struct {
	Active int       `json:"active"`
	Tabs   []tabFile `json:"tabs"`
}

type tabFile struct {
	ID      string    `json:"id"`
	SpaceID string    `json:"space_id,omitempty"`
	Title   string    `json:"title,omitempty"`
	Focus   string    `json:"focus,omitempty"`
	Zoom    string    `json:"zoom,omitempty"`
	Root    *nodeFile `json:"root"`
}

type nodeFile struct {
	Pane     *paneFile `json:"pane,omitempty"`
	Vertical bool      `json:"vertical,omitempty"`
	Ratio    float32   `json:"ratio,omitempty"`
	A        *nodeFile `json:"a,omitempty"`
	B        *nodeFile `json:"b,omitempty"`
}

type paneFile struct {
	ID      string `json:"id"`
	Address string `json:"address,omitempty"`
	Chat    bool   `json:"chat,omitempty"`
}

func nodeToFile(n *herd.Node) *nodeFile {
	if n == nil {
		return nil
	}
	if n.Pane != nil {
		return &nodeFile{Pane: &paneFile{ID: n.Pane.ID, Address: n.Pane.Address, Chat: n.Pane.Chat}}
	}
	return &nodeFile{Vertical: n.Vertical, Ratio: n.Ratio, A: nodeToFile(n.A), B: nodeToFile(n.B)}
}

func nodeFromFile(n *nodeFile, freshID func() string) *herd.Node {
	if n == nil {
		return nil
	}
	id := freshID()
	if n.Pane != nil {
		p := &herd.Pane{ID: freshID(), Address: n.Pane.Address, Chat: n.Pane.Chat}
		return &herd.Node{ID: id, Pane: p}
	}
	return &herd.Node{ID: id, Vertical: n.Vertical, Ratio: n.Ratio,
		A: nodeFromFile(n.A, freshID), B: nodeFromFile(n.B, freshID)}
}

// snapshotLayout turns the layout into its saved form.
func snapshotLayout(l *herd.Layout) layoutFile {
	out := layoutFile{Active: l.Active}
	for _, t := range l.Tabs {
		tf := tabFile{ID: t.ID, SpaceID: t.SpaceID, Title: t.Title, Focus: t.Focus, Zoom: t.Zoom, Root: nodeToFile(t.Root)}
		// Focus and zoom name panes; find their fresh IDs by walking the
		// tree in the same order on restore, so store addresses instead.
		tf.Focus = focusAddress(t)
		if t.Zoom != "" {
			if _, p := herd.FindPane(t, t.Zoom); p != nil {
				tf.Zoom = p.Address
			}
		}
		out.Tabs = append(out.Tabs, tf)
	}
	return out
}

// focusAddress is the focused pane's address ("" for none).
func focusAddress(t *herd.Tab) string {
	if _, p := herd.FindPane(t, t.Focus); p != nil {
		return p.Address
	}
	return ""
}

func saveLayout(l *herd.Layout) {
	if !persistOn() || l == nil {
		return
	}
	path := filepath.Join(configDir(), "layout.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	if b, err := json.MarshalIndent(snapshotLayout(l), "", "  "); err == nil {
		_ = os.WriteFile(path, b, 0o600)
	}
}

// loadTabs reads the saved workspace into herd tabs (nil when none or
// broken). Focus and zoom are matched by pane address.
func loadTabs() ([]*herd.Tab, int) {
	if !persistOn() {
		return nil, 0
	}
	b, err := os.ReadFile(filepath.Join(configDir(), "layout.json"))
	if err != nil {
		return nil, 0
	}
	var lf layoutFile
	if json.Unmarshal(b, &lf) != nil || len(lf.Tabs) == 0 {
		return nil, 0
	}
	// Fresh node IDs keep clear of the layout's own counter.
	next := 5000
	freshID := func() string {
		next++
		return "n" + itoaSafe(next)
	}
	// Keep saved tab IDs, and give a fresh ID to a legacy entry that
	// predates ID persistence, so the shared document never sees an empty
	// tab ID.
	reserved := map[string]bool{}
	for _, tf := range lf.Tabs {
		if tf.ID != "" {
			reserved[tf.ID] = true
		}
	}
	used := map[string]bool{}
	nextTabID := func() string {
		for {
			next++
			id := "tab" + itoaSafe(next)
			if !reserved[id] && !used[id] {
				return id
			}
		}
	}
	var tabs []*herd.Tab
	for _, tf := range lf.Tabs {
		root := nodeFromFile(tf.Root, freshID)
		if root == nil {
			continue
		}
		id := tf.ID
		if id == "" || used[id] {
			id = nextTabID()
		}
		used[id] = true
		t := &herd.Tab{ID: id, SpaceID: tf.SpaceID, Title: tf.Title, Root: root}
		// Focus and zoom were saved as addresses.
		var panes []*herd.Pane
		var walkPanes func(n *herd.Node)
		walkPanes = func(n *herd.Node) {
			if n == nil {
				return
			}
			if n.Pane != nil {
				panes = append(panes, n.Pane)
				return
			}
			walkPanes(n.A)
			walkPanes(n.B)
		}
		walkPanes(root)
		for _, p := range panes {
			if p.Address != "" && p.Address == tf.Focus {
				t.Focus = p.ID
			}
			if p.Address != "" && p.Address == tf.Zoom {
				t.Zoom = p.ID
			}
		}
		if t.Focus == "" && len(panes) > 0 {
			t.Focus = panes[0].ID
		}
		tabs = append(tabs, t)
	}
	if len(tabs) == 0 {
		return nil, 0
	}
	active := lf.Active
	if active < 0 || active >= len(tabs) {
		active = 0
	}
	return tabs, active
}

func itoaSafe(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// lookSettingsFromSignals snapshots every looked-up setting into the
// persisted form.
func lookSettingsFromSignals(theme *core.Signal[string],
	termScale, chatScale, lineH, cellW *core.Signal[float32],
	termFont, chatFont *core.Signal[string], sidebarMode *core.Signal[string],
	relayURL *core.Signal[string], relayOn *core.Signal[bool], phoneLink *core.Signal[string]) lookSettings {
	tf, cf := termFont.Get(), chatFont.Get()
	pl := ""
	if phoneLink != nil {
		pl = strings.TrimSpace(phoneLink.Get())
	}
	return lookSettings{
		Theme:         theme.Get(),
		TerminalScale: termScale.Get(),
		ChatScale:     chatScale.Get(),
		LineHeight:    lineH.Get(),
		CellWidth:     cellW.Get(),
		TerminalFont:  &tf,
		ChatFont:      &cf,
		SidebarMode:   sidebarMode.Get(),
		RelayURL:      normalizeRelayURL(relayURL.Get()),
		RelayOn:       relayOn.Get(),
		PhoneLink:     pl,
	}
}

// persistWorkspace watches the layout and Look settings: the layout saves
// throttled (600 ms after a change), settings on change.
func persistWorkspace(cx *core.Scope, store *herd.Store, theme *core.Signal[string],
	termScale, chatScale, lineH, cellW *core.Signal[float32],
	termFont, chatFont *core.Signal[string], sidebarMode *core.Signal[string],
	relayURL *core.Signal[string], relayOn *core.Signal[bool], phoneLink *core.Signal[string]) {
	if !persistOn() {
		return
	}
	var saveTimer *core.Signal[int]
	saveTimer = core.NewSignal(cx, 0)
	armed := false
	core.Watch(cx, func() int { return store.Layout.Version.Get() }, func(int) {
		if armed {
			return
		}
		armed = true
		saveTimer.Update(func(n int) int { return n + 1 })
		cx.AfterFunc(600*time.Millisecond, func() {
			cx.Post(func() {
				armed = false
				saveLayout(store.Layout)
			})
		})
	})
	core.Watch(cx, func() int {
		h := fnv.New32a()
		link := ""
		if phoneLink != nil {
			link = phoneLink.Get()
		}
		_, _ = h.Write([]byte(fmt.Sprintf("%s|%g|%g|%g|%g|%s|%s|%s|%s|%t|%s",
			theme.Get(), termScale.Get(), chatScale.Get(), lineH.Get(), cellW.Get(),
			termFont.Get(), chatFont.Get(), sidebarMode.Get(), relayURL.Get(), relayOn.Get(), link)))
		return int(h.Sum32())
	}, func(int) {
		saveSettings(lookSettingsFromSignals(theme, termScale, chatScale, lineH, cellW,
			termFont, chatFont, sidebarMode, relayURL, relayOn, phoneLink))
	})
}
