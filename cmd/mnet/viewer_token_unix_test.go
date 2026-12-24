//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"testing"

	"fintex.au/mnet/internal/localapi"
)

// asPerson changes nothing on Unix: mnet runs as the daemon's own user, who
// can read the full capability, and there is no fallback for anybody else.
func asPerson(*testing.T, string) {}

// A full capability other users can read is refused, by status too.
func TestCLIFailsClosedOnAnUnsafeTokenMode(t *testing.T) {
	dir := t.TempDir()
	if _, err := localapi.EnsureToken(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "local-api-token"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliFailsClosed(t, dir)
}
