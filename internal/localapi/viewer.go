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
	value, err := c.refreshViewer()
	if err != nil {
		c.viewer.Store(nil)
		return fmt.Errorf("local API viewer token %s: %w", viewerTokenPath(c.dir), err)
	}
	c.viewer.Store(&value)
	return nil
}

func (c *Capabilities) refreshViewer() (string, error) {
	path := viewerTokenPath(c.dir)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		// None yet, as after a first start or an upgrade.
		value, err := newViewer(c.full)
		if err != nil {
			return "", err
		}
		err = privatefs.WriteNewInteractiveReadable(path, []byte(value))
		if err == nil {
			return value, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
		// Another creator was first: check what it wrote.
		info, err = os.Lstat(path)
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("not a regular file and not changed; remove it, and mnetd makes a new one")
	}
	if err := privatefs.ProtectFile(path); err != nil {
		return "", err
	}
	data, err := readTokenFile(path, viewerSize)
	switch {
	case err == nil && viewerMatches(c.full, string(data)):
		if err := privatefs.ProtectInteractiveReadable(path); err != nil {
			return "", err
		}
		return string(data), nil
	case err == nil || errors.Is(err, errDamaged):
		// Read, and not this full capability's: damaged, left by an earlier
		// full capability, or a copy of the full one. It stays private.
		value, err := newViewer(c.full)
		if err != nil {
			return "", err
		}
		if err := privatefs.WriteInteractiveReadable(path, []byte(value)); err != nil {
			return "", fmt.Errorf("could not replace a value that is not this daemon's: %w", err)
		}
		return value, nil
	default:
		return "", fmt.Errorf("could not be read, left as it is: %w", err)
	}
}

// KeepViewer tries RefreshViewer once now and then, in the background,
// every interval while no read-only capability is available, until ctx
// ends. It logs a new failure and a recovery, not each repeat of a failure.
func (c *Capabilities) KeepViewer(ctx context.Context, interval time.Duration, logf func(format string, args ...any)) {
	last := ""
	try := func() {
		if err := c.RefreshViewer(); err != nil {
			if err.Error() != last {
				logf("mnetd: read-only local API capability unavailable, trying again every %s: %v", interval, err)
				last = err.Error()
			}
			return
		}
		if last != "" {
			logf("mnetd: read-only local API capability available again")
			last = ""
		}
	}
	try()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if c.Viewer() == "" {
				try()
			}
		}
	}()
}
