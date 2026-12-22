// Package localapi protects access to the local daemon control interface.
package localapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fintex.au/mnet/internal/privatefs"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
)

var ErrCredential = errors.New("local API capability unavailable; use the daemon state directory")

// ErrNeedsAdministrator: only the read-only capability could be read, and the
// request needs more than it allows. The request was not sent.
var ErrNeedsAdministrator = errors.New(needsAdministrator)

// ErrDamagedCredential: the full capability file was read and holds no
// capability. It is not a matter of rights, so the read-only one is not used.
var ErrDamagedCredential = errors.New("local API token file is damaged")

const needsAdministrator = "this needs an administrator: run the command elevated"

// errDamaged marks a capability file that was opened and read but does not
// hold a capability, as opposed to one that could not be opened or read.
var errDamaged = errors.New("invalid local API token file")

// errDenied marks a capability file the operating system did not let this
// user open. Only the Windows reader reports it. On Unix the read-only file
// is as private as the full one, so whoever is denied the full one has no
// right to the other either, and there is no fallback.
var errDenied = errors.New("local API token access denied")

const TokenHeader = "X-Mnet-Local-Token"

// fullSize is the full capability's length on disk: 32 random bytes in hex.
const fullSize = 64

func tokenPath(dir string) string { return filepath.Join(dir, "local-api-token") }

// viewerRoutes are all the read-only capability may do: GET, exactly these
// paths. Everything else, a route added later included, is refused.
var viewerRoutes = map[string]bool{
	"/localapi/status":        true,
	"/localapi/session-peers": true,
}

// ViewerAllows reports whether the read-only capability may make a request.
// The path must be spelled exactly, with no escaping, trailing slash, dot
// segment or doubled slash that a router could clean into another route.
func ViewerAllows(method string, u *url.URL) bool {
	if method != http.MethodGet || u == nil || u.Opaque != "" {
		return false
	}
	return viewerRoutes[u.Path] && u.EscapedPath() == u.Path
}

// ReadToken reads a bounded local capability. Platform-specific readers verify
// the opened file; Unix additionally requires current-user owner-only mode.
// Content that is no capability is reported wrapping errDamaged, a file
// Windows denies this user as errDenied.
func ReadToken(dir string) (string, error) {
	b, err := readTokenFile(tokenPath(dir), fullSize)
	if err != nil {
		return "", err
	}
	if !validFull(string(b)) {
		return "", errDamaged
	}
	return string(b), nil
}

func validFull(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == 32
}

func newCapability() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// Capabilities are what the local API server accepts: the full capability,
// fixed for the server's life, and the read-only one, which comes and goes.
type Capabilities struct {
	dir    string
	full   string
	viewer atomic.Pointer[string]
	// refresh replaces RefreshViewer in KeepViewer's tests; nil otherwise.
	refresh func() error
}

// Full is the full capability.
func (c *Capabilities) Full() string { return c.full }

// Viewer is the read-only capability accepted now, or "" for none.
func (c *Capabilities) Viewer() string {
	if v := c.viewer.Load(); v != nil {
		return *v
	}
	return ""
}

// Prepare creates or reads the stable, owner-only full capability, failing
// closed on a damaged one. The read-only capability starts unavailable; call
// RefreshViewer. Nothing about the viewer file can make Prepare fail.
func Prepare(dir string) (*Capabilities, error) {
	if err := privatefs.EnsureDir(dir); err != nil {
		return nil, err
	}
	full, exists, err := existingToken(dir)
	if err != nil {
		return nil, err
	}
	if !exists {
		value, err := newCapability()
		if err != nil {
			return nil, err
		}
		if full, err = publishToken(dir, value); err != nil {
			return nil, err
		}
	}
	return &Capabilities{dir: dir, full: full}, nil
}

// EnsureToken is Prepare plus one try at the read-only capability, whose
// failure it ignores. It returns the full capability.
func EnsureToken(dir string) (string, error) {
	c, err := Prepare(dir)
	if err != nil {
		return "", err
	}
	_ = c.RefreshViewer()
	return c.Full(), nil
}

