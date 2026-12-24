package main

// Custom keys: a keys.json in the app's config directory overrides any
// shortcut by action name (herdr-app's keys.json), e.g.
//
//	{"palette": "mod+shift+p", "newtab": "mod+t", "splitRight": "mod+d"}

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// keyActions lists every bindable action and its default shortcut.
func keyActions() map[string]string {
	out := map[string]string{}
	for name := range shortcutDefs() {
		out[name] = shortcutKey(name)
	}
	out["nextTab"] = "ctrl+tab"
	out["prevTab"] = "ctrl+shift+tab"
	out["paletteAlt"] = "mod+p"
	for i := 0; i < 9; i++ {
		out["tab"+index2str(i+1)] = "mod+" + index2str(i+1)
	}
	return out
}

// keyOverrides holds the user's bindings from keys.json, loaded at Root.
var keyOverrides = map[string]string{}

// loadKeyOverrides reads keys.json; missing or broken files leave the
// defaults.
func loadKeyOverrides() map[string]string {
	out := map[string]string{}
	path := filepath.Join(configDir(), "keys.json")
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var raw map[string]string
	if json.Unmarshal(b, &raw) != nil {
		return out
	}
	known := keyActions()
	for action, key := range raw {
		if _, ok := known[action]; !ok {
			continue // unknown actions are ignored, not fatal
		}
		if key == "" {
			continue
		}
		out[action] = key
	}
	return out
}

// boundKey is an action's key: the user's override when set, else the
// platform default.
func boundKey(action string) string {
	if k, ok := keyOverrides[action]; ok {
		return k
	}
	if action == "nextTab" {
		return "ctrl+tab"
	}
	if action == "prevTab" {
		return "ctrl+shift+tab"
	}
	if action == "paletteAlt" {
		return "mod+p"
	}
	if len(action) == 4 && action[:3] == "tab" && action[3] >= '1' && action[3] <= '9' {
		return "mod+" + action[3:]
	}
	return shortcutKey(action)
}

// boundLabel is the palette's label for an action's shortcut.
func boundLabel(action string) string {
	if k, ok := keyOverrides[action]; ok {
		return k
	}
	if action == "nextTab" {
		return "Ctrl+Tab"
	}
	if action == "prevTab" {
		return "Ctrl+Shift+Tab"
	}
	return shortcutLabel(action)
}
