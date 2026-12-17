package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/compat0100"
	"fintex.au/mnet/internal/multies"
	"fintex.au/mnet/internal/netmap"
)

var serviceHeaders = map[string]string{"Authorization": "Bearer " + fixtureServiceSecret}

func notice(id, sharing string) string {
	return `{"enrollments":[{"id":"` + id + `","sharing":` + sharing + `}]}`
}

// remotePair is a server with its state in Multies and two phones of two
// people, the first shared with the second.
func remotePair(t *testing.T) (f *remoteFixture, host, viewer enrolled, hostID string) {
	t.Helper()
	f = readyRemote(t)
	host = newFixtureDevice(t).enrollVia(t, f.s, f.fake, "fixture-code-0000000001", teamA)
	sam := teamA
	sam.userID, sam.userName = "user_fixture_2", "Sam"
	viewer = newFixtureDevice(t).enrollVia(t, f.s, f.fake, "fixture-code-0000000002", sam)
	hostID = enrollmentOf(f.s, host.NodeID)
	f.fake.share(hostID, sharingJSON(2, "Bidur's phone", ownGrant+`,{"kind":"person","id":"user_fixture_2","level":"control"}`))
	settle(t, f.s, f.fake, host.NodeID)
	if !f.relayed(viewer.NodeID, host.NodeID) {
		t.Fatal("fixture is not paired")
	}
	return f, host, viewer, hostID
}

func (f *remoteFixture) relayed(from, to string) bool {
	f.st.mu.Lock()
	key := f.st.data.Nodes[to].PubKey
	f.st.mu.Unlock()
	return f.st.RelayAllowed(from, key)
}

// A permission that is taken away ends at once: while another save is stuck,
// while its own save is stuck, and when its own save fails.
func TestTakingAccessAwayDoesNotWaitForASave(t *testing.T) {
	f, host, viewer, hostID := remotePair(t)
	holding := make(chan struct{}, 8)
	release := make(chan struct{})
	f.fake.state.set(func(s *fakeStateStore) { s.hold, s.holding = release, holding })
	go f.st.CreateNetwork("other")
	<-holding // the write lock is held by a save that does not end
	version := f.st.Version()
	answered := make(chan int, 1)
	go func() {
		answered <- serve(f.s, http.MethodPost, "/api/multies/sharing", notice(hostID, sharingJSON(3, "Bidur's phone", ownGrant)), serviceHeaders).Code
	}()
	deadline := time.Now().Add(time.Second)
	for f.relayed(viewer.NodeID, host.NodeID) {
		if time.Now().After(deadline) {
			t.Fatal("the relay still carries a pair that may not talk any more")
		}
		time.Sleep(time.Millisecond)
	}
	if _, m := mapFor(t, f.s, viewer.JoinResponse); len(m.Peers) != 0 {
		t.Fatalf("still in the map: %+v", m.Peers)
	}
	if f.st.Version() == version {
		t.Fatal("no long poll was woken")
	}
	f.fake.state.set(func(s *fakeStateStore) { s.hold = nil })
	close(release)
	if code := <-answered; code != 200 {
		t.Fatalf("notice: %d", code)
	}

	// Multies takes no more writes: the next change counts all the same and
	// is stored once writes work again.
	f.fake.share(hostID, sharingJSON(4, "Bidur's phone", ""))
	f.fake.state.set(func(s *fakeStateStore) { s.putStatus = 503 })
	if rec := serve(f.s, http.MethodPost, "/api/multies/sharing", notice(hostID, sharingJSON(4, "Bidur's phone", "")), serviceHeaders); rec.Code != 200 {
		t.Fatalf("notice without saves: %d %s", rec.Code, rec.Body)
	}
	if _, m := mapFor(t, f.s, host.JoinResponse); m.Self.Sharing == nil || m.Self.Sharing.Rev != 4 || len(m.Self.Sharing.Grants) != 0 {
		t.Fatalf("a failed save brought the old grants back: %+v", m.Self.Sharing)
	}
	f.fake.state.set(func(s *fakeStateStore) { s.putStatus = 0 })
	f.clock.Advance(time.Minute)
	before := f.fake.state.putCount()
	f.s.multiesRecheck(context.Background())
	if f.fake.state.putCount() != before+1 {
		t.Fatalf("%d saves in the next round, want 1", f.fake.state.putCount()-before)
	}
	next := newRemote(t, f.fake, f.key)
	if !next.boot(t) {
		t.Fatal("not ready")
	}
	next.st.mu.Lock()
	stored := next.st.data.Nodes[host.NodeID].Sharing
	next.st.mu.Unlock()
	if stored == nil || stored.Rev != 4 || len(stored.Grants) != 0 {
		t.Fatalf("stored %+v", stored)
	}
}

