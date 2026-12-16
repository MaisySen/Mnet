package control

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// realisticRegistry is a registry of count devices in one workspace
// network, each with the fields a phone enrolled through Multies has:
// random keys and credentials (which do not compress), two endpoints, the
// owner and device names, a key expiry and timestamps.
func realisticRegistry(t *testing.T, count int) storeData {
	t.Helper()
	data := emptyStoreData()
	network := &netmap.Network{ID: newID("net"), Name: "ws-fixture-workspace", CreatedAt: time.Now().UTC(), WorkspaceID: "ws_fixture_workspace", WorkspaceName: "Fixture Workspace"}
	data.Networks[network.ID] = network
	used := map[string]bool{}
	cursor := 0
	for i := 0; i < count; i++ {
		key := make([]byte, 32)
		rand.Read(key)
		var ip string
		var err error
		cursor, ip, err = nextMeshIP(cursor, (1<<22)-2, used)
		if err != nil {
			t.Fatal(err)
		}
		used[ip] = true
		now := time.Now().UTC()
		expiry := now.Add(DefaultKeyExpiry)
		n := &netmap.Node{
			ID: newID("node"), NetworkID: network.ID, Name: fmt.Sprintf("fixture-phone-%d", i), PubKey: base64.StdEncoding.EncodeToString(key),
			IPv4: ip, Endpoints: []string{fmt.Sprintf("192.0.2.%d:41641", i%250), fmt.Sprintf("198.51.100.%d:%d", i%250, 20000+i)},
			Approved: true, CreatedAt: now, LastSeen: now, KeyExpiry: &expiry,
			EnrollmentID: "enr_" + newStateID(), OwnerID: fmt.Sprintf("user_fixture_%06d", i/3), OwnerName: fmt.Sprintf("Fixture Person %d", i/3),
			DeviceName: fmt.Sprintf("Fixture Phone %d", i), Platform: "android",
		}
		data.Nodes[n.ID] = n
		data.NodeTokens[n.ID] = newToken()
	}
	data.NextIP[network.ID] = cursor
	return data
}

// The sealed registry for 100, 1,000 and 3,000 devices, recorded in the
// test log, and the 3,000 device registry must fit under the limit.
func TestRemoteBlobSizeForAFleet(t *testing.T) {
	key := mustStateKey(t, newStateKeyText(t))
	for _, count := range []int{100, 1000, 3000} {
		data := realisticRegistry(t, count)
		// Exactly what Multies stores: endpoints left out.
		view := (&Store{data: data}).storedViewLocked(true)
		raw, err := json.Marshal(&view)
		if err != nil {
			t.Fatal(err)
		}
		blob, err := sealState(key, fixtureScope, stateEnvelope{Generation: 1, Data: raw})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%5d devices: %7d characters sealed (%4.1f%% of %d), %8d bytes of JSON, %4d characters per device", count, len(blob), float64(len(blob))*100/stateMaxChars, stateMaxChars, len(raw), len(blob)/count)
		if count == 3000 && len(blob) >= stateMaxChars {
			t.Fatalf("3,000 devices do not fit: %d characters", len(blob))
		}
	}
}

// /healthz says where the state is; /admin/api/metrics reports the store.
func TestRemoteHealthAndMetricsShowTheState(t *testing.T) {
	f := newRemote(t, newFakeMulties(t), newStateKeyText(t))
	if rec := serve(f.s, "GET", "/healthz", nil, nil); rec.Code != 200 || rec.Header().Get("X-Mnet-State") != "loading" {
		t.Fatalf("healthz loading: %d %q", rec.Code, rec.Header().Get("X-Mnet-State"))
	}
	if !f.boot(t) {
		t.Fatal("not ready")
	}
	if rec := serve(f.s, "GET", "/healthz", nil, nil); rec.Code != 200 || rec.Header().Get("X-Mnet-State") != "ready" || rec.Body.String() != "ok\n" {
		t.Fatalf("healthz ready: %d %q", rec.Code, rec.Header().Get("X-Mnet-State"))
	}
	f.clock.Advance(90 * time.Minute)
	cookie := adminSession(t, f.s)
	m := adminGet(t, f.s, cookie, "/admin/api/metrics")
	if m["state_store"] != "multies" || m["state_mode"] != "ready" || m["state_generation"] != float64(1) || m["state_epoch"] != float64(1) {
		t.Fatalf("metrics %v", m)
	}
	if ms, _ := m["state_last_saved_ms"].(float64); ms <= 0 {
		t.Fatalf("state_last_saved_ms %v", m["state_last_saved_ms"])
	}
	if chars, _ := m["state_blob_chars"].(float64); chars < 60 {
		t.Fatalf("state_blob_chars %v", m["state_blob_chars"])
	}
	if hours, _ := m["awake_hours_this_month"].(float64); hours < 1.4 || hours > 1.6 {
		t.Fatalf("awake_hours_this_month %v after 90 minutes", m["awake_hours_this_month"])
	}
	for _, k := range []string{"state_save_failures", "state_budget_refused"} {
		if m[k] != float64(0) {
			t.Fatalf("%s %v", k, m[k])
		}
	}

	// The awake count is carried in the stored state to the next server.
	if _, err := f.st.CreateNetwork("carry"); err != nil {
		t.Fatal(err)
	}
	next := newRemote(t, f.fake, f.key)
	next.clock.Advance(90 * time.Minute)
	if !next.boot(t) {
		t.Fatal("not ready")
	}
	if got := next.st.remote.status().Awake.AwakeS; got < 5400 {
		t.Fatalf("awake seconds after a restart: %d", got)
	}
	// A new month starts from zero.
	next.clock.Advance(31 * 24 * time.Hour)
	if got := next.st.remote.status().Awake; got.Month != "2027-01" || got.AwakeS > 31*24*3600 {
		t.Fatalf("new month: %+v", got)
	}

	// The state file reports itself too.
	file, _, _ := multiesServer(t, newFakeMulties(t))
	if m := adminGet(t, file, adminSession(t, file), "/admin/api/metrics"); m["state_store"] != "file" || m["state_mode"] != "ready" {
		t.Fatalf("file metrics %v", m)
	}
	if rec := serve(file, "GET", "/healthz", nil, nil); rec.Header().Get("X-Mnet-State") != "" {
		t.Fatal("the state file server reports a state mode")
	}
}

// With the state in Multies the host's files do not last: each audit event
// is also one JSON line on standard output. Nothing secret is in it.
func TestRemoteAuditEventsGoToStandardOutput(t *testing.T) {
	f := readyRemote(t)
	f.s.auditStdout = true
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stdout
	os.Stdout = write
	func() {
		defer func() { os.Stdout = saved }()
		adminSession(t, f.s)
		f.s.audit(nil, "fixture_event", "admin", "fixture detail", true)
	}()
	write.Close()
	out, _ := io.ReadAll(read)
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		t.Fatalf("audit lines on standard output: %q", out)
	}
	for _, line := range lines {
		var ev auditEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil || ev.Event == "" {
			t.Fatalf("not one JSON event per line: %q", line)
		}
	}
	if !strings.Contains(string(out), `"event":"fixture_event"`) || !strings.Contains(string(out), `"event":"admin_login"`) {
		t.Fatalf("events missing: %s", out)
	}
	if strings.Contains(string(out), f.key) || strings.Contains(string(out), fixtureServiceSecret) || strings.Contains(string(out), "fixture-admin") {
		t.Fatal("a secret reached standard output")
	}
}
