package main

// herdr-core: what HerdrGo is a window onto. This section of Settings
// says whether it is here and how to get it: installed and running,
// installed but not started, or not installed at all.

import (
	"os/exec"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"sternelee/herdr-go/internal/hc"
	"sternelee/herdr-go/internal/herd"
)

type coreInstall struct {
	herdr, hcPath string
	running       bool
	copied        *core.Signal[bool]
	failed        *core.Signal[string]
}

var coreInstallState *coreInstall

func coreInstallOf(cx *core.Scope) *coreInstall {
	if coreInstallState != nil {
		return coreInstallState
	}
	coreInstallState = &coreInstall{
		copied: core.NewSignal(cx, false),
		failed: core.NewSignal(cx, ""),
	}
	coreInstallState.herdr = herdrPath("herdr")
	coreInstallState.hcPath = hc.FindHc()
	return coreInstallState
}

func herdrPath(name string) string {
	p, _ := exec.LookPath(name)
	return p
}

// coreSetupSection tells whether herdr-core is installed, and gives the
// command to install it (the official installer) or start it.
func coreSetupSection(cx *core.Scope, store *herd.Store) []core.Node {
	st := coreInstallOf(cx)
	c := ui.ColorsOf(cx)
	var nodes []core.Node
	nodes = append(nodes, core.Text{Content: "herdr-core", Style: core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: c.Text()}})
	if st.herdr == "" && st.hcPath == "" {
		nodes = append(nodes,
			core.Text{Content: "herdr-core is not installed on this machine. HerdrGo shows its demo herd until it is installed.", Style: core.Style{FontSize: 12, Color: c.Muted()}},
			core.Text{Content: installCommand(), Style: core.Style{FontFamily: ui.Mono, FontSize: 12, Color: c.Text(), Background: c.Inset(), Padding: core.Symmetric(8, 10), CornerRadius: 6}, Selectable: core.SelectableOn},
			hStack(core.Style{Gap: 8, AlignItems: core.AlignCenter}, []core.Node{
				ui.Button{Text: "Copy install command", Icon: lucide.Copy, Variant: ui.ButtonSecondary, TestID: "core-copy-install",
					OnPress: func() { copyInstall(cx, st) }},
				core.Dynamic(func(cx *core.Scope) core.Node {
					if st.copied.Get() {
						return core.Text{Content: "Copied", Style: core.Style{FontSize: 12, Color: c.Up()}, TestID: "core-install-copied"}
					}
					if st.failed.Get() != "" {
						return core.Text{Content: st.failed.Get(), Style: core.Style{FontSize: 12, Color: c.Danger()}, TestID: "core-install-failed"}
					}
					return core.View{}
				}),
			}),
		)
		return nodes
	}
	// Installed: say so, and offer to start it when it is not running.
	nodes = append(nodes,
		core.Text{Content: "Installed at " + st.hcPath, Style: core.Style{FontSize: 12, Color: c.Muted()}},
	)
	if store.Conn.Get() == herd.ConnOff {
		nodes = append(nodes,
			core.Text{Content: "Not running. Start it in a terminal with `herdr` (or `herdr-core`), then come back and reconnect.", Style: core.Style{FontSize: 12, Color: c.Muted()}},
			hStack(core.Style{Gap: 8, AlignItems: core.AlignCenter}, []core.Node{
				ui.Button{Text: "Reconnect", Icon: lucide.RefreshCw, Variant: ui.ButtonPrimary, TestID: "core-reconnect",
					OnPress: func() { store.Connect() }},
				ui.Button{Text: "Copy start command", Icon: lucide.Copy, Variant: ui.ButtonSecondary, TestID: "core-copy-start",
					OnPress: func() { copyText(cx, st, "herdr") }},
				core.Dynamic(func(cx *core.Scope) core.Node {
					if st.copied.Get() {
						return core.Text{Content: "Copied", Style: core.Style{FontSize: 12, Color: c.Up()}, TestID: "core-start-copied"}
					}
					return core.View{}
				}),
			}),
		)
	} else {
		nodes = append(nodes, core.Text{Content: "Running.", Style: core.Style{FontSize: 12, Color: c.Up()}})
	}
	return nodes
}

func installCommand() string {
	return "curl -fsSL https://herdr.dev/install.sh | sh"
}

func copyInstall(cx *core.Scope, st *coreInstall) { copyText(cx, st, installCommand()) }

// copyText copies a command to the clipboard and says so for a moment.
func copyText(cx *core.Scope, st *coreInstall, text string) {
	cx.SetClipboard(text)
	st.copied.Set(true)
	cx.AfterFunc(2*time.Second, func() { st.copied.Set(false) })
}
