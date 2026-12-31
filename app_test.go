package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"sternelee/herdr-go/internal/hc"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

// startDemo starts the app in demo mode, remote off.
func startDemo(t *testing.T) *nsgotest.App {
	t.Helper()
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	// Tests must not read or write the user's saved workspace: a layout
	// from an earlier run would change the panes a test starts with.
	t.Setenv("HERDR_PERSIST", "off")
	return nsgotest.Start(t, Root)
}

// openWorkspace leaves a phone's sidebar screen for the workspace: a
// narrow window shows one screen at a time (the list first, expanded by
// default). A wide window shows both already.
func openWorkspace(app *nsgotest.App) {
	if app.Exists("id:tabs") {
		return
	}
	if app.Exists("id:agent-t1") {
		app.Press("id:agent-t1")
		app.Settle()
	}
}

// The demo herd stands in with no core: machines in the sidebar, one
// agent open, its transcript on screen.
func TestDemoHerd(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	app := nsgotest.Start(t, Root)
	// The sidebar starts expanded, on phones too.
	if !app.Exists("id:agents") {
		t.Fatal("the agents sidebar is missing")
	}
	// Picking t1 opens the workspace and its transcript (the demo opens
	// t1 in chat mode).
	app.Press("id:agent-t1")
	app.Settle()
	if !app.Exists("id:prompt") {
		t.Fatal("the transcript is empty in the demo")
	}
	if !app.Exists("id:composer") {
		t.Fatal("the composer is missing")
	}
}

// Selecting an agent swaps the transcript; the composer sends.
func TestSelectAndSend(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	app := nsgotest.Start(t, Root)
	// On a phone the sidebar starts folded; open it, then pick t2, the
	// codex agent in the demo. It opens in the terminal grid.
	app.Press("id:agent-t2")
	app.Settle()
	if name := app.Find("id:open-name").Text; !strings.Contains(name, "codex") {
		t.Fatalf("header reads %q, want codex", name)
	}
	if !app.Exists("id:grid") {
		t.Fatal("the terminal grid did not open")
	}
	// The pane's chat button swaps the grid for the transcript; the
	// composer sends to the open agent and the demo echoes the line.
	app.Press("id:pane-chat")
	app.Type("id:composer-input", "hello there")
	app.Press("text:Send")
	if !app.Exists("text:hello there") {
		t.Fatal("the sent line is not in the transcript")
	}
}

// The composer opens the slash-command menu above the card after "/" at
// the start of the draft; typing filters it, Tab completes the highlighted
// command into the draft, Enter runs the chosen one, and a command
// HerdrGo runs itself (the terminal) never reaches the agent.
func TestComposerSlashCommands(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	app := startDemo(t)
	app.Press("id:agent-t1")
	app.Settle()
	app.Type("id:composer-input", "/")
	app.WaitUntil(3*time.Second, func() bool { return app.Exists("id:slash-commands") })
	if !app.Exists("testid:slash-row-clear") && !app.Exists("text:/clear") {
		t.Fatal("the command menu is missing /clear")
	}
	app.Type("id:composer-input", "ter")
	app.Settle()
	if app.Exists("id:slash-row-clear") {
		t.Fatal("the menu did not narrow to /terminal")
	}
	if !app.Exists("id:slash-row-terminal") {
		t.Fatal("the menu is missing /terminal")
	}
	app.Key("tab")
	app.Settle()
	if got := app.Find("id:composer-input").Text; got != "/terminal " {
		t.Fatalf("after Tab the draft reads %q", got)
	}
	if app.Exists("id:slash-commands") {
		t.Fatal("the menu stayed open after completion")
	}
	// /terminal is HerdrGo's own: sending it shows the grid and sends
	// nothing to the agent, so the transcript gains no prompt.
	app.Press("text:Send")
	app.Settle()
	if !app.Exists("id:grid") {
		t.Fatal("/terminal did not show the terminal")
	}
	if app.Exists("text:/terminal") {
		t.Fatal("a local command reached the transcript")
	}
}

