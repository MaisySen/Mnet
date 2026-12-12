package dns

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The forwarding target was read from the resolver file once per process. A
// laptop that moved to another network kept forwarding to the previous
// network's resolver, which is usually unreachable from the new one, until
// the daemon restarted.
func TestUpstreamFollowsResolverFileChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resolv.conf")
	write := func(body string) {
		t.Helper()
		// Replace by rename, as resolver managers do.
		next := path + ".next"
		if err := os.WriteFile(next, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(next, path); err != nil {
			t.Fatal(err)
		}
	}
	clock := time.Unix(1700000000, 0)
	source := &upstreamSource{path: path, now: func() time.Time { return clock }}

	write("nameserver 192.0.2.1\n")
	if got := source.current(); got != "192.0.2.1:53" {
		t.Fatalf("first network: %s", got)
	}
	write("# moved\nnameserver 198.51.100.7\n")
	if got := source.current(); got != "192.0.2.1:53" {
		t.Fatalf("file was checked again inside the minimum interval: %s", got)
	}
	clock = clock.Add(upstreamRecheck)
	if got := source.current(); got != "198.51.100.7:53" {
		t.Fatalf("second network was not picked up: %s", got)
	}

	// Same size, rewritten in place: the modification time still differs.
	clock = clock.Add(upstreamRecheck)
	if err := os.WriteFile(path, []byte("# moved\nnameserver 198.51.100.9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, clock, clock); err != nil {
		t.Fatal(err)
	}
	if got := source.current(); got != "198.51.100.9:53" {
		t.Fatalf("in-place rewrite was not picked up: %s", got)
	}

	// A resolver file that goes away falls back, and its return is noticed.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(upstreamRecheck)
	if got := source.current(); got != defaultUpstream {
		t.Fatalf("missing file: %s", got)
	}
	write("nameserver 192.0.2.53\n")
	clock = clock.Add(upstreamRecheck)
	if got := source.current(); got != "192.0.2.53:53" {
		t.Fatalf("restored file: %s", got)
	}
}

// An unchanged file is not read again: forwarding stays one stat per interval.
func TestUpstreamUnchangedFileIsNotReread(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resolv.conf")
	if err := os.WriteFile(path, []byte("nameserver 192.0.2.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(1700000000, 0)
	if err := os.Chtimes(path, clock.Add(-time.Hour), clock.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	source := &upstreamSource{path: path, now: func() time.Time { return clock }}
	if got := source.current(); got != "192.0.2.1:53" {
		t.Fatal(got)
	}
	for range 5 {
		clock = clock.Add(upstreamRecheck)
		if got := source.current(); got != "192.0.2.1:53" {
			t.Fatal(got)
		}
	}
	if source.reads != 1 {
		t.Fatalf("unchanged resolver file was read %d times", source.reads)
	}
	// A clock that steps backwards must not freeze the choice.
	clock = clock.Add(-24 * time.Hour)
	if err := os.WriteFile(path, []byte("nameserver 192.0.2.99\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := source.current(); got != "192.0.2.99:53" {
		t.Fatalf("backward clock step froze the upstream: %s", got)
	}
}

// Two writes inside one timestamp step can leave the same size and time. A
// file that was just modified when it was read is therefore read once more.
func TestUpstreamRereadsAFileThatWasFreshWhenRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resolv.conf")
	clock := time.Unix(1700000000, 0)
	put := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, clock, clock); err != nil {
			t.Fatal(err)
		}
	}
	source := &upstreamSource{path: path, now: func() time.Time { return clock }}
	put("nameserver 192.0.2.1\n")
	if got := source.current(); got != "192.0.2.1:53" {
		t.Fatal(got)
	}
	put("nameserver 192.0.2.2\n") // same size, same timestamp
	clock = clock.Add(upstreamRecheck)
	if got := source.current(); got != "192.0.2.2:53" {
		t.Fatalf("same-timestamp rewrite was missed: %s", got)
	}
	clock = clock.Add(upstreamRecheck)
	source.current()
	if source.reads != 2 {
		t.Fatalf("settled file was read %d times", source.reads)
	}
}
