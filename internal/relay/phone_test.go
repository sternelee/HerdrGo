package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestPhoneLinkNormalization(t *testing.T) {
	code := NewCode()
	cases := []struct{ in, want string }{
		{"wss://herdr.leeapp.dev/c/" + code + "/nano", "wss://herdr.leeapp.dev/c/" + code + "/nano"},
		{"  wss://herdr.leeapp.dev/c/" + code + "/nano  ", "wss://herdr.leeapp.dev/c/" + code + "/nano"},
		{"https://herdr.leeapp.dev/c/" + code + "/nano", "wss://herdr.leeapp.dev/c/" + code + "/nano"},
		{"http://192.168.1.5:8788/c/" + code + "/nano", "ws://192.168.1.5:8788/c/" + code + "/nano"},
		// A bare /c/<code> gets the default /nano path.
		{"wss://herdr.leeapp.dev/c/" + code, "wss://herdr.leeapp.dev/c/" + code + "/nano"},
		{"wss://herdr.leeapp.dev/c/" + code + "/", "wss://herdr.leeapp.dev/c/" + code + "/nano"},
		// The pairing payload from the LAN /pair page.
		{"herdrgo://pair?code=" + code + "&relay=wss://herdr.leeapp.dev", "wss://herdr.leeapp.dev/c/" + code + "/nano"},
		{"herdrgo://pair?code=" + code + "&lan=ws://10.0.0.2:8788/c/" + code + "/nano", "ws://10.0.0.2:8788/c/" + code + "/nano"},
	}
	for _, c := range cases {
		got, err := PhoneLink(c.in)
		if err != nil {
			t.Fatalf("PhoneLink(%q) error: %v", c.in, err)
		}
		if got != c.want {
			t.Fatalf("PhoneLink(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	bad := []string{
		"",
		"hello",
		"wss://herdr.leeapp.dev",
		"wss://herdr.leeapp.dev/agent",
		"wss://herdr.leeapp.dev/c/short/nano",
		"ftp://host/c/" + code + "/nano",
		"herdrgo://pair?relay=wss://x",
	}
	for _, in := range bad {
		if got, err := PhoneLink(in); err == nil {
			t.Fatalf("PhoneLink(%q) = %q, want an error", in, got)
		}
	}
}

func TestIsPhoneLink(t *testing.T) {
	code := NewCode()
	if !IsPhoneLink("wss://herdr.leeapp.dev/c/" + code + "/nano") {
		t.Fatal("a phone link was not recognized")
	}
	if IsPhoneLink("wss://herdr.leeapp.dev") {
		t.Fatal("a bare relay server was taken for a phone link")
	}
}

// DialPhone carries bytes both ways over the link's WebSocket: the relay
// forwards them to the desktop core socket and back.
func TestPhoneConnRoundTrip(t *testing.T) {
	code := NewCode()
	mux := http.NewServeMux()
	mux.HandleFunc("/c/"+code+"/nano", func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "bye")
		for {
			_, data, err := ws.Read(r.Context())
			if err != nil {
				return
			}
			// Echo like a core would: the reply rides back as binary.
			ws.Write(r.Context(), websocket.MessageBinary, append([]byte("echo:"), data...))
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	raw := "ws" + strings.TrimPrefix(srv.URL, "http") + "/c/" + code + "/nano"
	link, err := PhoneLink(raw)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := DialPhone(ctx, link)
	if err != nil {
		t.Fatalf("DialPhone: %v", err)
	}
	defer conn.Close()

	if _, err := conn.Write([]byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("two\n")); err != nil {
		t.Fatal(err)
	}
	var got []byte
	buf := make([]byte, 64)
	deadline := time.Now().Add(3 * time.Second)
	for string(got) != "echo:one\necho:two\n" && time.Now().Before(deadline) {
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatalf("Read: %v (got %q)", err, got)
		}
		got = append(got, buf[:n]...)
	}
	if string(got) != "echo:one\necho:two\n" {
		t.Fatalf("got %q", got)
	}
	// Closing ends the link; a read after it is EOF.
	conn.Close()
	if _, err := conn.Read(buf); err == nil {
		t.Fatal("Read after Close succeeded")
	}
}

// The relay's refusal (no desktop online) becomes a readable error.
func TestDialPhoneOffline(t *testing.T) {
	code := NewCode()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"Desktop is offline"}`, http.StatusBadGateway)
	}))
	defer srv.Close()
	raw := "ws" + strings.TrimPrefix(srv.URL, "http") + "/c/" + code + "/nano"
	link, err := PhoneLink(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DialPhone(context.Background(), link); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("DialPhone error = %v, want desktop offline", err)
	}
}
