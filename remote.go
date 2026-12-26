package main

// The remote side of the app: the relay agent and the LAN endpoint, so a
// phone, a tablet, a HarmonyOS device or a watch can open the same herd.
// They run only once a relay server is configured and relay sync is turned
// on in Settings; HERDR_RELAY=off / HERDR_LAN=off still turn them off.

import (
	"context"
	"log"
	"os"
	"strings"
	"sync"

	"sternelee/herdr-go/internal/relay"
)

// runner is the part of *relay.Agent the controller drives; tests inject a
// fake to count starts and stops without dialing anything.
type runner interface {
	Run(context.Context) error
	Stop()
}

// lanRunner is the part of *relay.LAN the controller drives.
type lanRunner interface {
	Stop()
	Addr() string
}

// remoteCtl owns the running relay agent and LAN endpoint. All state
// changes go through Sync/Stop under one mutex, so rapid toggles never run
// two agents at once.
type remoteCtl struct {
	mu sync.Mutex

	url     string
	on      bool
	running bool
	cancel  context.CancelFunc
	agent   runner
	lan     lanRunner

	// Injection points (tests replace these; nil means the real
	// relay.Load / relay.Save / relay.Agent / relay.LAN).
	newAgent    func(p relay.Pairing) runner
	loadPairing func() (relay.Pairing, error)
	savePairing func(relay.Pairing) error
	startLAN    func(addr, code string) (lanRunner, error)
	// onLink, when set, receives the phone connect link while sync is on
	// and "" when it turns off.
	onLink func(link string)
}

// newRemoteCtl returns a controller wired to the real relay package.
func newRemoteCtl() *remoteCtl {
	return &remoteCtl{
		newAgent: func(p relay.Pairing) runner {
			return &relay.Agent{Pairing: p}
		},
		loadPairing: relay.Load,
		savePairing: relay.Save,
		startLAN: func(addr, code string) (lanRunner, error) {
			lan := &relay.LAN{Code: code, Dial: relay.DialCore}
			if err := lan.Start(addr); err != nil {
				return nil, err
			}
			return lan, nil
		},
	}
}

// makeRemoteCtl lets tests substitute a controller with a fake agent.
var makeRemoteCtl = newRemoteCtl

func (c *remoteCtl) fillDefaults() {
	if c.newAgent == nil {
		c.newAgent = func(p relay.Pairing) runner { return &relay.Agent{Pairing: p} }
	}
	if c.loadPairing == nil {
		c.loadPairing = relay.Load
	}
	if c.savePairing == nil {
		c.savePairing = relay.Save
	}
	if c.startLAN == nil {
		c.startLAN = func(addr, code string) (lanRunner, error) {
			lan := &relay.LAN{Code: code, Dial: relay.DialCore}
			if err := lan.Start(addr); err != nil {
				return nil, err
			}
			return lan, nil
		}
	}
}

// normalizeRelayURL trims whitespace and trailing slashes from a relay
// server address.
func normalizeRelayURL(s string) string {
	s = strings.TrimSpace(s)
	for strings.HasSuffix(s, "/") {
		if strings.HasSuffix(s, "://") {
			break
		}
		s = strings.TrimSuffix(s, "/")
	}
	return s
}

// validRelayURL reports whether s is a ws:// or wss:// address with a host.
func validRelayURL(s string) bool {
	s = normalizeRelayURL(s)
	if relay.IsPhoneLink(s) {
		// A phone link names a desktop's tunnel (/c/<code>/…), not a
		// relay server this app dials out to.
		return false
	}
	var rest string
	switch {
	case strings.HasPrefix(s, "wss://"):
		rest = strings.TrimPrefix(s, "wss://")
	case strings.HasPrefix(s, "ws://"):
		rest = strings.TrimPrefix(s, "ws://")
	default:
		return false
	}
	return rest != "" && !strings.HasPrefix(rest, "/")
}

// Sync applies the Settings state: it starts the relay agent and LAN
// endpoint only when on and url is a valid server address, stops both when
// off or invalid, and is a no-op when already running for the same url.
func (c *remoteCtl) Sync(url string, on bool) {
	url = normalizeRelayURL(url)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fillDefaults()
	if !on || url == "" || !validRelayURL(url) {
		c.stopLocked()
		return
	}
	if c.running && c.on && c.url == url {
		return
	}
	c.stopLocked()
	c.url, c.on = url, true

	pairing, err := c.loadPairing()
	if err != nil {
		log.Printf("relay: %v", err)
		c.running = false
		return
	}
	if pairing.Code == "" {
		c.running = false
		return
	}
	// The setting overrides relay.json's default server without changing
	// what relay.Load itself returns for an unconfigured pairing.
	pairing.Relay = url
	if c.onLink != nil {
		c.onLink(relay.Link(pairing))
	}
	if c.savePairing != nil {
		if err := c.savePairing(pairing); err != nil {
			log.Printf("relay: save pairing: %v", err)
		}
	}

	if !lanEndpointOff() {
		if lanAddr := lanEndpoint(); lanAddr != "" {
			lan, err := c.startLAN(lanAddr, pairing.Code)
			if err != nil {
				log.Printf("relay: lan endpoint: %v", err)
			} else {
				c.lan = lan
				log.Printf("relay: lan endpoint on ws://%s", lan.Addr())
			}
		}
	}
	if !relayEnv("HERDR_RELAY") {
		ctx, cancel := context.WithCancel(context.Background())
		agent := c.newAgent(pairing)
		c.cancel, c.agent = cancel, agent
		go func() {
			if err := agent.Run(ctx); err != nil {
				log.Printf("relay: agent: %v", err)
			}
		}()
		log.Printf("relay: agent dialing %s; phone link %s", pairing.Relay, relay.Link(pairing))
	}
	c.running = true
}

// Stop stops the running relay agent and LAN endpoint (if any).
func (c *remoteCtl) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fillDefaults()
	c.stopLocked()
}

// stopLocked cancels the agent's context, stops the agent and LAN endpoint
// and clears the controller's state. c.mu is held.
func (c *remoteCtl) stopLocked() {
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	if c.agent != nil {
		c.agent.Stop()
		c.agent = nil
	}
	if c.lan != nil {
		c.lan.Stop()
		c.lan = nil
	}
	c.url, c.on, c.running = "", false, false
	if c.onLink != nil {
		c.onLink("")
	}
}

func lanEndpoint() string {
	if relayEnv("HERDR_LAN") {
		return ""
	}
	return "0.0.0.0:8788"
}

func lanEndpointOff() bool { return relayEnv("HERDR_LAN") }

func relayEnv(name string) bool {
	v, ok := netEnv(name)
	return ok && strings.EqualFold(v, "off")
}

func netEnv(name string) (string, bool) {
	v, ok := os.LookupEnv(name)
	return v, ok
}
