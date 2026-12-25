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

	"github.com/nsgo-dev/nsgo/core"

	"sternelee/herdr-go/internal/relay"
)

var (
	remoteMu     sync.Mutex
	remoteCancel context.CancelFunc
	remoteLAN    *relay.LAN
)

// startRemote turns on the relay agent and the LAN endpoint against
// relayURL. It does nothing without a server address: relay sync is opt-in.
func startRemote(relayURL string) {
	relayURL = strings.TrimSpace(relayURL)
	if relayURL == "" {
		return
	}
	if relayEnv("HERDR_RELAY") && relayEnv("HERDR_LAN") {
		return
	}
	stopRemote()
	pairing, err := relay.Load()
	if err != nil {
		log.Printf("relay: %v", err)
		return
	}
	if pairing.Code == "" {
		return
	}
	pairing.Relay = relayURL
	if err := relay.Save(pairing); err != nil {
		log.Printf("relay: save pairing: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	remoteMu.Lock()
	remoteCancel = cancel
	remoteMu.Unlock()
	if lanAddr := lanEndpoint(); lanAddr != "" {
		lan := &relay.LAN{Code: pairing.Code, Dial: relay.DialCore}
		if err := lan.Start(lanAddr); err != nil {
			log.Printf("relay: lan endpoint: %v", err)
		} else {
			remoteMu.Lock()
			remoteLAN = lan
			remoteMu.Unlock()
			log.Printf("relay: lan endpoint on ws://%s", lan.Addr())
		}
	}
	if off := relayEnv("HERDR_RELAY"); off {
		return
	}
	agent := &relay.Agent{Pairing: pairing}
	go func() {
		if err := agent.Run(ctx); err != nil {
			log.Printf("relay: agent: %v", err)
		}
	}()
	log.Printf("relay: agent dialing %s; phone link %s", pairing.Relay, relay.Link(pairing))
}

// stopRemote stops the relay agent and the LAN endpoint startRemote ran.
func stopRemote() {
	remoteMu.Lock()
	cancel, lan := remoteCancel, remoteLAN
	remoteCancel, remoteLAN = nil, nil
	remoteMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if lan != nil {
		lan.Stop()
	}
}

// setRelay turns relay sync on or off. Turning it on needs a server
// address: without one the toggle stays off.
func setRelay(url *core.Signal[string], on *core.Signal[bool], link *core.Signal[string], want bool) {
	if want && strings.TrimSpace(url.Get()) == "" {
		on.Set(false)
		link.Set("")
		return
	}
	on.Set(want)
	if !want {
		stopRemote()
		link.Set("")
		return
	}
	u := strings.TrimSpace(url.Get())
	url.Set(u)
	if p, err := relay.Load(); err == nil {
		p.Relay = u
		_ = relay.Save(p)
		link.Set(relay.Link(p))
	}
	go startRemote(u)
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
