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
)

var ErrCredential = errors.New("local API capability unavailable; use the daemon state directory")

// ErrNeedsAdministrator: only the read-only capability could be read, and the
// request needs more than it allows. The request was not sent.
var ErrNeedsAdministrator = errors.New(needsAdministrator)

const needsAdministrator = "this needs an administrator: run the command elevated"

const TokenHeader = "X-Mnet-Local-Token"

func tokenPath(dir string) string { return filepath.Join(dir, "local-api-token") }

// viewerTokenPath holds the read-only capability. On Windows every program
// in a signed-in person's session may read it; elsewhere it is as private as
// the full one.
func viewerTokenPath(dir string) string { return filepath.Join(dir, "local-api-viewer-token") }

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

// Tokens are the daemon's two local capabilities: Full allows the whole
// local API; Viewer allows only what ViewerAllows says.
type Tokens struct {
	Full, Viewer string
}

// ReadToken reads a bounded local capability. Platform-specific readers verify
// the opened file; Unix additionally requires current-user owner-only mode.
func ReadToken(dir string) (string, error) {
	return readCapability(tokenPath(dir))
}

// ReadViewerToken reads the read-only capability, checked like ReadToken.
func ReadViewerToken(dir string) (string, error) {
	return readCapability(viewerTokenPath(dir))
}

func readCapability(path string) (string, error) {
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

func newCapability() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// EnsureToken creates a stable, owner-only capability for the daemon and CLI.
func EnsureToken(dir string) (string, error) {
	if err := privatefs.EnsureDir(dir); err != nil {
		return "", err
	}
	token, exists, err := existingToken(dir)
	if err != nil || exists {
		return token, err
	}
	value, err := newCapability()
	if err != nil {
		return "", err
	}
	return publishToken(dir, value)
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

// EnsureTokens is EnsureToken plus the read-only capability, which has the
// same strength and lives as long as the full one: it is kept while the full
// token is kept, and made new whenever the full token is made new.
func EnsureTokens(dir string) (Tokens, error) {
	if err := privatefs.EnsureDir(dir); err != nil {
		return Tokens{}, err
	}
	full, exists, err := existingToken(dir)
	if err != nil {
		return Tokens{}, err
	}
	if !exists {
		// A new full capability. The viewer one is replaced first, so that no
		// crash can leave a new full token beside the old viewer token.
		viewer, err := newCapability()
		if err != nil {
			return Tokens{}, err
		}
		if err := writeViewerToken(dir, viewer, true); err != nil {
			return Tokens{}, err
		}
		value, err := newCapability()
		if err != nil {
			return Tokens{}, err
		}
		if full, err = publishToken(dir, value); err != nil {
			return Tokens{}, err
		}
		if full == value {
			return Tokens{Full: full, Viewer: viewer}, nil
		}
		// Another creator published first; it replaced the viewer capability
		// before that, and whichever replacement came last is the one on
		// disk. Use what is there.
	}
	viewer, err := ensureViewerToken(dir, full)
	if err != nil {
		return Tokens{}, err
	}
	return Tokens{Full: full, Viewer: viewer}, nil
}

// ensureViewerToken keeps a usable viewer capability beside an existing full
// one and makes one where there is none, as after an upgrade. A damaged one,
// or one equal to the full capability, grants nothing a new one does not and
// is replaced; a link or other non-regular file needs the operator's eye.
func ensureViewerToken(dir, full string) (string, error) {
	path := viewerTokenPath(dir)
	info, err := os.Lstat(path)
	switch {
	case os.IsNotExist(err):
		viewer, err := newCapability()
		if err != nil {
			return "", err
		}
		err = writeViewerToken(dir, viewer, false)
		if errors.Is(err, os.ErrExist) {
			return ensureViewerToken(dir, full)
		}
		if err != nil {
			return "", err
		}
		return viewer, nil
	case err != nil:
		return "", err
	case !info.Mode().IsRegular():
		return "", fmt.Errorf("local API viewer token %s is not a regular file and was not changed; stop mnetd, remove it and start mnetd again to create a new one", path)
	}
	if err := privatefs.ProtectInteractiveReadable(path); err != nil {
		return "", err
	}
	if viewer, err := ReadViewerToken(dir); err == nil && viewer != full {
		return viewer, nil
	}
	viewer, err := newCapability()
	if err != nil {
		return "", err
	}
	if err := writeViewerToken(dir, viewer, true); err != nil {
		return "", err
	}
	return viewer, nil
}

// writeViewerToken publishes the read-only capability complete or not at
// all, with its DACL set before the name appears. replace says whether an
// existing file is replaced or reported as os.ErrExist.
func writeViewerToken(dir, value string, replace bool) error {
	path := viewerTokenPath(dir)
	var err error
	if replace {
		err = privatefs.WriteInteractiveReadable(path, []byte(value))
	} else {
		err = privatefs.WriteNewInteractiveReadable(path, []byte(value))
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("local API viewer token %s: %w", path, err)
	}
	return err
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
	return RequireTokens(token, "", next)
}

// RequireTokens is RequireToken with a second, read-only capability. With
// viewer a request may only do what ViewerAllows says, decided here, in front
// of every route, so a route added later is refused to it by default. An
// empty capability matches nothing.
func RequireTokens(full, viewer string, next http.Handler) http.Handler {
	if viewer == full {
		viewer = ""
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Origin") != "" || (r.Header.Get("Sec-Fetch-Site") != "" && r.Header.Get("Sec-Fetch-Site") != "none") {
			http.Error(w, "browser access denied", http.StatusForbidden)
			return
		}
		got := []byte(r.Header.Get(TokenHeader))
		// Both compares always run, each in constant time.
		isFull := subtle.ConstantTimeCompare(got, []byte(full)) == 1
		isViewer := subtle.ConstantTimeCompare(got, []byte(viewer)) == 1
		switch {
		case full != "" && isFull:
			next.ServeHTTP(w, r)
		case viewer != "" && isViewer:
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
// It prefers the full capability and falls back to the read-only one, which
// it sends only for requests that capability may make.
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
		// A person who cannot open the full capability, as on Windows where
		// the daemon is a LocalSystem service, may still read status and the
		// session peers.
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