// Every round brings every device's sharing. What has not changed is not
// saved and wakes nobody; what is volatile is never worth a save of its own.
func TestOnlyChangedSharingIsSaved(t *testing.T) {
	f, host, viewer, hostID := remotePair(t)
	puts, version := f.fake.state.putCount(), f.st.Version()
	for i := 0; i < 3; i++ {
		f.s.multiesRecheck(context.Background())
	}
	if f.fake.state.putCount() != puts || f.st.Version() != version {
		t.Fatalf("%d saves and %d versions for nothing new", f.fake.state.putCount()-puts, f.st.Version()-version)
	}
	// The copy of Always allow: told to the viewer, not saved.
	copied := strings.Replace(sharingJSON(2, "Bidur's phone", ownGrant+`,{"kind":"person","id":"user_fixture_2","level":"control"}`), `"always":[]`, `"always":[{"kind":"person","id":"user_fixture_2","level":"view","until":null}]`, 1)
	f.fake.share(hostID, copied)
	f.s.multiesRecheck(context.Background())
	if _, m := mapFor(t, f.s, viewer.JoinResponse); len(m.Peers) != 1 || m.Peers[0].AlwaysForMe != "view" {
		t.Fatalf("peers %+v", m.Peers)
	}
	// What a device can do with: kept like a last-seen time.
	f.st.SetCaps(viewer.NodeID, "", nil)
	f.st.SetCaps(viewer.NodeID, "access1", nil)
	if f.fake.state.putCount() != puts {
		t.Fatal("a volatile change was saved by itself")
	}
	if err := f.st.FlushState(false); err != nil {
		t.Fatal(err)
	}
	next := newRemote(t, f.fake, f.key)
	if !next.boot(t) {
		t.Fatal("not ready")
	}
	if !next.relayed(viewer.NodeID, host.NodeID) {
		t.Fatal("after a restart the pair is gone until both devices ask again")
	}
	next.st.mu.Lock()
	defer next.st.mu.Unlock()
	if next.st.caps[viewer.NodeID] != "access1" || next.st.data.Nodes[viewer.NodeID].Caps != "" {
		t.Fatal("caps belong beside the device record, from where no map carries them")
	}
}

