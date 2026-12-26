package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"sternelee/herdr-go/internal/relay"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// fakeRemoteStats records what the controller starts and stops; the fake
// agent never dials anything.
type fakeRemoteStats struct {
	mu        sync.Mutex
	created   int
	runs      int
	stops     int
	lanStarts int
	lanStops  int
	pairings  []relay.Pairing
}

func (s *fakeRemoteStats) get() (created, runs, stops, lanStarts, lanStops int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.created, s.runs, s.stops, s.lanStarts, s.lanStops
}

type fakeRemoteAgent struct{ stats *fakeRemoteStats }

func (a *fakeRemoteAgent) Run(ctx context.Context) error {
	a.stats.mu.Lock()
	a.stats.runs++
	a.stats.mu.Unlock()
	<-ctx.Done()
	return nil
}

func (a *fakeRemoteAgent) Stop() {
	a.stats.mu.Lock()
	a.stats.stops++
	a.stats.mu.Unlock()
}

type fakeRemoteLAN struct {
	stats *fakeRemoteStats
	addr  string
}

func (l *fakeRemoteLAN) Stop() {
	l.stats.mu.Lock()
	l.stats.lanStops++
	l.stats.mu.Unlock()
}

func (l *fakeRemoteLAN) Addr() string { return l.addr }

func fakeRemoteDeps(rc *remoteCtl, stats *fakeRemoteStats) {
	rc.loadPairing = func() (relay.Pairing, error) {
		return relay.Pairing{Code: "test-code", Relay: "wss://default.example.test", Token: "tok"}, nil
	}
	rc.savePairing = func(relay.Pairing) error { return nil }
	rc.startLAN = func(addr, code string) (lanRunner, error) {
		stats.mu.Lock()
		stats.lanStarts++
		stats.mu.Unlock()
		return &fakeRemoteLAN{stats: stats, addr: "127.0.0.1:0"}, nil
	}
	rc.newAgent = func(p relay.Pairing) runner {
		stats.mu.Lock()
		stats.created++
		stats.pairings = append(stats.pairings, p)
		stats.mu.Unlock()
		return &fakeRemoteAgent{stats: stats}
	}
}

func newFakeRemoteCtl(t *testing.T) (*remoteCtl, *fakeRemoteStats) {
	t.Helper()
	t.Setenv("HERDR_RELAY", "on")
	t.Setenv("HERDR_LAN", "on")
	stats := &fakeRemoteStats{}
	rc := newRemoteCtl()
	fakeRemoteDeps(rc, stats)
	return rc, stats
}