// existingToken protects and reads the full capability if its name exists.
func existingToken(dir string) (token string, exists bool, err error) {
	path := tokenPath(dir)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", true, err
	}
	if err := privatefs.ProtectFile(path); err != nil {
		return "", true, err
	}
	token, err = ReadToken(dir)
	if err != nil {
		// A damaged capability authenticates nobody. It is not replaced
		// here: a file this daemon did not write needs the operator's eye.
		return "", true, fmt.Errorf("local API token file %s is unusable (%d bytes: %v) and was not changed; stop mnetd, remove that file and start mnetd again to create a new one", path, info.Size(), err)
	}
	return token, true, nil
}

// publishToken creates the full capability with value, or reads the one a
// concurrent creator published first.
func publishToken(dir, value string) (string, error) {
	// The name appears only once the value is complete and synced. A daemon
	// killed during creation leaves no empty token to block the next start.
	err := privatefs.WriteNewFile(tokenPath(dir), []byte(value))
	if errors.Is(err, os.ErrExist) {
		return ReadToken(dir)
	}
	if err != nil {
		return "", err
	}
	return value, nil
}

type scopeKey struct{}

// ReadOnly reports whether a request reached its handler with the read-only
// capability. Handlers use it to leave out what such a reader must not see.
func ReadOnly(ctx context.Context) bool {
	readOnly, _ := ctx.Value(scopeKey{}).(bool)
	return readOnly
}

// RequireToken applies to reads too: status can reveal private peer details.
// Browser-origin requests are rejected even if a token were supplied.
func RequireToken(token string, next http.Handler) http.Handler {
	return RequireTokens(token, nil, next)
}

// RequireTokens is RequireToken with a second, read-only capability, the one
// viewer returns at each request (nil or "" for none). With it a request may
// only do what ViewerAllows says, decided here, in front of every route, so a
// route added later is refused to it by default. An empty capability
// matches nothing.
func RequireTokens(full string, viewer func() string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Origin") != "" || (r.Header.Get("Sec-Fetch-Site") != "" && r.Header.Get("Sec-Fetch-Site") != "none") {
			http.Error(w, "browser access denied", http.StatusForbidden)
			return
		}
		current := ""
		if viewer != nil {
			current = viewer()
		}
		if current == full {
			current = ""
		}
		got := []byte(r.Header.Get(TokenHeader))
		// Both compares always run, each in constant time.
		isFull := subtle.ConstantTimeCompare(got, []byte(full)) == 1
		isViewer := subtle.ConstantTimeCompare(got, []byte(current)) == 1
		switch {
		case full != "" && isFull:
			next.ServeHTTP(w, r)
		case current != "" && isViewer:
			if !ViewerAllows(r.Method, r.URL) {
				http.Error(w, needsAdministrator, http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), scopeKey{}, true)))
		default:
			http.Error(w, "local API credential required", http.StatusUnauthorized)
		}
	})
}

// Transport adds the private capability only to the daemon's local address.
// It uses the full capability, and only where Windows denies this user that
// file the read-only one, which it sends only for requests that capability
// may make. A full capability that is missing, unsafe or damaged is an error.
type Transport struct {
	StateDir string
	Base     http.RoundTripper
}

func (t Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "http" || (r.URL.Host != "mnetd" && r.URL.Host != "127.0.0.1:47373") {
		return nil, fmt.Errorf("refusing non-local daemon address")
	}
	token, err := ReadToken(t.StateDir)
	if errors.Is(err, errDamaged) {
		return nil, ErrDamagedCredential
	}
	if err != nil && !errors.Is(err, errDenied) {
		return nil, ErrCredential
	}
	if err != nil {
		// A signed-in person beside the daemon's LocalSystem service may
		// still read status and the session peers.
		viewer, viewerErr := ReadViewerToken(t.StateDir)
		if viewerErr != nil {
			return nil, ErrCredential
		}
		if !ViewerAllows(r.Method, r.URL) {
			if r.Body != nil {
				r.Body.Close()
			}
			return nil, ErrNeedsAdministrator
		}
		token = viewer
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
