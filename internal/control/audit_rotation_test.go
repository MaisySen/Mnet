package control

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"fintex.au/mnet/internal/relay"
)

func rotatingAuditServer(t *testing.T, maxBytes int64) *Server {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := NewServerWithOptions(st, relay.NewHub(), "https://control.example.test", "pw", ServerOptions{AuditMaxBytes: maxBytes})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// auditDetails returns the detail of every event in an audit file, failing
// on anything that is not one whole event per line.
func auditDetails(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 {
		return nil
	}
	if raw[len(raw)-1] != '\n' {
		t.Fatalf("%s does not end with a whole line", filepath.Base(path))
	}
	var details []string
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		var event auditEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("%s holds a broken line %q: %v", filepath.Base(path), line, err)
		}
		details = append(details, event.Detail)
	}
	return details
}

func privateRegular(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatalf("%s is %v, want a private regular file", filepath.Base(path), info.Mode())
	}
	return info.Size()
}

// The audit log gains a line for every join, sign-in and operator action
// and was never cut. With a limit, the line that would take the file past
// it starts a new file and the full one is kept once as <log>.1.
func TestAuditLogRotatesAtTheLimit(t *testing.T) {
	const limit = 1000
	s := rotatingAuditServer(t, limit)
	rotated := s.auditPath + ".1"
	written := 0
	write := func() {
		s.audit(nil, "fixture", "admin", fmt.Sprintf("event-%03d", written), true)
		written++
	}
	// Fill the first file until the next line starts a second one.
	for {
		write()
		if _, err := os.Lstat(rotated); err == nil {
			break
		}
		if written > 100 {
			t.Fatal("the log passed its limit many times over and was never rotated")
		}
	}
	old, current := auditDetails(t, rotated), auditDetails(t, s.auditPath)
	if len(current) != 1 || len(old) != written-1 || old[0] != "event-000" || current[0] != fmt.Sprintf("event-%03d", written-1) {
		t.Fatalf("after the first rotation the old file holds %v and the new one %v", old, current)
	}
	oldSize := privateRegular(t, rotated)
	if oldSize > limit || oldSize < limit-200 {
		t.Fatalf("the full file is %d bytes with a limit of %d", oldSize, limit)
	}
	privateRegular(t, s.auditPath)

	// The next full file replaces the kept one: at most two files, ever.
	firstRound := written
	for len(auditDetails(t, s.auditPath)) != 1 || written == firstRound {
		write()
		if written > 300 {
			t.Fatal("the second file never rotated")
		}
	}
	old, current = auditDetails(t, rotated), auditDetails(t, s.auditPath)
	if old[0] != fmt.Sprintf("event-%03d", firstRound-1) || len(old)+len(current) != written-(firstRound-1) {
		t.Fatalf("second rotation kept %v then %v", old, current)
	}
	privateRegular(t, rotated)
	if size := privateRegular(t, s.auditPath); size > limit {
		t.Fatalf("current log is %d bytes", size)
	}
	entries, err := os.ReadDir(filepath.Dir(s.auditPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".audit.jsonl") && entry.Name() != filepath.Base(s.auditPath) && entry.Name() != filepath.Base(rotated) {
			t.Fatalf("rotation left %s behind", entry.Name())
		}
	}
}

// Zero means no limit, which is also what a server built without the
// option gets: the file grows and is never renamed.
func TestAuditLogWithoutALimitIsNeverRotated(t *testing.T) {
	for _, s := range []*Server{rotatingAuditServer(t, 0), auditServer(t)} {
		for i := 0; i < 200; i++ {
			s.audit(nil, "fixture", "admin", strings.Repeat("d", 200), true)
		}
		if _, err := os.Lstat(s.auditPath + ".1"); !os.IsNotExist(err) {
			t.Fatalf("a log with no limit was rotated: %v", err)
		}
		if got := len(auditDetails(t, s.auditPath)); got != 200 {
			t.Fatalf("%d of 200 events kept", got)
		}
	}
}

func TestNegativeAuditLimitIsRefused(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = NewServerWithOptions(st, relay.NewHub(), "https://control.example.test", "pw", ServerOptions{AuditMaxBytes: -1})
	if err == nil || !strings.Contains(err.Error(), "cannot be negative") {
		t.Fatalf("negative audit limit: %v", err)
	}
}