func waitRemoteRuns(t *testing.T, stats *fakeRemoteStats, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, runs, _, _, _ := stats.get()
		if runs >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake agent runs = %d, want %d", runs, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Relay sync only runs with a valid server address and the switch on.
func TestRemoteCtlOptIn(t *testing.T) {
	rc, stats := newFakeRemoteCtl(t)
	rc.Sync("", false)
	rc.Sync("wss://relay.example.test", false)
	rc.Sync("", true)
	rc.Sync("http://not-a-relay", true)
	rc.Sync("nonsense", true)
	if created, _, stops, lanStarts, _ := stats.get(); created != 0 || stops != 0 || lanStarts != 0 {
		t.Fatalf("opt-out started %d agents / %d lans", created, lanStarts)
	}
}

// Enabling starts one agent against the configured URL (overriding
// relay.json's default), repeated Sync is a no-op, disabling stops it, and
// enabling again uses a fresh agent.
func TestRemoteCtlStartsOnceAndStops(t *testing.T) {
	rc, stats := newFakeRemoteCtl(t)
	var gotLink string
	rc.onLink = func(v string) {
		stats.mu.Lock()
		gotLink = v
		stats.mu.Unlock()
	}
	rc.Sync("wss://relay.example.test/", true)
	waitRemoteRuns(t, stats, 1)
	created, _, stops, lanStarts, _ := stats.get()
	if created != 1 || lanStarts != 1 {
		t.Fatalf("start: created=%d lanStarts=%d, want 1/1", created, lanStarts)
	}
	stats.mu.Lock()
	pair := stats.pairings[0]
	link := gotLink
	stats.mu.Unlock()
	if pair.Relay != "wss://relay.example.test" || pair.Code != "test-code" || pair.Token != "tok" {
		t.Fatalf("pairing = %+v, want settings URL with loaded code/token", pair)
	}
	if link != "wss://relay.example.test/c/test-code/nano" {
		t.Fatalf("link = %q", link)
	}

	// Idempotent: same URL while running starts no second agent.
	rc.Sync("wss://relay.example.test", true)
	rc.Sync("wss://relay.example.test/", true)
	if created, _, stops, lanStarts, _ := stats.get(); created != 1 || stops != 0 || lanStarts != 1 {
		t.Fatalf("repeat Sync: created=%d stops=%d lanStarts=%d, want 1/0/1", created, stops, lanStarts)
	}

	rc.Sync("wss://relay.example.test", false)
	created, _, stops, lanStarts, lanStops := stats.get()
	if created != 1 || stops != 1 || lanStarts != 1 || lanStops != 1 {
		t.Fatalf("stop: created=%d stops=%d lan %d/%d, want 1/1/1/1", created, stops, lanStarts, lanStops)
	}
	if rc.running {
		t.Fatal("controller still running after Sync(off)")
	}
	// Turning it back on creates a new agent, still one at a time.
	rc.Sync("wss://relay.example.test", true)
	waitRemoteRuns(t, stats, 2)
	if created, _, _, lanStarts, _ := stats.get(); created != 2 || lanStarts != 2 {
		t.Fatalf("re-enable: created=%d lanStarts=%d, want 2/2", created, lanStarts)
	}
	rc.Stop()
	rc.Stop()
	if created, _, stops, _, lanStops := stats.get(); created != 2 || stops != 2 || lanStops != 2 {
		t.Fatalf("Stop twice: created=%d stops=%d lanStops=%d, want 2/2/2", created, stops, lanStops)
	}
}

// Concurrent Sync calls for the same URL never start two agents.
func TestRemoteCtlConcurrentSyncIdempotent(t *testing.T) {
	rc, stats := newFakeRemoteCtl(t)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rc.Sync("wss://relay.example.test", true)
		}()
	}
	wg.Wait()
	waitRemoteRuns(t, stats, 1)
	if created, _, _, lanStarts, _ := stats.get(); created != 1 || lanStarts != 1 {
		t.Fatalf("concurrent Sync created %d agents / %d lans, want 1/1", created, lanStarts)
	}
	rc.Stop()
}

// installRootRemote makes Root use a fake remote controller and returns
// every controller it creates.
func installRootRemote(t *testing.T) (*fakeRemoteStats, func() []*remoteCtl) {
	t.Helper()
	old := makeRemoteCtl
	stats := &fakeRemoteStats{}
	var mu sync.Mutex
	var ctls []*remoteCtl
	makeRemoteCtl = func() *remoteCtl {
		rc := newRemoteCtl()
		fakeRemoteDeps(rc, stats)
		mu.Lock()
		ctls = append(ctls, rc)
		mu.Unlock()
		return rc
	}
	t.Cleanup(func() {
		makeRemoteCtl = old
		mu.Lock()
		list := append([]*remoteCtl(nil), ctls...)
		mu.Unlock()
		for _, rc := range list {
			rc.Stop()
		}
	})
	return stats, func() []*remoteCtl {
		mu.Lock()
		defer mu.Unlock()
		return append([]*remoteCtl(nil), ctls...)
	}
}

