package relay

// Pairing: a 256-bit connect code kept on the desktop, its SHA-256 the
// only thing the relay sees, and the link a phone opens.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Pairing is what the desktop keeps and what a phone needs.
type Pairing struct {
	Code  string `json:"code"`  // 43 characters of base64url
	Relay string `json:"relay"` // wss://herdr.leeapp.dev
	Token string `json:"token,omitzero"`
}

// NewCode returns 256 bits of randomness as base64url.
func NewCode() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// TokenHash is what the relay sees: the code's SHA-256, as hex.
func TokenHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// Link is the pairing link a phone opens: the relay's phone socket.
func Link(p Pairing) string {
	base := strings.TrimSuffix(p.Relay, "/")
	return base + "/c/" + p.Code + "/nano"
}

// Store keeps the pairing at <support>/herdrgo/relay.json, mode 0600.
func Store() string {
	if d := os.Getenv("HERDR_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "relay.json")
	}
	support, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(support, "herdrgo", "relay.json")
}

// Load reads the pairing, minting and saving one when there is none.
func Load() (Pairing, error) {
	path := Store()
	if path == "" {
		return Pairing{}, fmt.Errorf("no config directory")
	}
	var p Pairing
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &p) == nil && p.Code != "" {
		if p.Relay == "" {
			p.Relay = "wss://herdr.leeapp.dev"
		}
		return p, nil
	}
	p = Pairing{Code: NewCode(), Relay: "wss://herdr.leeapp.dev"}
	return p, Save(p)
}

// Save writes the pairing, 0600.
func Save(p Pairing) error {
	path := Store()
	if path == "" {
		return fmt.Errorf("no config directory")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// PairPage is the page at /pair on the LAN endpoint: one Copy button.
const PairPage = `<!doctype html>
<title>Pair HerdrGo</title>
<style>body{font:15px system-ui;margin:2rem;max-width:30rem}</style>
<p>Pairing payload:</p>
<p><code id=p></code></p>
<p><button onclick="navigator.clipboard.writeText(document.getElementById('p').textContent).then(()=>this.textContent='Copied')">Copy</button></p>
<script>document.getElementById('p').textContent=PAYLOAD;</script>
`