// Only a complete, well-formed sharing that is not older than the one held
// counts. Anything else leaves things as they are and pauses nobody.
func TestSharingThatDoesNotCount(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	got := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	id := enrollmentOf(s, got.NodeID)
	good := sharingJSON(5, "Phone", ownGrant)
	fake.share(id, good)
	settle(t, s, fake, got.NodeID)
	held := func() netmap.Sharing {
		_, m := mapFor(t, s, got.JoinResponse)
		if m.Self.Sharing == nil {
			return netmap.Sharing{}
		}
		return *m.Self.Sharing
	}
	want := held()
	if want.Rev != 5 || len(want.Grants) != 1 {
		t.Fatalf("held %+v", want)
	}
	version := st.Version()
	change := func(old, new string) string {
		out := strings.Replace(good, old, new, 1)
		if out == good {
			t.Fatalf("%q is not in the fixture", old)
		}
		return out
	}
	for name, raw := range map[string]string{
		"older":                sharingJSON(4, "Phone", ""),
		"null":                 `null`,
		"not an object":        `"control"`,
		"a list":               `[]`,
		"empty":                `{}`,
		"no rev":               change(`"rev":5,`, ``),
		"rev is text":          change(`"rev":5`, `"rev":"6"`),
		"rev is a fraction":    change(`"rev":5`, `"rev":6.5`),
		"rev zero":             change(`"rev":5`, `"rev":0`),
		"no grants":            change(`"grants":[`+ownGrant+`],`, ``),
		"grants null":          change(`"grants":[`+ownGrant+`]`, `"grants":null`),
		"unknown level":        change(`"level":"control"`, `"level":"admin"`),
		"level none":           change(`"level":"control"`, `"level":"none"`),
		"unknown kind":         change(`"kind":"mine"`, `"kind":"team"`),
		"id on mine":           change(`"id":""`, `"id":"enr_x"`),
		"no alwaysAllowed":     change(`"alwaysAllowed":true,`, ``),
		"alwaysAllowed number": change(`"alwaysAllowed":true`, `"alwaysAllowed":1`),
		"no alwaysStop":        change(`"alwaysStop":0,`, ``),
		"no always":            change(`"always":[],`, ``),
		"always for everyone":  change(`"always":[]`, `"always":[{"kind":"everyone","id":"","level":"view","until":null}]`),
		"always without until": change(`"always":[]`, `"always":[{"kind":"person","id":"usr_1","level":"view"}]`),
		"no paused":            change(`,"paused":false`, ``),
		"no name":              change(`"Phone"`, `""`),
		"rev twice":            change(`"rev":5`, `"rev":9,"rev":6`),
		"grant twice":          sharingJSON(6, "Phone", ownGrant+","+ownGrant),
	} {
		rec := serve(s, http.MethodPost, "/api/multies/sharing", notice(id, raw), serviceHeaders)
		if rec.Code != 200 {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
		fake.share(id, raw)
		s.multiesRecheck(context.Background())
		if now := held(); !reflect.DeepEqual(now, want) {
			t.Errorf("%s changed what is held: %+v", name, now)
		}
	}
	if st.Version() != version {
		t.Error("a sharing that does not count woke the network")
	}
	s.multies.mu.Lock()
	lastOK := s.multies.lastOK
	s.multies.mu.Unlock()
	if !lastOK.Equal(s.multies.now()) {
		t.Fatal("a malformed sharing made the check count as unanswered")
	}
	// An added field does not stop a good one; the same revision may carry
	// another workspace policy.
	fake.share(id, strings.Replace(good, `"alwaysAllowed":true`, `"alwaysAllowed":false,"added":{"later":1}`, 1))
	s.multiesRecheck(context.Background())
	if now := held(); now.AlwaysAllowed || now.Rev != 5 {
		t.Fatalf("held %+v", now)
	}
}

// A workspace of the largest batch, one device with nonsense and the others
// with as much as a sharing can hold, is one good answer: not a failure that
// would count towards pausing everybody.
func TestAFullCheckAnswerWithLargeAndBrokenSharing(t *testing.T) {
	var ids, results, always []string
	grants := []string{ownGrant}
	for i := 0; i < access.MaxGrants-1; i++ {
		grants = append(grants, fmt.Sprintf(`{"kind":"person","id":"usr_%s%03d","level":"control"}`, strings.Repeat("x", 100), i))
		always = append(always, fmt.Sprintf(`{"kind":"person","id":"usr_%s%03d","level":"control","until":1797500000000}`, strings.Repeat("x", 100), i))
	}
	large := strings.Replace(sharingJSON(7, "Phone", strings.Join(grants, ",")), `"always":[]`, `"always":[`+strings.Join(always, ",")+`]`, 1)
	for i := 0; i < multies.MaxCheckBatch; i++ {
		id := fmt.Sprintf("enr_%d", i)
		sharing := large
		if i == 17 {
			sharing = `{"rev":"nonsense","grants":{"a":[1,2,{"b":null}]}}`
		}
		ids = append(ids, id)
		results = append(results, fmt.Sprintf(`{"id":%q,"allowed":true,"userId":"usr_1","userName":"Bidur","workspaceId":"ws_1","role":"member","sharing":%s}`, id, sharing))
	}
	answer := `{"results":[` + strings.Join(results, ",") + `]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(answer)) }))
	defer srv.Close()
	client, err := multies.NewClient(srv.URL, fixtureServiceSecret)
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.Check(context.Background(), ids)
	if err != nil {
		t.Fatalf("an answer of %d bytes is refused: %v", len(answer), err)
	}
	for id, r := range got {
		if !r.Allowed || (r.Sharing == nil) != (id == "enr_17") {
			t.Fatalf("%s: allowed %v sharing %v", id, r.Allowed, r.Sharing)
		}
		if r.Sharing != nil && (len(r.Sharing.Grants) != access.MaxGrants || len(r.Sharing.Always) != access.MaxGrants-1) {
			t.Fatalf("%s: %d grants", id, len(r.Sharing.Grants))
		}
	}
	t.Logf("%d bytes for %d devices", len(answer), len(ids))
}

// Multies from before permissions: devices stay, and nobody is paired.
func TestCheckWithoutSharingPairsNobody(t *testing.T) {
	fake := newFakeMulties(t)
	fake.noShare = true
	s, st, _ := multiesServer(t, fake)
	var nodes []netmap.JoinResponse
	for i := 1; i <= 2; i++ {
		d := newFixtureDevice(t)
		code := fmt.Sprintf("fixture-code-000000000%d", i)
		fake.approve(code, withChallenge(teamA))
		nonce, proof := d.begin(t, s)
		rec := serve(s, http.MethodPost, "/api/multies/enroll", d.handoffBody(nonce, proof, code, teamA.workspaceID), nil)
		var out netmap.JoinResponse
		json.Unmarshal(rec.Body.Bytes(), &out)
		nodes = append(nodes, out)
		mapFor(t, s, out)
	}
	s.multiesRecheck(context.Background())
	for _, n := range nodes {
		code, m := mapFor(t, s, n)
		if code != 200 || m.Access != 1 || m.Self.Sharing != nil || len(m.Peers) != 0 || len(m.Seen) != 0 {
			t.Fatalf("%d %+v", code, m)
		}
	}
	if len(st.Snapshot().Nodes) != 2 {
		t.Fatal("devices were removed")
	}
}

func TestSharingNoticeNeedsTheServiceSecret(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, _ := multiesServer(t, fake)
	body := notice("enr_0001", sharingJSON(1, "P", ""))
	if rec := serve(s, http.MethodPost, "/api/multies/sharing", body, nil); rec.Code != 401 {
		t.Fatalf("no secret: %d", rec.Code)
	}
	if rec := serve(s, http.MethodGet, "/api/multies/sharing", nil, serviceHeaders); rec.Code != 405 {
		t.Fatalf("GET: %d", rec.Code)
	}
	if rec := serve(s, http.MethodPost, "/api/multies/sharing", body, serviceHeaders); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"applied":0}` {
		t.Fatalf("a device this server does not know: %d %s", rec.Code, rec.Body)
	}
	for _, bad := range []string{``, `[]`, `{}`, `{"enrollments":null}`, `{"enrollments":[{"sharing":{}}]}`} {
		if rec := serve(s, http.MethodPost, "/api/multies/sharing", bad, serviceHeaders); rec.Code != 400 {
			t.Errorf("%q: %d", bad, rec.Code)
		}
	}
}

// The operator's dashboard is not told what people share.
func TestDashboardStateDoesNotCarryGrants(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	raw, _ := json.Marshal(st.Snapshot())
	if strings.Contains(string(raw), "grants") || strings.Contains(string(raw), "sharing") {
		t.Fatalf("%s", raw)
	}
}

// 3,000 devices, each shared with its owner, one device and one person by
// name, and a third of them with everyone: the sealed registry still fits,
// and the build before this one can read it.
func TestRemoteBlobSizeWithGrantsAndRollback(t *testing.T) {
	key := mustStateKey(t, newStateKeyText(t))
	data := realisticRegistry(t, 3000)
	st := &Store{data: data, caps: map[string]string{}}
	var ids []string
	for id := range data.Nodes {
		ids = append(ids, id)
	}
	for i, id := range ids {
		grants := []access.Grant{{Kind: "mine", Level: "control"}, {Kind: "person", ID: "user_" + newStateID(), Level: "view"}, {Kind: "device", ID: data.Nodes[ids[(i+1)%len(ids)]].EnrollmentID, Level: "view"}}
		if i%3 == 0 {
			grants = append(grants, access.Grant{Kind: "everyone", Level: "see"})
		}
		data.Nodes[id].Sharing = &netmap.Sharing{Rev: int64(i + 1), Grants: grants, AlwaysAllowed: true}
		st.caps[id] = netmap.CapAccess1
	}
	view := st.storedViewLocked(true)
	raw, err := json.Marshal(&view)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := sealState(key, fixtureScope, stateEnvelope{Generation: 1, Data: raw})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("3000 devices with grants: %d characters sealed (%.1f%% of %d), %d bytes of JSON", len(blob), float64(len(blob))*100/stateMaxChars, stateMaxChars, len(raw))
	if len(blob) >= stateMaxChars {
		t.Fatalf("3,000 devices with grants do not fit: %d characters", len(blob))
	}

	// The envelope has no new field (the previous build refuses those), and
	// its device records decode as they did.
	env, _, err := openState(stateKeys{current: key}, fixtureScope, blob, 1)
	if err != nil {
		t.Fatal(err)
	}
	var previous struct {
		Nodes map[string]*compat0100.Node `json:"nodes"`
	}
	if err := json.Unmarshal(env.Data, &previous); err != nil || len(previous.Nodes) != 3000 {
		t.Fatalf("the previous build cannot read the registry: %v", err)
	}
	for id, n := range previous.Nodes {
		if n.PubKey != data.Nodes[id].PubKey || n.EnrollmentID != data.Nodes[id].EnrollmentID || !n.Approved {
			t.Fatalf("the previous build reads %+v", n)
		}
	}
	// Coming back from the previous build, which drops what it does not
	// know: devices share nothing until Multies says again.
	var whole map[string]json.RawMessage
	json.Unmarshal(env.Data, &whole)
	whole["nodes"], _ = json.Marshal(previous.Nodes)
	again, _ := json.Marshal(whole)
	back, err := loadStateData(again)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range back.Nodes {
		if n.Sharing != nil {
			t.Fatal("grants out of nowhere")
		}
	}
}

// A stored sharing that was damaged counts as none, not as a reason to stop.
func TestDamagedStoredSharingIsNone(t *testing.T) {
	data := realisticRegistry(t, 1)
	for _, n := range data.Nodes {
		n.Sharing = &netmap.Sharing{Rev: 3, Grants: []access.Grant{{Kind: "everyone", Level: "control"}}, AlwaysAllowed: true}
	}
	raw, _ := json.Marshal(&data)
	got, err := loadStateData([]byte(strings.Replace(string(raw), `"rev":3`, `"rev":"3"`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range got.Nodes {
		if n.Sharing != nil {
			t.Fatalf("%+v", n.Sharing)
		}
	}
}

// While a removal is being saved, the host whose session it ended already
// reports that session. The viewer is still named, by every way of removing
// it, and a removal that could not be saved leaves nothing behind.
func TestAViewerIsNamedWhileItsRemovalIsSaved(t *testing.T) {
	for name, remove := range map[string]func(f *remoteFixture, node, enrollment string) error{
		"by enrollment": func(f *remoteFixture, _, enrollment string) error {
			_, err := f.st.RemoveMultiesEnrollments([]string{enrollment})
			return err
		},
		"by an operator": func(f *remoteFixture, node, _ string) error { _, err := f.st.RemoveNode(node); return err },
	} {
		t.Run(name, func(t *testing.T) {
			f, host, viewer, _ := remotePair(t)
			f.fake.setView(fixtureView)
			defer wideOpen(f.s)()
			viewerID := enrollmentOf(f.s, viewer.NodeID)
			f.st.mu.Lock()
			key, network := f.st.data.Nodes[viewer.NodeID].PubKey, f.st.data.Nodes[viewer.NodeID].NetworkID
			f.st.mu.Unlock()
			start := func() int {
				return serve(f.s, http.MethodPost, "/api/sharing", `{"op":"session_start","session_id":"ses_1","viewer_pubkey":"`+key+`","level":"view","unattended":false}`, nodeHeadersFor(host.JoinResponse)).Code
			}
			f.fake.state.set(func(s *fakeStateStore) { s.putStatus = 503 })
			if err := remove(f, viewer.NodeID, viewerID); err == nil {
				t.Fatal("said to be saved")
			}
			f.st.mu.Lock()
			_, left := f.st.former[network+"\x00"+key]
			f.st.mu.Unlock()
			if left {
				t.Fatal("a removal that did not happen is remembered")
			}

			holding, release := make(chan struct{}, 8), make(chan struct{})
			f.fake.state.set(func(s *fakeStateStore) { s.putStatus, s.hold, s.holding = 0, release, holding })
			f.clock.Advance(time.Minute)
			done := make(chan error, 1)
			go func() { done <- remove(f, viewer.NodeID, viewerID) }()
			select {
			case <-holding:
			case err := <-done:
				t.Fatalf("not saved: %v", err)
			}
			if code := start(); code != 200 || f.fake.lastDevice(t)["viewerEnrollmentId"] != viewerID {
				t.Errorf("while the removal is saved: %d, sent %v", code, f.fake.lastDevice(t))
			}
			f.fake.state.set(func(s *fakeStateStore) { s.hold = nil })
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if code := start(); code != 200 {
				t.Errorf("afterwards: %d", code)
			}
		})
	}
}