// An event is never dropped to honour the limit. One that is larger than
// the limit by itself still gets written, alone in its file.
func TestAuditEventLargerThanTheLimitIsStillWritten(t *testing.T) {
	s := rotatingAuditServer(t, 64)
	for i := 0; i < 3; i++ {
		s.audit(nil, "fixture", "admin", fmt.Sprintf("large-%d-%s", i, strings.Repeat("d", 100)), true)
	}
	old, current := auditDetails(t, s.auditPath+".1"), auditDetails(t, s.auditPath)
	if len(old) != 1 || len(current) != 1 || !strings.HasPrefix(old[0], "large-1-") || !strings.HasPrefix(current[0], "large-2-") {
		t.Fatalf("oversized events: kept %v then %v", old, current)
	}
}

// Rotation renames onto <log>.1. Whatever a link planted there points to
// must not be written, replaced or have its permissions changed, and the
// event being recorded must not be lost because rotation was refused.
func TestAuditRotationDoesNotFollowALink(t *testing.T) {
	s := rotatingAuditServer(t, 300)
	target := filepath.Join(t.TempDir(), "elsewhere.txt")
	if err := os.WriteFile(target, []byte("untouched\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, s.auditPath+".1"); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	for i := 0; i < 20; i++ {
		s.audit(nil, "fixture", "admin", fmt.Sprintf("event-%03d", i), true)
	}
	if raw, err := os.ReadFile(target); err != nil || string(raw) != "untouched\n" {
		t.Fatalf("link target changed: %q %v", raw, err)
	}
	if info, err := os.Stat(target); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0644) {
		t.Fatalf("link target permissions changed: %v %v", info.Mode(), err)
	}
	if info, err := os.Lstat(s.auditPath + ".1"); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the planted link was replaced or followed: %v %v", info, err)
	}
	if got := auditDetails(t, s.auditPath); len(got) != 20 || got[19] != "event-019" {
		t.Fatalf("events were dropped while rotation was refused: %d kept", len(got))
	}
	privateRegular(t, s.auditPath)

	// The same for a directory: nothing can be renamed over it.
	other := rotatingAuditServer(t, 300)
	if err := os.Mkdir(other.auditPath+".1", 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		other.audit(nil, "fixture", "admin", fmt.Sprintf("event-%03d", i), true)
	}
	if got := auditDetails(t, other.auditPath); len(got) != 20 {
		t.Fatalf("events were dropped behind a directory: %d kept", len(got))
	}
	if entries, err := os.ReadDir(other.auditPath + ".1"); err != nil || len(entries) != 0 {
		t.Fatalf("something was written into the directory: %v %v", entries, err)
	}
}

// With a limit set, a kept file this server would refuse to replace is found
// at start-up, like the log itself, and an older kept file is made private.
func TestServerChecksAnExistingRotatedAuditLogAtStartup(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	kept := st.Path() + ".audit.jsonl.1"
	if err = os.WriteFile(kept, []byte("{\"event\":\"earlier\"}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err = os.Chmod(kept, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err = NewServerWithOptions(st, relay.NewHub(), "https://control.example.test", "pw", ServerOptions{AuditMaxBytes: 1 << 20}); err != nil {
		t.Fatalf("existing kept audit log refused: %v", err)
	}
	privateRegular(t, kept)
	if err = os.Remove(kept); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere.txt")
	if err = os.WriteFile(target, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(target, kept); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	if _, _, err = NewServerWithOptions(st, relay.NewHub(), "https://control.example.test", "pw", ServerOptions{AuditMaxBytes: 1 << 20}); err == nil || !strings.Contains(err.Error(), "audit log") {
		t.Fatalf("server started with a kept audit log it will not replace: %v", err)
	}
	// Without a limit nothing is ever renamed there, so it is not this server's concern.
	if _, _, err = NewServerWithOptions(st, relay.NewHub(), "https://control.example.test", "pw", ServerOptions{}); err != nil {
		t.Fatalf("a server that never rotates refused to start: %v", err)
	}
}
