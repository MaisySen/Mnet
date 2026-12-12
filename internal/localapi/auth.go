// Package localapi protects access to the local daemon control interface.
package localapi

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fintex.au/mnet/internal/privatefs"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
)

var ErrCredential = errors.New("local API capability unavailable; use the daemon state directory")

const TokenHeader = "X-Mnet-Local-Token"

func tokenPath(dir string) string { return filepath.Join(dir, "local-api-token") }

// ReadToken reads a bounded local capability. Platform-specific readers verify
// the opened file; Unix additionally requires current-user owner-only mode.
func ReadToken(dir string) (string, error) {
	path := tokenPath(dir)
	b, err := readTokenFile(path)
	if err != nil {
		return "", err
	}
	raw, err := hex.DecodeString(string(b))
	if err != nil || len(raw) != 32 {
		return "", fmt.Errorf("invalid local API token file")
	}
	return string(b), nil
}

// EnsureToken creates a stable, owner-only capability for the daemon and CLI.
func EnsureToken(dir string) (string, error) {
	if err := privatefs.EnsureDir(dir); err != nil {
		return "", err
	}
	path := tokenPath(dir)
	if info, err := os.Lstat(path); err == nil {
		if err := privatefs.ProtectFile(path); err != nil {
			return "", err
		}
		token, err := ReadToken(dir)
		if err != nil {
			// A damaged capability authenticates nobody. It is not replaced
			// here: a file this daemon did not write needs the operator's eye.
			return "", fmt.Errorf("local API token file %s is unusable (%d bytes: %v) and was not changed; stop mnetd, remove that file and start mnetd again to create a new one", path, info.Size(), err)
		}
		return token, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	value := hex.EncodeToString(raw[:])
	// The name appears only once the value is complete and synced. A daemon
	// killed during creation leaves no empty token to block the next start.
	err := privatefs.WriteNewFile(path, []byte(value))
	if errors.Is(err, os.ErrExist) {
		return ReadToken(dir)
	}
	if err != nil {
		return "", err
	}
	return value, nil
}

// RequireToken applies to reads too: status can reveal private peer details.
// Browser-origin requests are rejected even if a token were supplied.
func RequireToken(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Origin") != "" || (r.Header.Get("Sec-Fetch-Site") != "" && r.Header.Get("Sec-Fetch-Site") != "none") {
			http.Error(w, "browser access denied", http.StatusForbidden)
			return
		}
		if token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get(TokenHeader)), []byte(token)) != 1 {
			http.Error(w, "local API credential required", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Transport adds the private capability only to the daemon's local address.
type Transport struct {
	StateDir string
	Base     http.RoundTripper
}

func (t Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "http" || (r.URL.Host != "mnetd" && r.URL.Host != "127.0.0.1:47373") {
		return nil, fmt.Errorf("refusing non-local daemon address")
	}
	token, err := ReadToken(t.StateDir)
	if err != nil {
		return nil, ErrCredential
	}
	clone := r.Clone(r.Context())
	clone.Header = r.Header.Clone()
	clone.Header.Set(TokenHeader, token)
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}
