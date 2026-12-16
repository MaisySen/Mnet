package control

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"fintex.au/mnet/internal/netmap"
)

// readyRemote is a server that has loaded (and stored) an empty registry
// with the network "home".
func readyRemote(t *testing.T) *remoteFixture {
	t.Helper()
	f := newRemote(t, newFakeMulties(t), newStateKeyText(t))
	if !f.boot(t) {
		t.Fatal("not ready")
	}
	return f
}

func fixturePubKey(n int) string {
	b := make([]byte, 32)
	b[0], b[1] = byte(n), byte(n>>8)
	b[31] = 0x40
	return base64.StdEncoding.EncodeToString(b)
}

func (f *remoteFixture) durableHash() [32]byte {
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	return f.st.durableHashLocked()
}

func joinBody(network, name string, key int, authKey string) string {
	body, _ := json.Marshal(netmap.JoinRequest{Network: network, Name: name, PubKey: fixturePubKey(key), AuthKey: authKey})
	return string(body)
}

// Every route of persistence_http_test.go, with the state in Multies and
// Multies failing every write: a generic 500, nothing changed, nothing
// from upstream in the answer, and after the first failure no further
// call to Multies for five seconds.
func TestRemoteFailedSavesAreServerFaultsWithoutDetail(t *testing.T) {
	f := readyRemote(t)
	st := f.st
	network := st.Network("home")
	key, err := st.CreateAuthKey(network.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := st.Join(netmap.JoinRequest{Network: "home", Name: "waiting", PubKey: fixturePubKey(1)})
	if err != nil {
		t.Fatal(err)
	}
	member, err := st.Join(netmap.JoinRequest{Network: "home", Name: "member", PubKey: fixturePubKey(2), AuthKey: key.Key, Routes: []string{"10.9.0.0/24"}})
	if err != nil {
		t.Fatal(err)
	}
	phone := newFixtureDevice(t).enrollVia(t, f.s, f.fake, "fixture-code-0000000001", teamA)
	cookie := adminSession(t, f.s)
	before := f.durableHash()
	f.fake.state.set(func(s *fakeStateStore) { s.putStatus = http.StatusInternalServerError })
	puts := f.fake.state.putCount()

	check := func(name string, rec *httptest.ResponseRecorder, want int) {
		t.Helper()
		if rec.Code != want {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body, want)
		}
		body := rec.Body.String()
		if strings.Contains(body, "fixture upstream detail") || strings.Contains(body, "HTTP 500") || strings.Contains(body, "Multies state") || strings.Contains(body, f.dir) {
			t.Errorf("%s: upstream detail disclosed: %s", name, body)
		}
		var answer netmap.APIError
		if want != 200 && (json.Unmarshal(rec.Body.Bytes(), &answer) != nil || answer.Error == "") {
			t.Errorf("%s: no readable reason: %s", name, body)
		}
	}
	for _, c := range []struct{ name, method, path, body string }{
		{"create network", "POST", "/admin/api/networks", `{"name":"second"}`},
		{"create auth key", "POST", "/admin/api/authkeys", `{"network_id":"` + network.ID + `","note":"n"}`},
		{"delete auth key", "POST", "/admin/api/authkeys/delete", `{"id":"` + key.ID + `"}`},
		{"approve", "POST", "/admin/api/nodes/approve", `{"node_id":"` + waiting.NodeID + `"}`},
		{"deny", "POST", "/admin/api/nodes/deny", `{"node_id":"` + waiting.NodeID + `"}`},
		{"remove", "POST", "/admin/api/nodes/delete", `{"node_id":"` + member.NodeID + `"}`},
		{"expire", "POST", "/admin/api/nodes/expire", `{"node_id":"` + member.NodeID + `"}`},
		{"approve route", "POST", "/admin/api/nodes/routes", `{"node_id":"` + member.NodeID + `","route":"10.9.0.0/24","approve":true}`},
		{"save policy", "PUT", "/admin/api/acl", `{"network_id":"` + network.ID + `","rules":[{"src":"*","dst":"*"}]}`},
		{"save sign-in rule", "PUT", "/admin/api/networks/sso", `{"network_id":"` + network.ID + `","allowed_email_domains":["example.test"],"allowed_subjects":[]}`},
		{"grant membership", "POST", "/admin/api/memberships", `{"network_id":"` + network.ID + `","issuer":"https://issuer.example.test","subject":"s","allow":true}`},
		{"remove network", "POST", "/admin/api/networks/delete", `{"network_id":"` + network.ID + `"}`},
	} {
		r := httptest.NewRequest(c.method, "https://control.test"+c.path, strings.NewReader(c.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://control.test")
		r.AddCookie(cookie)
		rec := httptest.NewRecorder()
		f.s.Handler().ServeHTTP(rec, r)
		want := http.StatusInternalServerError
		if c.name == "remove network" {
			want = http.StatusConflict // it still has devices: refused before any save
		}
		check(c.name, rec, want)
	}

	// Device routes.
	check("join", serve(f.s, "POST", "/api/join", joinBody("home", "newcomer", 3, ""), nil), 500)
	check("leave", serve(f.s, "POST", "/api/leave", nil, nodeHeadersFor(*member)), 500)
	// An endpoint report is volatile: it is not stored on its own, so it
	// cannot fail.
	check("endpoints", serve(f.s, "POST", "/api/endpoints", `{"endpoints":["192.0.2.7:41641"]}`, nodeHeadersFor(*member)), 200)

	// Multies routes.
	ids := enrollmentIDs(st)
	// A revocation is answered once the device is denied in memory; its
	// removal waits for a later round (see multies_denied_test.go).
	check("multies revoked", serve(f.s, "POST", "/api/multies/revoked", map[string][]string{"enrollment_ids": {ids[phone.NodeID]}}, map[string]string{"Authorization": "Bearer " + fixtureServiceSecret}), 200)
	if code, _ := mapFor(t, f.s, phone.JoinResponse); code != http.StatusUnauthorized {
		t.Errorf("revoked device after a failed removal: %d", code)
	}
	tablet := newFixtureDevice(t)
	f.fake.approve("fixture-code-0000000002", fakeApproval{workspaceID: teamA.workspaceID, workspaceName: teamA.workspaceName, userID: teamA.userID, userName: teamA.userName, challenge: fixtureChallenge()})
	nonce, proof := tablet.begin(t, f.s)
	rec := serve(f.s, "POST", "/api/multies/enroll", tablet.handoffBody(nonce, proof, "fixture-code-0000000002", teamA.workspaceID), nil)
	check("multies enroll", rec, 500)
	if !strings.Contains(rec.Body.String(), enrollNotSaved) {
		t.Errorf("multies enroll answer: %s", rec.Body)
	}

	if after := f.durableHash(); after != before {
		t.Fatal("a failed save changed the registry")
	}
	// Two tries of the first write; after it, five seconds of fail-fast.
	if got := f.fake.state.putCount() - puts; got != 2 {
		t.Fatalf("%d writes reached Multies, want the first write and its one retry", got)
	}
	f.clock.Advance(stateFailFast + time.Second)
	if _, err := st.CreateNetwork("later"); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("after fail-fast: %v", err)
	}
	if got := f.fake.state.putCount() - puts; got != 4 {
		t.Fatalf("after the fail-fast window Multies was not asked again: %d writes", got)
	}
	// Multies answers again: changes are stored.
	f.fake.state.set(func(s *fakeStateStore) { s.putStatus = 0 })
	f.clock.Advance(stateFailFast + time.Second)
	if _, err := st.CreateNetwork("second"); err != nil {
		t.Fatal(err)
	}
	if data, _ := f.stored(t); len(data.Networks) != 3 {
		t.Fatalf("stored networks %v", networkNames(data))
	}
}

// A join answers only after its device and credential are stored.
func TestRemoteJoinTokenIsStoredBeforeTheReply(t *testing.T) {
	f := readyRemote(t)
	key, err := f.st.CreateAuthKey(f.st.Network("home").ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	hold, holding := make(chan struct{}), make(chan struct{}, 4)
	f.fake.state.set(func(s *fakeStateStore) { s.hold, s.holding = hold, holding })
	replied := make(chan *httptest.ResponseRecorder, 1)
	go func() { replied <- serve(f.s, "POST", "/api/join", joinBody("home", "phone", 1, key.Key), nil) }()
	select {
	case <-holding:
	case <-time.After(5 * time.Second):
		t.Fatal("the join did not write to Multies")
	}
	select {
	case rec := <-replied:
		t.Fatalf("the join answered before its write was stored: %d", rec.Code)
	case <-time.After(100 * time.Millisecond):
	}
	f.fake.state.set(func(s *fakeStateStore) { s.hold = nil })
	close(hold)
	rec := <-replied
	var resp netmap.JoinResponse
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || resp.NodeToken == "" {
		t.Fatalf("join: %d %s", rec.Code, rec.Body)
	}
	data, _ := f.stored(t)
	if data.NodeTokens[resp.NodeID] != resp.NodeToken {
		t.Fatal("the stored state does not hold the credential the device was given")
	}
}

// Last-seen times and endpoints are not stored on their own: an endpoint
// report, a repeated join with the device's credential and a map poll
// cause no write. The 10 minute flush and the flush on SIGTERM store them.
func TestRemoteVolatileChangesWaitForAFlush(t *testing.T) {
	f := readyRemote(t)
	key, err := f.st.CreateAuthKey(f.st.Network("home").ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	member, err := f.st.Join(netmap.JoinRequest{Network: "home", Name: "member", PubKey: fixturePubKey(1), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	puts := f.fake.state.putCount()
	headers := nodeHeadersFor(*member)
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"endpoints":      serve(f.s, "POST", "/api/endpoints", `{"endpoints":["192.0.2.1:41641","198.51.100.2:41641"]}`, headers),
		"same endpoints": serve(f.s, "POST", "/api/endpoints", `{"endpoints":["192.0.2.1:41641","198.51.100.2:41641"]}`, headers),
		"repeat join":    serve(f.s, "POST", "/api/join", joinBody("home", "member", 1, ""), headers),
		"map":            serve(f.s, "GET", "/api/map", nil, headers),
	} {
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if got := f.fake.state.putCount(); got != puts {
		t.Fatalf("volatile changes wrote %d times", got-puts)
	}

	if err := f.st.FlushState(false); err != nil {
		t.Fatal(err)
	}
	if got := f.fake.state.putCount(); got != puts+1 {
		t.Fatalf("flush wrote %d times", got-puts)
	}
	data, _ := f.stored(t)
	// The flush stores last-seen times; endpoints are never stored.
	if n := data.Nodes[member.NodeID]; n.LastSeen.IsZero() || len(n.Endpoints) != 0 {
		t.Fatalf("flushed device %+v", n)
	}
	if err := f.st.FlushState(false); err != nil || f.fake.state.putCount() != puts+1 {
		t.Fatal("a flush with nothing new wrote")
	}

	// The flush on SIGTERM tries once.
	serve(f.s, "GET", "/api/map", nil, headers)
	f.fake.state.set(func(s *fakeStateStore) { s.putStatus = http.StatusServiceUnavailable })
	f.s.FlushStateOnStop()
	if got := f.fake.state.putCount(); got != puts+2 {
		t.Fatalf("the stop flush tried %d times, want once", got-puts-1)
	}
	f.fake.state.set(func(s *fakeStateStore) { s.putStatus = 0 })
	f.clock.Advance(stateFailFast + time.Second)
	f.s.FlushStateOnStop()
	if got := f.fake.state.putCount(); got != puts+3 {
		t.Fatalf("the stop flush did not store: %d", got-puts)
	}

	// The timer flushes while volatile changes wait, and only then.
	serve(f.s, "GET", "/api/map", nil, headers)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go f.s.RunStateFlush(ctx, 10*time.Millisecond)
	deadline := time.Now().Add(5 * time.Second)
	for f.fake.state.putCount() != puts+4 {
		if time.Now().After(deadline) {
			t.Fatal("the flush timer did not store waiting changes")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if got := f.fake.state.putCount(); got != puts+4 {
		t.Fatalf("the flush timer wrote %d times with nothing waiting", got-puts-4)
	}

	// A join that presents a reusable key counts a use of it, which is
	// durable: it is stored.
	serve(f.s, "POST", "/api/join", joinBody("home", "member", 1, key.Key), headers)
	if got := f.fake.state.putCount(); got != puts+5 {
		t.Fatalf("a keyed repeat join wrote %d times", got-puts-4)
	}
}

// The registry lock is released while a write is in flight: relay
// decisions, map polls and credential checks do not wait for Multies.
func TestRemoteReadsDoNotWaitForAHeldWrite(t *testing.T) {
	f := readyRemote(t)
	key, err := f.st.CreateAuthKey(f.st.Network("home").ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.st.Join(netmap.JoinRequest{Network: "home", Name: "a", PubKey: fixturePubKey(1), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.st.Join(netmap.JoinRequest{Network: "home", Name: "b", PubKey: fixturePubKey(2), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	hold, holding := make(chan struct{}), make(chan struct{}, 4)
	f.fake.state.set(func(s *fakeStateStore) { s.hold, s.holding = hold, holding })
	done := make(chan error, 1)
	go func() { _, err := f.st.CreateNetwork("held"); done <- err }()
	select {
	case <-holding:
	case <-time.After(5 * time.Second):
		t.Fatal("no write started")
	}
	timed := func(name string, op func() bool) {
		t.Helper()
		start := time.Now()
		ok := op()
		if took := time.Since(start); took > 500*time.Millisecond || !ok {
			t.Errorf("%s while a write is held: ok=%v after %s", name, ok, took)
		}
	}
	timed("RelayAllowed", func() bool { return f.st.RelayAllowed(a.NodeID, fixturePubKey(2)) })
	timed("RelayAdmitted", func() bool { return f.st.RelayAdmitted(b.NodeID, f.st.Network("home").ID, fixturePubKey(2)) })
	timed("map poll", func() bool { return serve(f.s, "GET", "/api/map", nil, nodeHeadersFor(*a)).Code == 200 })
	timed("join status", func() bool {
		return serve(f.s, "GET", "/api/join/status?node_id="+b.NodeID+"&token="+b.NodeToken, nil, nil).Code == 200
	})
	f.fake.state.set(func(s *fakeStateStore) { s.hold = nil })
	close(hold)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A write stored whose answer was lost: the retry with the same write id
// is answered as stored. When both answers are lost, the next write meets
// a newer generation, the server loads the stored state again and holds
// the change after all.
func TestRemoteLostAnswers(t *testing.T) {
	f := readyRemote(t)
	f.fake.state.set(func(s *fakeStateStore) { s.storeThenFail = 1 })
	before := f.fake.state.putCount()
	if _, err := f.st.CreateNetwork("second"); err != nil {
		t.Fatalf("one lost answer: %v", err)
	}
	f.fake.state.mu.Lock()
	tries := append([]fakeStatePut(nil), f.fake.state.puts[before:]...)
	f.fake.state.mu.Unlock()
	if len(tries) != 2 || tries[0].writeID != tries[1].writeID || tries[0].status != 503 || tries[1].status != 200 {
		t.Fatalf("tries %+v", tries)
	}

	f.fake.state.set(func(s *fakeStateStore) { s.storeThenFail = 2 })
	if _, err := f.st.CreateNetwork("third"); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("two lost answers: %v", err)
	}
	if f.st.Network("third") != nil {
		t.Fatal("a change whose save failed is visible")
	}
	if data, _ := f.stored(t); len(data.Networks) != 3 {
		t.Fatalf("the fake did not store the write: %v", networkNames(data))
	}
	f.clock.Advance(stateFailFast + time.Second)
	if _, err := f.st.CreateNetwork("fourth"); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("write on an old generation: %v", err)
	}
	if last := f.fake.state.lastPut(); last.status != http.StatusPreconditionFailed {
		t.Fatalf("expected a conflict, got %d", last.status)
	}
	f.waitMode(t, modeReady)
	if f.st.Network("third") == nil || f.st.Network("fourth") != nil {
		t.Fatalf("after reloading: networks %v", networkNames(f.st.data))
	}
	if _, err := f.st.CreateNetwork("fifth"); err != nil {
		t.Fatalf("write after reloading: %v", err)
	}
}

func dialRelay(t *testing.T, srv *httptest.Server, node netmap.JoinResponse) *websocket.Conn {
	t.Helper()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/relay/ws?node_id=" + node.NodeID + "&token=" + node.NodeToken
	c, resp, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("relay dial: %v (%d)", err, code)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// Two servers on one stored state: the second claims it on its first
// request; the first, at its next write, rolls back, answers 503 and never
// 401, closes its relay connections, and loads the state again when asked
// 120 seconds later.
func TestRemoteTwoInstancesOnlyOneServes(t *testing.T) {
	fake := newFakeMulties(t)
	key := newStateKeyText(t)
	a := newRemote(t, fake, key)
	if !a.boot(t) {
		t.Fatal("first not ready")
	}
	authKey, err := a.st.CreateAuthKey(a.st.Network("home").ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	phone, err := a.st.Join(netmap.JoinRequest{Network: "home", Name: "phone", PubKey: fixturePubKey(1), AuthKey: authKey.Key})
	if err != nil {
		t.Fatal(err)
	}
	cookie := adminSession(t, a.s)
	httpA := httptest.NewServer(a.s.Handler())
	defer httpA.Close()
	relayConn := dialRelay(t, httpA, *phone)
	deadline := time.Now().Add(5 * time.Second)
	for !a.s.hub.OnlineNodes()[phone.NodeID] {
		if time.Now().After(deadline) {
			t.Fatal("relay not attached")
		}
		time.Sleep(5 * time.Millisecond)
	}
	poll := make(chan *httptest.ResponseRecorder, 1)
	version := a.st.Version()
	go func() {
		poll <- serve(a.s, "GET", fmt.Sprintf("/api/map?wait=1&since=%d", version), nil, nodeHeadersFor(*phone))
	}()

	b := newRemote(t, fake, key)
	if !b.boot(t) {
		t.Fatal("second not ready")
	}
	if rec := serve(b.s, "GET", "/api/map", nil, nodeHeadersFor(*phone)); rec.Code != 200 {
		t.Fatalf("second server's first request: %d %s", rec.Code, rec.Body)
	}
	if row := fake.state.headRow(fixtureScope); row.epoch != 2 {
		t.Fatalf("the second server did not claim: epoch %d", row.epoch)
	}

	rec := adminCall(a.s, cookie, "/admin/api/networks", `{"name":"from-a"}`)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "2" || !strings.Contains(rec.Body.String(), startingMessage) {
		t.Fatalf("superseded write: %d %q %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body)
	}
	if a.mode() != modeSuperseded || a.st.Network("from-a") != nil {
		t.Fatalf("mode %s; change kept %v", a.mode(), a.st.Network("from-a") != nil)
	}
	if data, _ := b.stored(t); len(data.Networks) != 1 {
		t.Fatalf("the refused write was stored: %v", networkNames(data))
	}
	select {
	case got := <-poll:
		if got.Code != http.StatusServiceUnavailable || got.Header().Get("Retry-After") != "2" {
			t.Fatalf("long poll on the superseded server: %d %s", got.Code, got.Body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the long poll was not woken")
	}
	relayConn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := relayConn.ReadMessage(); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Fatalf("relay connection still open on the superseded server: %v", err)
	}
	assertStarting(t, a.s, *phone, "2")

	a.clock.Advance(stateSupersededWait)
	if rec := serve(a.s, "GET", "/api/map", nil, nodeHeadersFor(*phone)); rec.Code != 503 || rec.Header().Get("Retry-After") != "5" {
		t.Fatalf("first request after 120 s: %d %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	a.waitMode(t, modeReady)
	if rec := serve(a.s, "GET", "/api/map", nil, nodeHeadersFor(*phone)); rec.Code != 200 {
		t.Fatalf("after reloading: %d %s", rec.Code, rec.Body)
	}
	// The first server claimed again; the second is superseded at its
	// next write.
	if _, err := b.st.CreateNetwork("from-b"); !errors.Is(err, ErrNotSaved) || b.mode() != modeSuperseded {
		t.Fatalf("second after the first claimed again: %v %s", err, b.mode())
	}
}

// Devices enrolled through Multies that come back from the stored state
// wait for a check: until one succeeds they get 503 and are nobody's peer.
// A device Multies no longer allows is removed in the check that runs
// before the server is ready, and never gets a map.
func TestRemoteRestoredMultiesDevicesWaitForACheck(t *testing.T) {
	fake := newFakeMulties(t)
	key := newStateKeyText(t)
	a := newRemote(t, fake, key)
	if !a.boot(t) {
		t.Fatal("not ready")
	}
	keep := newFixtureDevice(t).enrollVia(t, a.s, fake, "fixture-code-0000000001", teamA)
	later := newFixtureDevice(t).enrollVia(t, a.s, fake, "fixture-code-0000000002", teamA)
	ids := enrollmentIDs(a.st)

	fake.set("check", http.StatusInternalServerError)
	b := newRemote(t, fake, key)
	if !b.boot(t) {
		t.Fatal("a failed check kept the server from starting")
	}
	for _, d := range []enrolled{keep, later} {
		rec := serve(b.s, "GET", "/api/map", nil, nodeHeadersFor(d.JoinResponse))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" {
			t.Fatalf("unconfirmed device map: %d %s", rec.Code, rec.Body)
		}
		if rec := serve(b.s, "GET", "/api/relay/ws", nil, nodeHeadersFor(d.JoinResponse)); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("unconfirmed device relay: %d", rec.Code)
		}
	}
	if b.st.RelayAllowed(keep.NodeID, newFixtureDevice(t).pubKey) {
		t.Fatal("relay allowed for an unconfirmed device")
	}
	fake.set("check", 0)
	b.s.multiesRecheck(context.Background())
	code, m := mapFor(t, b.s, keep.JoinResponse)
	if code != 200 || len(m.Peers) != 1 {
		t.Fatalf("confirmed device: %d %+v", code, m)
	}

	// A third server starts while Multies no longer allows "later".
	fake.mu.Lock()
	fake.denied[ids[later.NodeID]] = true
	fake.mu.Unlock()
	c := newRemote(t, fake, key)
	if !c.boot(t) {
		t.Fatal("not ready")
	}
	if code, _ := mapFor(t, c.s, later.JoinResponse); code != http.StatusUnauthorized {
		t.Fatalf("denied device after start: %d", code)
	}
	if code, m := mapFor(t, c.s, keep.JoinResponse); code != 200 || len(m.Peers) != 0 {
		t.Fatalf("allowed device after start: %d %+v", code, m)
	}
	if data, _ := c.stored(t); data.Nodes[later.NodeID] != nil {
		t.Fatal("the removal at start was not stored")
	}
}

// Saves that begin on POST /api/join and /api/leave share a budget of 60
// and one more every 30 seconds. An empty budget refuses with 429 and
// nothing written; operator changes are never budgeted.
func TestRemoteSaveBudgetBoundsJoinsAndLeaves(t *testing.T) {
	f := readyRemote(t)
	key, err := f.st.CreateAuthKey(f.st.Network("home").ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	cookie := adminSession(t, f.s)
	join := func(i int) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://control.test/api/join", strings.NewReader(joinBody("home", fmt.Sprintf("d%d", i), i, key.Key)))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = fmt.Sprintf("198.51.100.%d:40000", i)
		rec := httptest.NewRecorder()
		f.s.Handler().ServeHTTP(rec, r)
		return rec
	}
	var joined []netmap.JoinResponse
	for i := 1; i <= stateSaveBudget; i++ {
		rec := join(i)
		var resp netmap.JoinResponse
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &resp) != nil {
			t.Fatalf("join %d: %d %s", i, rec.Code, rec.Body)
		}
		joined = append(joined, resp)
	}
	puts := f.fake.state.putCount()
	nodes := len(f.st.Snapshot().Nodes)
	rec := join(stateSaveBudget + 1)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "60" {
		t.Fatalf("join %d: %d %s", stateSaveBudget+1, rec.Code, rec.Body)
	}
	if f.fake.state.putCount() != puts || len(f.st.Snapshot().Nodes) != nodes {
		t.Fatal("a refused join wrote or kept its device")
	}
	if rec := serve(f.s, "POST", "/api/leave", nil, nodeHeadersFor(joined[0])); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("leave with the budget spent: %d %s", rec.Code, rec.Body)
	}
	if _, err := f.st.AuthorizeNode(joined[0].NodeID, joined[0].NodeToken); err != nil {
		t.Fatal("a refused leave removed the device")
	}
	if rec := adminCall(f.s, cookie, "/admin/api/nodes/delete", `{"node_id":"`+joined[1].NodeID+`"}`); rec.Code != 200 {
		t.Fatalf("operator removal with the budget spent: %d %s", rec.Code, rec.Body)
	}
	if f.fake.state.putCount() != puts+1 {
		t.Fatal("the operator removal was not stored")
	}
	f.clock.Advance(stateSaveRefill)
	if rec := join(stateSaveBudget + 2); rec.Code != 200 {
		t.Fatalf("join after the refill: %d %s", rec.Code, rec.Body)
	}
	metrics := adminGet(t, f.s, cookie, "/admin/api/metrics")
	if metrics["state_budget_refused"] != float64(2) {
		t.Fatalf("state_budget_refused %v", metrics["state_budget_refused"])
	}
}

func adminGet(t *testing.T, s *Server, cookie *http.Cookie, path string) map[string]any {
	t.Helper()
	r := httptest.NewRequest("GET", "https://control.test"+path, nil)
	r.AddCookie(cookie)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	var out map[string]any
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
	}
	return out
}

// A server that has loaded the state but not claimed it yet, while Multies
// does not answer writes: the first request's claim fails with 503 and the
// requests right after it do not each wait for another try.
func TestRemoteFailedClaimFailsFastForTheNextRequests(t *testing.T) {
	fake := newFakeMulties(t)
	key := newStateKeyText(t)
	first := newRemote(t, fake, key)
	if !first.boot(t) {
		t.Fatal("not ready")
	}
	f := newRemote(t, fake, key)
	if !f.boot(t) {
		t.Fatal("not ready")
	}
	fake.state.set(func(s *fakeStateStore) { s.putStatus = http.StatusServiceUnavailable })
	puts := fake.state.putCount()
	for i := 0; i < 5; i++ {
		rec := serve(f.s, "GET", "/admin/api/state", nil, nil)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" {
			t.Fatalf("request %d with the claim failing: %d %s", i, rec.Code, rec.Body)
		}
	}
	if got := fake.state.putCount() - puts; got != 2 {
		t.Fatalf("%d claim writes for five requests, want one claim and its retry", got)
	}
	fake.state.set(func(s *fakeStateStore) { s.putStatus = 0 })
	f.clock.Advance(stateFailFast + time.Second)
	if rec := serve(f.s, "GET", "/admin/api/state", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("after Multies answers again: %d %s", rec.Code, rec.Body)
	}
	if row := fake.state.headRow(fixtureScope); row.epoch != 2 {
		t.Fatalf("claim not stored: epoch %d", row.epoch)
	}
}

// The changes the route tests do not reach with a failing store: removing
// an empty network, expiring waiting requests, removing expired Multies
// devices and renewing Multies keys. Each is undone when Multies does not
// store it, and stored when it does.
func TestRemoteBackgroundChangesAreUndoneWhenNotStored(t *testing.T) {
	fake := newFakeMulties(t)
	f := newRemote(t, fake, newStateKeyText(t))
	if !f.boot(t) {
		t.Fatal("not ready")
	}
	spare, err := f.st.CreateNetwork("spare")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetPendingPolicy(PendingPolicy{MaxPerNetwork: 100, MaxAge: time.Hour}); err != nil {
		t.Fatal(err)
	}
	waiting, err := f.st.Join(netmap.JoinRequest{Network: "home", Name: "waiting", PubKey: fixturePubKey(1)})
	if err != nil {
		t.Fatal(err)
	}
	phone := newFixtureDevice(t).enrollVia(t, f.s, fake, "fixture-code-0000000001", teamA)
	old := newFixtureDevice(t).enrollVia(t, f.s, fake, "fixture-code-0000000002", teamA)
	soon := time.Now().UTC().Add(30 * 24 * time.Hour)
	setKeyExpiry(f.st, phone.NodeID, soon)
	setKeyExpiry(f.st, old.NodeID, time.Now().UTC().Add(-time.Minute))
	before := f.durableHash()

	fake.state.set(func(s *fakeStateStore) { s.putStatus = http.StatusInternalServerError })
	later := time.Now().Add(2 * time.Hour)
	if _, err := f.st.DeleteNetwork(spare.ID); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("remove network: %v", err)
	}
	if _, err := f.st.ExpirePending(later); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("expire waiting requests: %v", err)
	}
	if _, err := f.st.RemoveExpiredMulties(); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("remove expired Multies devices: %v", err)
	}
	if _, err := f.st.RenewMultiesExpiry(f.st.MultiesTargets()); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("renew Multies keys: %v", err)
	}
	if f.durableHash() != before {
		t.Fatal("a change that was not stored is still in the registry")
	}
	if f.st.Network(spare.ID) == nil || !keyExpiry(t, f.st, phone.NodeID).Equal(soon) {
		t.Fatal("a change that was not stored is visible")
	}
	if _, err := f.st.AuthorizeNode(waiting.NodeID, waiting.NodeToken); err != nil {
		t.Fatal("a waiting request was removed without being stored")
	}

	fake.state.set(func(s *fakeStateStore) { s.putStatus = 0 })
	f.clock.Advance(stateFailFast + time.Second)
	if _, err := f.st.DeleteNetwork(spare.ID); err != nil {
		t.Fatal(err)
	}
	if expired, err := f.st.ExpirePending(later); err != nil || len(expired) != 1 {
		t.Fatalf("expire waiting requests: %v %v", expired, err)
	}
	if removed, err := f.st.RemoveExpiredMulties(); err != nil || len(removed) != 1 {
		t.Fatalf("remove expired Multies devices: %v %v", removed, err)
	}
	if renewed, err := f.st.RenewMultiesExpiry(f.st.MultiesTargets()); err != nil || renewed != 1 {
		t.Fatalf("renew Multies keys: %d %v", renewed, err)
	}
	data, _ := f.stored(t)
	if data.Networks[spare.ID] != nil || data.Nodes[waiting.NodeID] != nil || data.Nodes[old.NodeID] != nil {
		t.Fatal("a stored change is missing from the stored state")
	}
	if got := data.Nodes[phone.NodeID].KeyExpiry; got == nil || got.Before(time.Now().Add(DefaultKeyExpiry-time.Hour)) {
		t.Fatalf("renewal not stored: %v", got)
	}
}
