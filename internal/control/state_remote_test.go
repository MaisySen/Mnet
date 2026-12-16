package control

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

// remoteFixture is a control server whose registry the fake Multies keeps.
type remoteFixture struct {
	fake  *fakeMultiesService
	key   string
	dir   string
	s     *Server
	st    *Store
	clock *fakeClock
}

type remoteOption func(*RemoteStateOptions)

// newRemote makes a server on fake's state, not yet loaded. Instances made
// with the same fake share one stored state.
func newRemote(t *testing.T, fake *fakeMultiesService, key string, opts ...remoteOption) *remoteFixture {
	t.Helper()
	dir := t.TempDir()
	o := RemoteStateOptions{MultiesURL: fake.srv.URL, MultiesSecret: fixtureServiceSecret, Scope: fixtureScope, Key: key, DefaultNetwork: "home"}
	for _, opt := range opts {
		opt(&o)
	}
	st, err := NewRemoteStore(filepath.Join(dir, "state.json"), o)
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{now: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	st.remote.now = clock.Now
	st.remote.usage = usageMeter{since: clock.Now()}
	st.remote.backoff = []time.Duration{5 * time.Millisecond}
	st.remote.client.readTimeout = 2 * time.Second
	st.remote.client.writeTimeout = 2 * time.Second
	s, _, err := NewServerWithOptions(st, relay.NewHub(), "https://control.test", "fixture-admin", ServerOptions{MultiesURL: fake.srv.URL, MultiesSecret: fixtureServiceSecret})
	if err != nil {
		t.Fatal(err)
	}
	s.auditStdout = false
	s.multies.now = clock.Now
	s.multies.policy.Now = clock.Now
	s.multies.lastOK = clock.Now()
	s.multies.leftDelays = []time.Duration{0, time.Millisecond, time.Millisecond}
	t.Cleanup(s.multies.leftWG.Wait)
	return &remoteFixture{fake: fake, key: key, dir: dir, s: s, st: st, clock: clock}
}

// boot runs one pass of loading and reports whether it finished.
func (f *remoteFixture) boot(t *testing.T) bool {
	t.Helper()
	return f.s.bootStateOnce(context.Background())
}

func (f *remoteFixture) mode() stateMode { return f.st.remote.currentMode() }

// waitMode waits until the server reaches want.
func (f *remoteFixture) waitMode(t *testing.T, want stateMode) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for f.mode() != want {
		if time.Now().After(deadline) {
			t.Fatalf("mode %s, want %s", f.mode(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// stored opens the newest stored blob with the fixture's key.
func (f *remoteFixture) stored(t *testing.T) (storeData, fakeStateRow) {
	t.Helper()
	row := f.fake.state.headRow(fixtureScope)
	if row.data == "" {
		t.Fatal("nothing stored")
	}
	env, _, err := openState(stateKeys{current: mustStateKey(t, f.key)}, fixtureScope, row.data, row.generation)
	if err != nil {
		t.Fatal(err)
	}
	data, err := loadStateData(env.Data)
	if err != nil {
		t.Fatal(err)
	}
	return data, row
}

func networkNames(data storeData) []string {
	var names []string
	for _, n := range data.Networks {
		names = append(names, n.Name)
	}
	return names
}

// gatedRoutes are requests to routes that must say "starting" while the
// state is not ready: every route but /healthz, / and the Multies config.
func gatedRoutes(node netmap.JoinResponse) []*http.Request {
	nodeReq := func(method, path, body string) *http.Request {
		r := httptest.NewRequest(method, "https://control.test"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Node-ID", node.NodeID)
		r.Header.Set("X-Node-Token", node.NodeToken)
		return r
	}
	service := func(method, path, body string) *http.Request {
		r := httptest.NewRequest(method, "https://control.test"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+fixtureServiceSecret)
		return r
	}
	return []*http.Request{
		nodeReq("GET", "/api/map", ""),
		nodeReq("GET", "/api/map?wait=1&since=0", ""),
		nodeReq("GET", "/api/join/status?node_id="+node.NodeID+"&token="+node.NodeToken, ""),
		nodeReq("POST", "/api/endpoints", `{"endpoints":["192.0.2.1:41641"]}`),
		nodeReq("POST", "/api/leave", ""),
		nodeReq("GET", "/api/relay/ws", ""),
		nodeReq("POST", "/api/join", `{"network":"home","name":"phone","pubkey":"`+base64.StdEncoding.EncodeToString(make([]byte, 32))+`"}`),
		nodeReq("POST", "/api/multies/enroll/begin", `{"pubkey":"`+base64.StdEncoding.EncodeToString(make([]byte, 32))+`"}`),
		nodeReq("POST", "/api/multies/enroll", `{}`),
		service("GET", "/api/multies/presence?workspace_id=ws_fixture_a", ""),
		service("POST", "/api/multies/revoked", `{"enrollment_ids":["enr_0001"]}`),
		nodeReq("POST", "/admin/api/login", `{"password":"fixture-admin"}`),
		nodeReq("GET", "/admin/api/state", ""),
		nodeReq("GET", "/admin", ""),
		nodeReq("GET", "/invite", ""),
		nodeReq("GET", "/join/approve?node_id=x", ""),
		nodeReq("GET", "/account/", ""),
		nodeReq("GET", "/no-such-page", ""),
	}
}

// assertStarting checks every gated route answers 503 "starting" with
// Retry-After, and none 401, 403 or 404; the ungated ones answer.
func assertStarting(t *testing.T, s *Server, node netmap.JoinResponse, retry string) {
	t.Helper()
	for _, r := range gatedRoutes(node) {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, r)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != retry || !strings.Contains(rec.Body.String(), startingMessage) {
			t.Errorf("%s %s while not ready: %d %q %s", r.Method, r.URL.Path, rec.Code, rec.Header().Get("Retry-After"), rec.Body)
		}
	}
	rec := serve(s, "GET", "/healthz", nil, nil)
	if rec.Code != 200 || rec.Body.String() != "ok\n" || rec.Header().Get("X-Mnet-Revision") == "" || rec.Header().Get("X-Mnet-State") == "ready" {
		t.Errorf("healthz while not ready: %d %q %q", rec.Code, rec.Body, rec.Header().Get("X-Mnet-State"))
	}
	if rec := serve(s, "GET", "/api/multies/config", nil, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"enabled":true`) {
		t.Errorf("config while not ready: %d %s", rec.Code, rec.Body)
	}
	if rec := serve(s, "GET", "/", nil, nil); rec.Code != 200 {
		t.Errorf("landing page while not ready: %d", rec.Code)
	}
}

// An answer from Multies that is not a readable state never makes the
// server ready, never writes, and never starts it empty.
func TestRemoteBootNeverServesAnUnreadableState(t *testing.T) {
	key := newStateKeyText(t)
	other := newStateKeyText(t)
	cases := map[string]func(f *fakeStateStore){
		"401":          func(f *fakeStateStore) { f.getStatus = 401 },
		"404":          func(f *fakeStateStore) { f.getStatus = 404 },
		"429":          func(f *fakeStateStore) { f.getStatus = 429 },
		"500":          func(f *fakeStateStore) { f.getStatus = 500 },
		"timeout":      func(f *fakeStateStore) { f.getDelay = time.Second },
		"bad checksum": func(f *fakeStateStore) { f.badChecksum = true },
		"garbage":      func(f *fakeStateStore) { f.getBody = "TU5T" + strings.Repeat("A", 100) },
		"other key": func(f *fakeStateStore) {
			f.getBody = sealedWith(t, other, `{"networks":{},"nodes":{},"auth_keys":{},"node_tokens":{},"next_ip":{}}`)
		},
	}
	for name, apply := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newFakeMulties(t)
			fake.state.set(func(s *fakeStateStore) {
				s.rows[fixtureScope] = []fakeStateRow{{generation: 3, epoch: 1, writeID: newStateID(), data: sealedWith(t, key, `{"networks":{},"nodes":{},"auth_keys":{},"node_tokens":{},"next_ip":{}}`)}}
			})
			fake.state.set(apply)
			f := newRemote(t, fake, key)
			f.st.remote.client.readTimeout = 100 * time.Millisecond
			for i := 0; i < 3; i++ {
				if f.boot(t) {
					t.Fatal("became ready")
				}
			}
			if f.mode() != modeLoading || fake.state.putCount() != 0 || len(f.st.Networks()) != 0 {
				t.Fatalf("mode %s, %d writes, networks %v", f.mode(), fake.state.putCount(), networkNames(f.st.data))
			}
			assertStarting(t, f.s, netmap.JoinResponse{NodeID: "node-x", NodeToken: "token-x"}, "5")
			if fake.state.putCount() != 0 {
				t.Fatal("a request while loading wrote to Multies")
			}
		})
	}
}

func sealedWith(t *testing.T, keyText, data string) string {
	t.Helper()
	blob, err := sealState(mustStateKey(t, keyText), fixtureScope, stateEnvelope{Generation: 3, Data: json.RawMessage(data)})
	if err != nil {
		t.Fatal(err)
	}
	return blob
}

// No state in Multies: the server makes its registry from the state file
// or the default network and stores it as generation 1 by a claim before
// it serves.
func TestRemoteBootWithoutStateStartsFromTheFileOrTheDefaultNetwork(t *testing.T) {
	key := newStateKeyText(t)

	fake := newFakeMulties(t)
	f := newRemote(t, fake, key)
	if !f.boot(t) || f.mode() != modeReady {
		t.Fatalf("not ready: %s", f.mode())
	}
	data, row := f.stored(t)
	p := fake.state.lastPut()
	if fake.state.putCount() != 1 || !p.claim || p.base != 0 || row.generation != 1 || row.epoch != 1 {
		t.Fatalf("first write %+v, head %d/%d", p, row.generation, row.epoch)
	}
	if names := networkNames(data); len(names) != 1 || names[0] != "home" {
		t.Fatalf("stored networks %v", names)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "state.json")); !os.IsNotExist(err) {
		t.Fatal("the state file was written")
	}

	// A state file that reads as a state is imported, never written.
	fake = newFakeMulties(t)
	f = newRemote(t, fake, key)
	file, err := Open(filepath.Join(f.dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.CreateNetwork("imported"); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(f.dir, "state.json"))
	if !f.boot(t) {
		t.Fatal("not ready")
	}
	data, _ = f.stored(t)
	if names := networkNames(data); len(names) != 1 || names[0] != "imported" {
		t.Fatalf("imported networks %v", names)
	}
	after, _ := os.ReadFile(filepath.Join(f.dir, "state.json"))
	if !bytes.Equal(before, after) {
		t.Fatal("the state file changed")
	}

	// One that does not read as a state is left alone; start empty.
	fake = newFakeMulties(t)
	f = newRemote(t, fake, key)
	os.WriteFile(filepath.Join(f.dir, "state.json"), []byte("not json"), 0600)
	if !f.boot(t) {
		t.Fatal("not ready")
	}
	if data, _ = f.stored(t); len(data.Networks) != 1 {
		t.Fatalf("networks %v", networkNames(data))
	}
}

// Multies holds no state although devices are enrolled: stay loading,
// unless the operator forces a start.
func TestRemoteStateMissingStaysLoadingUnlessForced(t *testing.T) {
	key := newStateKeyText(t)
	fake := newFakeMulties(t)
	fake.state.set(func(s *fakeStateStore) { s.active = true })
	f := newRemote(t, fake, key)
	for i := 0; i < 3; i++ {
		if f.boot(t) {
			t.Fatal("ready although the state is missing")
		}
	}
	if f.mode() != modeLoading || fake.state.putCount() != 0 || len(f.st.Networks()) != 0 {
		t.Fatalf("mode %s, %d writes", f.mode(), fake.state.putCount())
	}
	for _, forced := range fake.state.force {
		if forced {
			t.Fatal("force sent without MNET_STATE_INIT_FORCE")
		}
	}
	assertStarting(t, f.s, netmap.JoinResponse{NodeID: "node-x", NodeToken: "token-x"}, "5")

	forced := newRemote(t, fake, key, func(o *RemoteStateOptions) { o.InitForce = true })
	if !forced.boot(t) || forced.mode() != modeReady {
		t.Fatalf("forced start: %s", forced.mode())
	}
	if last := fake.state.force[len(fake.state.force)-1]; !last {
		t.Fatal("forced read did not say so")
	}
	if row := fake.state.headRow(fixtureScope); row.generation != 1 {
		t.Fatalf("forced start stored generation %d", row.generation)
	}
}

// A key from a rotation reads the state; the next write uses the current key.
func TestRemotePreviousKeyReadsAndTheNextWriteUsesTheCurrentKey(t *testing.T) {
	old, current := newStateKeyText(t), newStateKeyText(t)
	fake := newFakeMulties(t)
	first := newRemote(t, fake, old)
	if !first.boot(t) {
		t.Fatal("not ready")
	}
	rotated := newRemote(t, fake, current, func(o *RemoteStateOptions) { o.PreviousKey = old })
	if !rotated.boot(t) {
		t.Fatal("previous key did not read the state")
	}
	if _, err := rotated.st.CreateNetwork("after-rotation"); err != nil {
		t.Fatal(err)
	}
	row := fake.state.headRow(fixtureScope)
	if _, _, err := openState(stateKeys{current: mustStateKey(t, current)}, fixtureScope, row.data, row.generation); err != nil {
		t.Fatalf("the write after rotation is not readable with the current key alone: %v", err)
	}
	// Without the previous key the old blob is named as a key mismatch.
	fake2 := newFakeMulties(t)
	fake2.state.set(func(s *fakeStateStore) {
		s.rows[fixtureScope] = []fakeStateRow{{generation: 1, epoch: 1, writeID: newStateID(), data: sealedWith(t, old, `{"networks":{},"nodes":{},"auth_keys":{},"node_tokens":{},"next_ip":{}}`)}}
	})
	if newRemote(t, fake2, current).boot(t) {
		t.Fatal("a state sealed with another key was loaded")
	}
}