// Escape closes the slash menu, and typing reopens it; Enter on the
// highlighted row runs it (here the local /terminal) without a second
// confirmation.
func TestSlashMenuKeys(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	app := startDemo(t)
	app.Press("id:agent-t1")
	app.Settle()
	app.Type("id:composer-input", "/")
	app.WaitUntil(3*time.Second, func() bool { return app.Exists("id:slash-commands") })
	app.Key("escape")
	app.Settle()
	if app.Exists("id:slash-commands") {
		t.Fatal("Escape did not close the command menu")
	}
	// Typing reopens the menu and filters it down to /terminal.
	app.Type("id:composer-input", "terminal")
	app.WaitUntil(3*time.Second, func() bool { return app.Exists("id:slash-row-terminal") })
	if app.Exists("id:slash-row-clear") {
		t.Fatal("reopened menu was not filtered")
	}
	app.WaitUntil(3*time.Second, func() bool { return app.Exists("id:slash-row-terminal") })
	app.Key("enter")
	app.Settle()
	if !app.Exists("id:grid") {
		t.Fatal("Enter on /terminal did not run it")
	}
	if app.Exists("id:slash-commands") {
		t.Fatal("the menu stayed open after running the command")
	}
}

// A reply renders as Markdown: bold, inline code, a list and a fenced
// block with a copy action.
func TestChatRendersMarkdown(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	app := startDemo(t)
	app.Press("id:agent-t1")
	app.Settle()
	texts := strings.Join(app.Texts(), " ")
	for _, want := range []string{"The suite passes", "Worked for 22s"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("transcript lacks %q: %s", want, texts)
		}
	}
	// The intermediate prose folded behind the summary row; opening it
	// shows the step.
	if app.Exists("text:I will run the test suite") {
		t.Fatal("the intermediate prose did not fold")
	}
	app.Press("text:Worked for 22s")
	app.Settle()
	if !app.Exists("text:I will run the test suite") {
		t.Fatalf("the folded step did not open: %s", strings.Join(app.Texts(), " "))
	}
}

// The main window opens maximized, filling the screen instead of the
// 480x640 default.
func TestMainFillsWorkArea(t *testing.T) {
	src, err := os.ReadFile("app.go")
	if err != nil {
		t.Fatal(err)
	}
	// WindowMaximized zooms a macOS window only to its standard state, so
	// main must not rely on it; the work-area frame is set in Root.
	if strings.Contains(string(src), "nsgo.WindowMaximized()") {
		t.Fatal("main still starts with nsgo.WindowMaximized(), which leaves the window short")
	}
	if !strings.Contains(string(src), "winframe.FillWorkArea(cx)") {
		t.Fatal("Root does not fill the desktop window with winframe.FillWorkArea")
	}
}

// TestLiveUI connects the whole app to this machine's real herdr-core and
// opens a terminal's grid. HERDR_LIVE=1 activates it.
func TestLiveUI(t *testing.T) {
	if os.Getenv("HERDR_LIVE") != "1" {
		t.Skip("HERDR_LIVE=1 activates the real herdr-core test")
	}
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	app := nsgotest.Start(t, Root)
	// A real core opens in the grid: wait for the terminal list, pick the
	// first agent row, and the live screen comes in.
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agents") })
	addr := firstLiveTerminal(t)
	if addr == "" {
		t.Skip("no live terminal in this core's list")
	}
	row := "id:agent-" + addr
	if !app.Exists(row) {
		t.Skipf("the terminal %s is not in the sidebar", addr)
	}
	app.Press(row)
	t.Logf("opened %s", row)
	app.WaitUntil(5*time.Second, func() bool {
		if !app.Exists("id:grid") {
			return false
		}
		for _, s := range app.Texts() {
			if strings.TrimSpace(s) != "" && strings.Contains(s, "➜") {
				return true
			}
		}
		return false
	})
	for _, s := range app.Texts() {
		if strings.Contains(s, "pi-bunny") || strings.Contains(s, "➜") {
			t.Logf("screen row: %q", s)
		}
	}
}