func startRelayUI(t *testing.T, persist bool, dir string) *nsgotest.App {
	t.Helper()
	t.Setenv("HERDR_RELAY", "on")
	t.Setenv("HERDR_LAN", "on")
	if persist {
		t.Setenv("HERDR_DEMO", "")
		t.Setenv("HERDR_PERSIST", "on")
		t.Setenv("HERDR_CONFIG_DIR", dir)
		t.Setenv("HC_SOCKET", filepath.Join(dir, "absent.sock"))
	} else {
		t.Setenv("HERDR_DEMO", "1")
		t.Setenv("HERDR_PERSIST", "off")
	}
	return nsgotest.Start(t, Root)
}

// No relay_url saved means no agent or LAN endpoint at startup.
func TestRelayDefaultsOff(t *testing.T) {
	stats, _ := installRootRemote(t)
	dir := t.TempDir()
	startRelayUI(t, true, dir)
	if created, _, _, lanStarts, _ := stats.get(); created != 0 || lanStarts != 0 {
		t.Fatalf("default startup created %d agents / %d LANs, want none", created, lanStarts)
	}
}

// A relay_url alone with RelayOn=false does not start anything.
func TestRelayUrlWithoutOnDoesNotStart(t *testing.T) {
	stats, _ := installRootRemote(t)
	dir := t.TempDir()
	raw := `{"relay_url":"wss://relay.example.test","relay_on":false}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	startRelayUI(t, true, dir)
	if created, _, _, lanStarts, _ := stats.get(); created != 0 || lanStarts != 0 {
		t.Fatalf("RelayOn=false created %d agents / %d LANs, want none", created, lanStarts)
	}
}

// relaySection scrolls the Settings dialog to its Relay section: the
// desktop-link section above it pushes relay controls below the fold on a
// phone-sized window.
func relaySection(app *nsgotest.App) {
	app.Settle()
	app.ScrollIntoView("id:relay-toggle")
	app.Settle()
}

// The empty URL disables the button; a valid URL turns relay sync on with
// one agent, clicking again stops it, and an invalid URL never starts.
func TestRelaySettingsToggle(t *testing.T) {
	stats, getCtls := installRootRemote(t)
	dir := t.TempDir()
	app := startRelayUI(t, false, dir)
	app.Press("id:settings-button")
	relaySection(app)
	if !app.Find("id:relay-toggle").Props.Disabled {
		t.Fatal("relay toggle should be disabled while the URL is empty")
	}
	if got := app.Find("id:relay-status").Text; got != "Off — Set a server address" {
		t.Fatalf("empty status = %q", got)
	}
	if created, _, _, _, _ := stats.get(); created != 0 {
		t.Fatal("empty URL started an agent")
	}

	// Invalid address: shown as invalid and pressing does not start.
	app.Type("id:relay-url", "http://bad.example.test")
	app.Settle()
	if got := app.Find("id:relay-status").Text; !containsFold(got, "invalid") {
		t.Fatalf("invalid status = %q", got)
	}
	app.Press("id:relay-toggle")
	app.Settle()
	if created, _, _, _, _ := stats.get(); created != 0 {
		t.Fatal("invalid URL started an agent")
	}

	// Valid address: enable starts one agent.
	app.Clear("id:relay-url")
	app.Type("id:relay-url", "wss://relay.example.test")
	app.Settle()
	app.Press("id:relay-toggle")
	app.Settle()
	waitRemoteRuns(t, stats, 1)
	if created, _, stops, lanStarts, _ := stats.get(); created != 1 || stops != 0 || lanStarts != 1 {
		t.Fatalf("enable: created=%d stops=%d lanStarts=%d, want 1/0/1", created, stops, lanStarts)
	}
	if !app.Exists("text:Disable relay") {
		t.Fatal("toggle button does not read Disable relay while on")
	}
	if app.Exists("text:Enable relay") {
		t.Fatal("toggle button still reads Enable relay while on")
	}
	if got := app.Find("id:relay-status").Text; !containsFold(got, "on") || !containsFold(got, "wss://relay.example.test") {
		t.Fatalf("on status = %q", got)
	}

	// Idempotent repeat Sync on the same URL creates no second agent.
	if ctls := getCtls(); len(ctls) == 1 {
		ctls[0].Sync("wss://relay.example.test", true)
	}
	if created, _, _, lanStarts, _ := stats.get(); created != 1 || lanStarts != 1 {
		t.Fatalf("repeat Sync created %d agents / %d LANs, want 1/1", created, lanStarts)
	}

	// Clicking again stops the agent.
	app.Press("id:relay-toggle")
	app.Settle()
	if created, _, stops, _, lanStops := stats.get(); created != 1 || stops != 1 || lanStops != 1 {
		t.Fatalf("disable: created=%d stops=%d lanStops=%d, want 1/1/1", created, stops, lanStops)
	}
	if !app.Exists("text:Enable relay") {
		t.Fatal("toggle button does not read Enable relay after disable")
	}
	if got := app.Find("id:relay-status").Text; got != "Off" {
		t.Fatalf("off status = %q, want Off", got)
	}
}

// Relay settings survive a restart and RelayOn=true starts the agent on
// startup with the saved URL.
func TestRelaySettingsPersistAndRestart(t *testing.T) {
	stats, getCtls := installRootRemote(t)
	dir := t.TempDir()
	app := startRelayUI(t, true, dir)
	app.Press("id:settings-button")
	relaySection(app)
	app.Type("id:relay-url", "wss://relay.example.test/")
	app.Settle()
	app.Press("id:relay-toggle")
	app.Settle()
	waitRemoteRuns(t, stats, 1)

	// settings.json holds the normalized URL and RelayOn.
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("settings.json not written: %v", err)
	}
	var file struct {
		RelayURL string `json:"relay_url"`
		RelayOn  bool   `json:"relay_on"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatalf("settings.json %s: %v", b, err)
	}
	if file.RelayURL != "wss://relay.example.test" || !file.RelayOn {
		t.Fatalf("settings.json relay = %q/%v, want wss://relay.example.test/true", file.RelayURL, file.RelayOn)
	}
	// Leave the first controller stopped before the restart phase.
	if ctls := getCtls(); len(ctls) == 1 {
		ctls[0].Stop()
	}
	stats.mu.Lock()
	stats.created, stats.runs, stats.stops = 0, 0, 0
	stats.lanStarts, stats.lanStops = 0, 0
	stats.pairings = nil
	stats.mu.Unlock()

	// A new Root (restart) loads settings.json and auto-starts once.
	startRelayUI(t, true, dir)
	waitRemoteRuns(t, stats, 1)
	if created, _, _, lanStarts, _ := stats.get(); created != 1 || lanStarts != 1 {
		t.Fatalf("restart auto-start created %d agents / %d LANs, want 1/1", created, lanStarts)
	}
	stats.mu.Lock()
	pair := stats.pairings[0]
	stats.mu.Unlock()
	if pair.Relay != "wss://relay.example.test" {
		t.Fatalf("restart pairing relay = %q", pair.Relay)
	}
}

// Old settings.json without relay fields loads as relay off, and load
// trims whitespace and trailing slashes from relay_url.
func TestRelaySettingsLoadCompat(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_CONFIG_DIR", dir)
	t.Setenv("HERDR_PERSIST", "on")
	t.Setenv("HERDR_DEMO", "")
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"theme":"Nord"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := loadSettings()
	if got.RelayURL != "" || got.RelayOn {
		t.Fatalf("legacy settings relay = %q/%v, want off", got.RelayURL, got.RelayOn)
	}
	raw := `{"relay_url":"  wss://relay.example.test/  ","relay_on":true}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	got = loadSettings()
	if got.RelayURL != "wss://relay.example.test" || !got.RelayOn {
		t.Fatalf("normalized relay = %q/%v", got.RelayURL, got.RelayOn)
	}
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}
