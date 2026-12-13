package control

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"fintex.au/mnet/internal/relay"
)

func auditServer(t *testing.T) *Server {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := NewServer(st, relay.NewHub(), "https://control.example.test", "pw")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The audit log records client addresses, device names and network names.
// A log left behind by an older build, a restore or a copy can be readable
// by other local users; opening it must tighten it like the state file.
func TestExistingAuditLogIsMadePrivateWhenOpened(t *testing.T) {
	s := auditServer(t)
	if err := os.WriteFile(s.auditPath, []byte("{\"event\":\"earlier\"}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(s.auditPath, 0644); err != nil {
			t.Fatal(err)
		}
	}
	s.audit(nil, "fixture", "admin", "first", true)
	info, err := os.Stat(s.auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("existing audit log left at %v", info.Mode().Perm())
	}
	raw, err := os.ReadFile(s.auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"earlier"`) || !strings.Contains(string(raw), `"first"`) {
		t.Fatalf("audit history lost or event not appended: %s", raw)
	}
	// Rotation by an outside tool replaces the file; the replacement is
	// protected again on the next event, not only once per process.
	if err = os.Remove(s.auditPath); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(s.auditPath, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err = os.Chmod(s.auditPath, 0644); err != nil {
			t.Fatal(err)
		}
	}
	s.audit(nil, "fixture", "admin", "after-rotation", true)
	info, err = os.Stat(s.auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("rotated audit log left at %v", info.Mode().Perm())
	}
	if raw, _ = os.ReadFile(s.auditPath); !strings.Contains(string(raw), "after-rotation") {
		t.Fatalf("event after rotation not written: %s", raw)
	}
}

func TestNewAuditLogIsPrivate(t *testing.T) {
	s := auditServer(t)
	s.audit(nil, "fixture", "admin", "first", true)
	info, err := os.Stat(s.auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("new audit log created at %v", info.Mode().Perm())
	}
}

// The state file refuses a linked destination; the audit log beside it must
// not append to whatever a link planted at its path points to.
func TestAuditLogDoesNotFollowALink(t *testing.T) {
	s := auditServer(t)
	target := filepath.Join(t.TempDir(), "elsewhere.txt")
	if err := os.WriteFile(target, []byte("untouched\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, s.auditPath); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	s.audit(nil, "fixture", "admin", "through-link", true)
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "untouched\n" {
		t.Fatalf("audit event written through a link: %s", raw)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0644 {
		t.Fatalf("link target permissions changed to %v", info.Mode().Perm())
	}
}

// An audit log that cannot be written must be found at start-up, not when
// the first event is silently dropped. An existing log is also tightened
// before the server answers anything.
func TestServerChecksAnExistingAuditLogAtStartup(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	logPath := st.Path() + ".audit.jsonl"
	if err = os.WriteFile(logPath, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err = os.Chmod(logPath, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err = NewServer(st, relay.NewHub(), "https://control.example.test", "pw"); err != nil {
		t.Fatalf("existing regular audit log refused: %v", err)
	}
	if info, err := os.Stat(logPath); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatalf("existing audit log not tightened at start-up: %v %v", info.Mode().Perm(), err)
	}
	if err = os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere.txt")
	if err = os.WriteFile(target, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(target, logPath); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	if _, _, err = NewServer(st, relay.NewHub(), "https://control.example.test", "pw"); err == nil || !strings.Contains(err.Error(), "audit log") {
		t.Fatalf("server started with an audit log it will not write to: %v", err)
	}
}