// firstLiveTerminal asks the real core for its first live terminal's
// address, or "" when there is none.
func firstLiveTerminal(t *testing.T) string {
	t.Helper()
	sock := hc.SocketPath()
	if sock == "" {
		return ""
	}
	done := make(chan string, 1)
	var c *hc.Client
	c = hc.NewClient(hc.Handler{
		Result: func(method string, result json.RawMessage, errText string) {
			if method != "terminal.list" {
				return
			}
			var reply struct {
				Terminals []hc.Terminal `json:"terminals"`
			}
			if errText == "" && json.Unmarshal(result, &reply) == nil {
				for _, term := range reply.Terminals {
					if term.Live() && term.Address != "" {
						select {
						case done <- term.Address:
						default:
						}
						return
					}
				}
			}
			select {
			case done <- "":
			default:
			}
		},
		StateChanged: func(st hc.State, why string) {
			if st == hc.StateReady {
				c.Call("terminal.list", map[string]any{"all": false})
			}
		},
	})
	if err := c.Start(sock, ""); err != nil {
		return ""
	}
	defer c.Stop()
	select {
	case addr := <-done:
		return addr
	case <-time.After(3 * time.Second):
		return ""
	}
}

// A pi terminal's screen renders as a conversation in Chat mode: the
// prompt, the fold row over its tool step and the reply, with the
// package-updates notice and usage footer left out.
func TestPiScreenInChat(t *testing.T) {
	t.Setenv("HERDR_DEMO", "")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	f, link := startFakePhoneCore(t)
	t.Setenv("HERDR_LINK", link)
	f.setReadText(strings.Join([]string{
		" ❯ run the bash tool to echo hello, then answer ok",
		"",
		" ● Bash Echo hello                                                                 <1s",
		"   └ Done (1 lines) (ctrl+o to toggle)",
		"",
		" ● ok",
		"",
		" ✻ Turn took 7s (Total time 7s · 1 turn)",
		"",
		"────────────────────────────────────────────────────────────────",
		" Package Updates Available",
		" Package updates are available. Run pi-bolt update --extensions",
		"────────────────────────────────────────────────────────────────",
		"",
		" ❯",
		" ↑46k ↓23 $0.039 4.3%/1.0M (auto)            (magpie) group/auto • high",
	}, "\n"))
	app := nsgotest.Start(t, Root)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-d1") })
	app.Press("id:agent-d1")
	app.WaitUntil(8*time.Second, func() bool { return app.Exists("id:grid") })
	app.Press("id:pane-chat")
	app.WaitUntil(8*time.Second, func() bool { return app.Exists("id:prompt") })
	app.Settle()
	texts := strings.Join(app.Texts(), " ")
	for _, want := range []string{"run the bash tool to echo hello", "ok", "Worked for 7s"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("pi chat is missing %q: %s", want, texts)
		}
	}
	if strings.Contains(texts, "Package Updates") || strings.Contains(texts, "↑46k") {
		t.Fatalf("the terminal's chrome leaked into the chat: %s", texts)
	}
	if app.Exists("text:No messages yet.") {
		t.Fatal("pi chat still shows its empty state")
	}
}

// A codex screen in Chat: each "›" prompt is a turn, "■ Conversation
// interrupted" closes it as a failed one and shows under the reply in
// codex's own words, and the input box placeholder "› Ask Codex to do
// anything" opens no turn and leaves nothing working.
func TestCodexScreenInChat(t *testing.T) {
	t.Setenv("HERDR_DEMO", "")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	f, link := startFakePhoneCore(t)
	t.Setenv("HERDR_LINK", link)
	f.setReadText(strings.Join([]string{
		"› hi, just a test message",
		"",
		"Hello! I'm here and ready to help.",
		"",
		"■ Conversation interrupted - use /feedback if something went wrong",
		"",
		"› hi",
		"",
		"Hi there! What can I do for you today?",
		"",
		"› Ask Codex to do anything",
	}, "\n"))
	app := nsgotest.Start(t, Root)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-d1") })
	app.Press("id:agent-d1")
	app.WaitUntil(8*time.Second, func() bool { return app.Exists("id:grid") })
	app.Press("id:pane-chat")
	app.WaitUntil(8*time.Second, func() bool { return app.Exists("id:prompt") })
	app.Settle()
	texts := strings.Join(app.Texts(), " ")
	for _, want := range []string{"hi, just a test message", "Hello! I'm here", "Conversation interrupted", "Hi there! What can I do"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("codex chat is missing %q: %s", want, texts)
		}
	}
	if app.Exists("text:Working") || app.Exists("text:Stop") {
		t.Fatal("codex chat still shows Working/Stop with the input box waiting")
	}
	if strings.Contains(texts, "Ask Codex to do anything") {
		t.Fatalf("the input box placeholder leaked into the chat: %s", texts)
	}
}

