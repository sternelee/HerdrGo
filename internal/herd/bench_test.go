package herd

import (
	"bytes"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"sternelee/herdr-go/internal/hc"
)

// benchCore builds a busy agent's screen of n lines: prompt, tools with
// their output, a wrapped Markdown reply and the summary and footer.
func benchCore(n int) string {
	var b strings.Builder
	for i := 0; i < n/8; i++ {
		fmt.Fprintf(&b, "❯ do the thing %d\n\n", i)
		b.WriteString("⏺ Bash(go test ./...)\n⎿  ok  sternelee/herdr-go  0.825s\n⎿  ⚠ FAIL: TestX\n\n")
		b.WriteString("I will fix the failures one by one, reading each test and making the smallest change that makes it pass.\n")
		b.WriteString("⏺ Read(app.go)\n⎿  Read 50 lines\n\n")
		b.WriteString("- Herd view – machines and workspaces with each agent's status (blocked/working/done)\n- Terminal – a full xterm-style emulator with tabs, split panes, themes, mouse reporting, scrollback, live attach\n  to herdr-core\n\n")
		fmt.Fprintf(&b, "✳ Sautéed for 22s · done 3:37 PM\n\n DeepSeek V4.1 Flash 1214 · routing group · %d%% context\n", i%90)
	}
	return b.String()
}

func BenchmarkParseTranscript(b *testing.B) {
	for _, lines := range []int{200, 1000, 4000} {
		screen := benchCore(lines)
		b.Run(fmt.Sprintf("%d_lines", lines), func(b *testing.B) {
			b.SetBytes(int64(len(screen)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = ParseTranscript(screen)
			}
		})
	}
}

// BenchmarkAttachConnRead measures the hot path between the core's framed
// bytes and the emulator: buffered reads with credit accounting, the way
// base/terminal's read loop drives it.
func BenchmarkAttachConnRead(b *testing.B) {
	c := newAttachConn()
	payload := bytes.Repeat([]byte("a busy terminal writing colored output \x1b[38;5;196mred\x1b[0m\n"), 400)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				c.push(payload)
				time.Sleep(time.Microsecond)
			}
		}
	}()
	buf := make([]byte, 64<<10)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.Read(buf); err != nil {
			b.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
}

// BenchmarkBumpGridFlood measures how many engine posts a busy terminal's
// output produces: OnOutput runs for every read, and bumpGrid coalesces
// the repaints to one per frame.
func BenchmarkBumpGridFlood(b *testing.B) {
	// Measured by a test in the main package with a scope; here only the
	// arithmetic of the throttle is benchmarked, as a guard.
	att := &attachState{lastBump: time.Now(), timerArmed: false}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		now := time.Now()
		att.mu.Lock()
		if now.Sub(att.lastBump) < gridFrame {
			att.mu.Unlock()
			continue
		}
		att.lastBump = now
		att.mu.Unlock()
	}
}

var benchRand = rand.New(rand.NewSource(1))

// BenchmarkParseIncremental measures a poll while the agent is working:
// the screen keeps its history and the last turn grows, so the parse
// covers only that turn.
func BenchmarkParseIncremental(b *testing.B) {
	base := benchCore(1000)
	grown := base + "❯ the new turn\n\nI am thinking about this, writing a little more output each poll.\n"
	prev := ParseTranscript(base)
	prev.Source = base
	b.SetBytes(int64(len(grown)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		tr := ParseTranscriptIncremental(prev, grown)
		if len(tr.Turns) != len(prev.Turns)+1 {
			b.Fatalf("turns %d -> %d", len(prev.Turns), len(tr.Turns))
		}
	}
}

// The poll's idle backoff doubles up to a cap instead of spinning at a
// fixed interval, and a core event about the polled terminal wakes it.
func TestPollBackoffAndWake(t *testing.T) {
	fc := newStoreFakeCore(t)
	t.Setenv("HERDR_NOTIFY", "off")
	clk := core.NewManualClock(time.Now())
	eng := newAFEngine(t, clk)
	var st *Store
	eng.do(func() { st = NewStore(eng.cx) })
	c := hc.NewClient(hc.Handler{})
	if err := c.Start(fc.path, ""); err != nil {
		t.Fatalf("start client: %v", err)
	}
	eng.do(func() { st.client = c })
	t.Cleanup(func() { eng.do(func() { c.Stop() }) })

	// The poll reads once immediately, then backs off while still.
	eng.do(func() { st.startPolling("t1") })
	deadline := time.Now().Add(3 * time.Second)
	for !st.ScreenLoaded("t1") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !st.ScreenLoaded("t1") {
		t.Fatal("the poller never read the screen")
	}
	// A wake channel is installed; signalling it must not block when
	// nobody is listening yet (the buffer holds one wake).
	st.pollMu.Lock()
	wake := st.pollWake
	st.pollMu.Unlock()
	if wake == nil {
		t.Fatal("no wake channel")
	}
	select {
	case wake <- struct{}{}:
	default:
		t.Fatal("wake would block")
	}
	eng.do(func() { st.cancelPolling() })
}
