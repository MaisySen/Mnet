//go:build !windows

package localapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestReadTokenRefusesPublicModeWithoutChangingIt(t *testing.T) {
	dir := t.TempDir()
	path := tokenPath(dir)
	if err := os.WriteFile(path, []byte(strings.Repeat("a", 64)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadToken(dir); err == nil {
		t.Fatal("publicly readable local capability accepted")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0644 {
		t.Fatal("read changed file permissions", info, err)
	}
}

func TestReadTokenRefusesFIFOAndOversizeWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	path := tokenPath(dir)
	if err := unix.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := ReadToken(dir); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("FIFO accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("FIFO read blocked")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("a", 1<<20)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadToken(dir); err == nil {
		t.Fatal("oversize capability accepted")
	}
	target := filepath.Join(dir, "other")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadToken(dir); err == nil {
		t.Fatal("linked capability accepted")
	}
}

// On Unix there is no fallback to the viewer capability at all: whatever
// refuses the full one, the file system included, fails closed.
func TestTransportNeverFallsBackOnUnix(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(path string) error
		// root: only root can set it up. person: root would not be refused.
		root, person bool
	}{
		{name: "readable by everyone", do: func(path string) error { return os.Chmod(path, 0644) }},
		{name: "readable by the group", do: func(path string) error { return os.Chmod(path, 0640) }},
		{name: "denied by its mode", do: func(path string) error { return os.Chmod(path, 0) }, person: true},
		{name: "another owner", do: func(path string) error { return os.Chown(path, 1, -1) }, root: true},
		{name: "pipe", do: func(path string) error {
			if err := os.Remove(path); err != nil {
				return err
			}
			return unix.Mkfifo(path, 0600)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if isRoot := os.Geteuid() == 0; tc.root && !isRoot || tc.person && isRoot {
				t.Skipf("does not apply to user %d", os.Geteuid())
			}
			dir := t.TempDir()
			c := prepared(t, dir)
			if err := tc.do(tokenPath(dir)); err != nil {
				t.Fatal(err)
			}
			failsClosed(t, dir, c.Full(), ErrCredential)
		})
	}
}
