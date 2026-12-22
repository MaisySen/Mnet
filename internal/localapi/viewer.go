package localapi

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"fintex.au/mnet/internal/privatefs"
)

// viewerTokenPath holds the read-only capability. On Windows every program
// in a signed-in person's session may read it; elsewhere it is as private as
// the full one.
func viewerTokenPath(dir string) string { return filepath.Join(dir, "local-api-viewer-token") }

// viewerSize is the read-only capability's length on disk: 32 random bytes
// and their HMAC-SHA256 under the full capability, in hex.
const viewerSize = 128

const viewerLabel = "mnet local API read-only capability v1\x00"

// The binding makes the viewer value belong to one full capability. A value
// left by an earlier full capability, because a program held the file open
// while that was rotated, is then recognised as not this one's at any later
// start, from its content alone.
func viewerMAC(full string, random []byte) []byte {
	key, _ := hex.DecodeString(full)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(viewerLabel))
	mac.Write(random)
	return mac.Sum(nil)
}

func newViewer(full string) (string, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(random[:]) + hex.EncodeToString(viewerMAC(full, random[:])), nil
}

// viewerMatches reports whether value is a read-only capability made for full.
func viewerMatches(full, value string) bool {
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != viewerSize/2 || !validFull(full) {
		return false
	}
	return hmac.Equal(raw[32:], viewerMAC(full, raw[:32]))
}

// ReadViewerToken reads the read-only capability, checked like ReadToken.
// Only the daemon, which holds the full capability, can check the binding.
func ReadViewerToken(dir string) (string, error) {
	b, err := readTokenFile(viewerTokenPath(dir), viewerSize)
	if err != nil {
		return "", err
	}
	if _, err := hex.DecodeString(string(b)); err != nil {
		return "", errDamaged
	}
	return string(b), nil
}

// RefreshViewer makes the read-only capability available if it can, and
// otherwise leaves none, so that whatever is in the file authenticates
// nothing. It only ever reads, checks or writes the viewer file, never the
// full one. A file that cannot be opened or read is left as it is, since
// any program in the session may hold it open; only content that was read
// and is not this full capability's viewer value is replaced. The content is
// read under the private DACL and the session may read it only once it has
// been found to be the right value.
func (c *Capabilities) RefreshViewer() error {
	return c.refreshContext(context.Background())
}

// refreshContext is RefreshViewer that changes no file once ctx is over. A
// file operation under way is not interrupted.
func (c *Capabilities) refreshContext(ctx context.Context) error {
	value, err := c.refreshViewer(ctx)
	if err != nil {
		c.viewer.Store(nil)
		return fmt.Errorf("local API viewer token %s: %w", viewerTokenPath(c.dir), err)
	}
	c.viewer.Store(&value)
	return nil
}

// What kept the read-only capability away, as a fixed category: the details
// of a failure, such as the random name of a temporary file, change from try
// to try while the cause does not.
const (
	viewerUnchecked   = "could not be checked"
	viewerCreate      = "could not be created"
	viewerNotRegular  = "not a regular file and not changed; remove it, and mnetd makes a new one"
	viewerUnprotected = "could not set its permissions"
	viewerUnread      = "could not be read, left as it is"
	viewerUnreplaced  = "could not replace a value that is not this daemon's"
)

type viewerError struct {
	kind string
	err  error
}

func (e *viewerError) Error() string {
	if e.err == nil {
		return e.kind
	}
	return e.kind + ": " + e.err.Error()
}

func (e *viewerError) Unwrap() error { return e.err }

func viewerFail(kind string, err error) error { return &viewerError{kind: kind, err: err} }

// viewerFailure is the category of a RefreshViewer error.
func viewerFailure(err error) string {
	if err == nil {
		return ""
	}
	var v *viewerError
	if errors.As(err, &v) {
		return v.kind
	}
	return err.Error()
}

func (c *Capabilities) refreshViewer(ctx context.Context) (string, error) {
	path := viewerTokenPath(c.dir)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		// None yet, as after a first start or an upgrade.
		value, err := newViewer(c.full)
		if err != nil {
			return "", viewerFail(viewerCreate, err)
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		err = privatefs.WriteNewInteractiveReadable(path, []byte(value))
		if err == nil {
			return value, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", viewerFail(viewerCreate, err)
		}
		// Another creator was first: check what it wrote.
		info, err = os.Lstat(path)
	}
	if err != nil {
		return "", viewerFail(viewerUnchecked, err)
	}
	if !info.Mode().IsRegular() {
		return "", viewerFail(viewerNotRegular, nil)
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err := privatefs.ProtectFile(path); err != nil {
		return "", viewerFail(viewerUnprotected, err)
	}
	data, err := readTokenFile(path, viewerSize)
	if ctx.Err() != nil {
		// The file stays private; the next start looks at it again.
		return "", ctx.Err()
	}
	switch {
	case err == nil && viewerMatches(c.full, string(data)):
		if err := privatefs.ProtectInteractiveReadable(path); err != nil {
			return "", viewerFail(viewerUnprotected, err)
		}
		return string(data), nil
	case err == nil || errors.Is(err, errDamaged):
		// Read, and not this full capability's: damaged, left by an earlier
		// full capability, or a copy of the full one. It stays private.
		value, err := newViewer(c.full)
		if err != nil {
			return "", viewerFail(viewerUnreplaced, err)
		}
		if err := privatefs.WriteInteractiveReadable(path, []byte(value)); err != nil {
			return "", viewerFail(viewerUnreplaced, err)
		}
		return value, nil
	default:
		return "", viewerFail(viewerUnread, err)
	}
}

// KeepViewer tries RefreshViewer at once and then every interval while no
// read-only capability is available, until ctx ends. It runs in the
// caller's goroutine, so start it with go: a file operation may block, for
// example on a handle a program in the session holds, and nothing may wait
// for it without a bound. Once ctx has ended it begins no further change to
// the file. It logs each new category of failure and a recovery, not each
// repeat of a failure.
func (c *Capabilities) KeepViewer(ctx context.Context, interval time.Duration, logf func(format string, args ...any)) {
	refresh := c.refresh
	if refresh == nil {
		refresh = func() error { return c.refreshContext(ctx) }
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	last := ""
	for {
		if ctx.Err() != nil {
			return
		}
		if c.Viewer() == "" {
			err := refresh()
			if ctx.Err() != nil {
				return
			}
			switch {
			case err != nil && viewerFailure(err) != last:
				logf("mnetd: read-only local API capability unavailable, trying again every %s: %v", interval, err)
				last = viewerFailure(err)
			case err == nil && last != "":
				logf("mnetd: read-only local API capability available again")
				last = ""
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
