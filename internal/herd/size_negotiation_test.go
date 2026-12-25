package herd

import (
	"testing"
	"time"
)

// A drag that changes the box on consecutive engine turns settles into one
// KindResize carrying the final size; Claim (view focus regained or remount)
// re-sends the same size.
func TestAttachSizeDragCoalescesAndClaimResends(t *testing.T) {
	h := newAFHarness(t)
	h.show("t7")
	conn, _ := h.attachLive("t7", 80, 24, 80, 24, 1)
	h.fc.wait(t, "initial focus", func() bool {
		return len(focusVals(h.fc.framesFor(conn))) == 1
	})
	if rs := resizeDims(h.fc.framesFor(conn)); len(rs) != 0 {
		t.Fatalf("initial Resize frames = %v, want none", rs)
	}

	h.gridSize("t7", 112, 42)
	h.gridSize("t7", 113, 43)
	h.gridSize("t7", 120, 44)
	h.fc.wait(t, "settled drag Resize", func() bool {
		rs := resizeDims(h.fc.framesFor(conn))
		return len(rs) == 1 && rs[0] == [2]uint16{120, 44}
	})
	time.Sleep(150 * time.Millisecond)
	h.idle()
	rs := resizeDims(h.fc.framesFor(conn))
	if len(rs) != 1 || rs[0] != [2]uint16{120, 44} {
		t.Fatalf("drag Resize frames = %v, want only 120x44", rs)
	}

	h.do(func() { h.store.GridClaim("t7") })
	h.fc.wait(t, "claimed Resize", func() bool {
		rs := resizeDims(h.fc.framesFor(conn))
		return len(rs) == 2 && rs[1] == [2]uint16{120, 44}
	})
	time.Sleep(150 * time.Millisecond)
	h.idle()
	rs = resizeDims(h.fc.framesFor(conn))
	if len(rs) != 2 || rs[1] != [2]uint16{120, 44} {
		t.Fatalf("after Claim Resize frames = %v, want second 120x44", rs)
	}
}

// Follow (core KindSizeControl leads=false) updates the terminal and sends
// no Resize; a later Claim sends the view's own box again, not the followed
// size.
func TestAttachSizeClaimAfterCoreFollow(t *testing.T) {
	h := newAFHarness(t)
	h.show("t7")
	conn, _ := h.attachLive("t7", 80, 24, 80, 24, 1)
	h.fc.wait(t, "initial focus", func() bool {
		return len(focusVals(h.fc.framesFor(conn))) == 1
	})

	h.gridSize("t7", 120, 44)
	h.fc.wait(t, "settled view Resize", func() bool {
		rs := resizeDims(h.fc.framesFor(conn))
		return len(rs) == 1 && rs[0] == [2]uint16{120, 44}
	})

	// The core says Herdr.app leads at 100x30: no resize echo, terminal follows.
	if err := h.fc.sendSizeControl(conn, 1, 100, 30, false); err != nil {
		t.Fatalf("send size control: %v", err)
	}
	h.waitStore("terminal follows core size", func() bool {
		return afDims(h.store, "t7") == [2]int{100, 30}
	})
	h.syncScreen(conn, 1, "t7", "FOLLOW-OK")
	time.Sleep(150 * time.Millisecond)
	h.idle()
	if rs := resizeDims(h.fc.framesFor(conn)); len(rs) != 1 {
		t.Fatalf("leads=false Resize frames = %v, want only the settled 120x44", rs)
	}

	// Claim restores the view's own 120x44 box, not the followed 100x30.
	h.do(func() { h.store.GridClaim("t7") })
	h.fc.wait(t, "claimed view Resize", func() bool {
		rs := resizeDims(h.fc.framesFor(conn))
		return len(rs) == 2 && rs[1] == [2]uint16{120, 44}
	})
	time.Sleep(150 * time.Millisecond)
	h.idle()
	rs := resizeDims(h.fc.framesFor(conn))
	if len(rs) != 2 || rs[1] != [2]uint16{120, 44} {
		t.Fatalf("after Claim Resize frames = %v, want second 120x44", rs)
	}
	for _, r := range rs {
		if r == [2]uint16{100, 30} {
			t.Fatalf("Resize frames echoed the followed size: %v", rs)
		}
	}
}
