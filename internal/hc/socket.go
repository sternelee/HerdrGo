package hc

// Where herdr-core listens, built the way herdr-core's paths.rs builds it.

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Session is the core's session name: $HC_SESSION, else "default".
func session() string {
	if s := os.Getenv("HC_SESSION"); s != "" {
		return s
	}
	return "default"
}

func home() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return h
}

func configDir() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return d
	}
	if h := home(); h != "" {
		return filepath.Join(h, ".config")
	}
	return ""
}

func stateDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return d
	}
	if h := home(); h != "" {
		return filepath.Join(h, ".local", "state")
	}
	return ""
}

// configSocket reads the `socket` key of herdr-core's config.toml.
func configSocket() string {
	dir := configDir()
	if dir == "" {
		return ""
	}
	f, err := os.Open(filepath.Join(dir, "herdr-core", "config.toml"))
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "socket") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(line, "socket"))
		rest = strings.TrimPrefix(rest, "=")
		rest = strings.TrimSpace(rest)
		rest = strings.Trim(rest, "\"")
		if rest != "" && !strings.HasPrefix(rest, "#") {
			return rest
		}
	}
	return ""
}

// SocketPath returns the socket to try: $HC_SOCKET, then the config.toml
// `socket` key, then the default path. A path that is not there is not
// returned: the file's existence is the check.
func SocketPath() string {
	if p := os.Getenv("HC_SOCKET"); p != "" {
		if fileExists(p) {
			return p
		}
		return p // $HC_SOCKET wins over everything, existence or not
	}
	if p := configSocket(); p != "" {
		if fileExists(p) {
			return p
		}
	}
	s := session()
	if run := os.Getenv("XDG_RUNTIME_DIR"); run != "" {
		p := filepath.Join(run, "herdr-core", s+".sock")
		if fileExists(p) {
			return p
		}
	}
	if sd := stateDir(); sd != "" {
		p := filepath.Join(sd, "herdr-core", s, s+".sock")
		if fileExists(p) {
			return p
		}
	}
	if uid := os.Getuid(); uid >= 0 {
		p := filepath.Join("/run/user", strconv.Itoa(uid), "herdr-core", s+".sock")
		if fileExists(p) {
			return p
		}
	}
	return ""
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && (fi.Mode()&os.ModeSocket != 0 || fi.Mode().IsRegular() || fi.IsDir())
}

// FindHc returns the hc executable: $HERDR_HC if set, else the first on PATH.
func FindHc() string {
	if p := os.Getenv("HERDR_HC"); p != "" {
		return p
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, "hc")
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}
