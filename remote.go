package main

// The remote side of the app: the relay agent and the LAN endpoint, so a
// phone, a tablet, a HarmonyOS device or a watch can open the same herd.

import (
	"context"
	"log"
	"os"
	"strings"

	"sternelee/herdr-go/internal/relay"
)

// startRemote turns on the relay agent and the LAN endpoint. HERDR_RELAY=off
// turns the agent off; the LAN endpoint serves unless HERDR_LAN=off.
func startRemote() {
	pairing, err := relay.Load()
	if err != nil {
		log.Printf("relay: %v", err)
		return
	}
	if pairing.Code == "" {
		return
	}
	if lanAddr := lanEndpoint(); lanAddr != "" {
		lan := &relay.LAN{Code: pairing.Code, Dial: relay.DialCore}
		if err := lan.Start(lanAddr); err != nil {
			log.Printf("relay: lan endpoint: %v", err)
		} else {
			log.Printf("relay: lan endpoint on ws://%s", lan.Addr())
		}
	}
	if lanEndpointOff() {
		return
	}
	if off := relayEnv("HERDR_RELAY"); off {
		return
	}
	agent := &relay.Agent{Pairing: pairing}
	go func() {
		if err := agent.Run(context.Background()); err != nil {
			log.Printf("relay: agent: %v", err)
		}
	}()
	log.Printf("relay: agent dialing %s; phone link %s", pairing.Relay, relay.Link(pairing))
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