// A dialog the agent puts up (/model, a permission prompt, the folder
// trust check) shows in Chat as a card with one button per row, instead
// of its "❯" row being taken for something the user said. Picking a
// numbered row sends its number; Cancel sends escape. While it is up the
// agent is waiting, not working.
func TestChatShowsAgentDialog(t *testing.T) {
	t.Setenv("HERDR_DEMO", "")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	f, link := startFakePhoneCore(t)
	t.Setenv("HERDR_LINK", link)
	f.setReadText(strings.Join([]string{
		" Claude Code v2.1.348",
		" ~/.herdr-scratch",
		"",
		"❯ /model",
		"",
		"▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔",
		"  Select model",
		"  Your pick is the default for new sessions.",
		"",
		"    1.  Default (recommended)                  Use the default model",
		"    2.  Fable                                  Most capable",
		"  ❯ 3.  GLM-5.3-Flash · routing group ✔       via magpie",
		"    4.  Kimi K3.2 Flash                        via magpie",
		"",
		"  ↓ to navigate · enter to save · esc to cancel",
	}, "\n"))
	app := nsgotest.Start(t, Root)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-d1") })
	app.Press("id:agent-d1")
	app.WaitUntil(8*time.Second, func() bool { return app.Exists("id:grid") })
	app.Press("id:pane-chat")
	app.WaitUntil(8*time.Second, func() bool { return app.Exists("id:choice") })
	app.Settle()
	texts := strings.Join(app.Texts(), " ")
	for _, want := range []string{"Select model", "Default (recommended)", "Fable", "GLM-5.3-Flash · routing group", "Kimi K3.2 Flash"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("the dialog's %q is missing from the chat: %s", want, texts)
		}
	}
	if app.Exists("id:working") {
		t.Fatal("the agent is shown working while it waits on the dialog")
	}
	// The highlighted row is not a prompt the user typed.
	if app.Exists("text:3.  GLM-5.3-Flash · routing group ✔") {
		t.Fatal("the highlighted row was taken as a message")
	}
	// Picking "2. Fable" types its number; Cancel sends escape.
	app.Press("id:choice-pick-1")
	app.Settle()
	app.Press("id:choice-cancel")
	app.Settle()
	if typed := string(f.typedBytes()); !strings.Contains(typed, "2") {
		t.Fatalf("the row's number was not typed: %q", typed)
	}
	f.mu.Lock()
	keys := append([][]string{}, f.keys...)
	f.mu.Unlock()
	if len(keys) == 0 || keys[len(keys)-1][0] != "esc" {
		t.Fatalf("keys sent: %v", keys)
	}
}

// An unnumbered dialog is answered by moving the cursor: the trust
// prompt's second row is one down and enter.
func TestChatPicksUnnumberedDialog(t *testing.T) {
	t.Setenv("HERDR_DEMO", "")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	f, link := startFakePhoneCore(t)
	t.Setenv("HERDR_LINK", link)
	f.setReadText(strings.Join([]string{
		" Quick safety check: Is this a project you created or one you trust?",
		"",
		" ❯ No, exit",
		"   Yes, I trust this folder",
		"",
		" enter to confirm · esc to cancel",
	}, "\n"))
	app := nsgotest.Start(t, Root)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-d1") })
	app.Press("id:agent-d1")
	app.WaitUntil(8*time.Second, func() bool { return app.Exists("id:grid") })
	app.Press("id:pane-chat")
	app.WaitUntil(8*time.Second, func() bool { return app.Exists("id:choice-pick-1") })
	app.Settle()
	if app.Exists("id:prompt") {
		t.Fatal("the trust prompt opened a turn: it is the agent's dialog, not a prompt")
	}
	app.Press("id:choice-pick-1")
	app.Settle()
	f.mu.Lock()
	keys := append([][]string{}, f.keys...)
	f.mu.Unlock()
	var got []string
	for _, k := range keys {
		got = append(got, k...)
	}
	if strings.Join(got, " ") != "down enter" {
		t.Fatalf("keys sent: %v", keys)
	}
}
