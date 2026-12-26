package relay

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// Probe the real relay with the user's link, if RELAY_PROBE_LINK is set.
func TestProbeRealRelay(t *testing.T) {
	raw := strings.TrimSpace(os.Getenv("RELAY_PROBE_LINK"))
	if raw == "" {
		t.Skip("no RELAY_PROBE_LINK")
	}
	link, err := PhoneLink(raw)
	if err != nil {
		t.Fatalf("PhoneLink(%q): %v", raw, err)
	}
	t.Logf("normalized link: %s", link)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	t0 := time.Now()
	conn, err := DialPhone(ctx, link)
	if err != nil {
		t.Fatalf("DialPhone: %v", err)
	}
	t.Logf("dialed in %v", time.Since(t0))
	defer func() {
		t1 := time.Now()
		conn.Close()
		t.Logf("closed in %v", time.Since(t1))
	}()
	// Say hello like the calls connection does.
	_, err = conn.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"hello","params":{"framed":false,"generation":1,"features":[]}}` + "\n"))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	buf := make([]byte, 4096)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		n, err := conn.Read(buf)
		if n > 0 {
			t.Logf("reply after %v: %.120s", time.Since(t0), buf[:n])
			return
		}
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
	}
	t.Fatal("no reply within 5s")
}
