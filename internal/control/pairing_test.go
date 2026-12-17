package control

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/compat0100"
	"fintex.au/mnet/internal/multies"
	"fintex.au/mnet/internal/netmap"
)

// expectPair is contract section 7 written out a second time, case by case,
// so the test does not repeat the code it checks.
func expectPair(aToB, bToA int, aRefuses, bRefuses, aActive, bActive bool) (paired bool, aSees bool) {
	if !aActive || !bActive {
		return false, false
	}
	const see, view = 1, 2
	aSees = aToB >= see
	switch {
	case aToB < view && bToA < view:
		return false, aSees
	case aToB >= view && bToA >= view:
		return true, false
	case aToB >= view: // b may not open a: a has to refuse it
		return aRefuses, !aRefuses && aSees
	default: // a may not open b: b has to refuse it
		return bRefuses, !bRefuses && aSees
	}
}

// Every combination of what each side gives the other, what each side says it
// can do, whose the devices are, what they are, whether each is active, and a
// device nothing is known about.
func TestPairingTable(t *testing.T) {
	names := []string{"none", "see", "view", "control"}
	bools := []bool{false, true}
	cases := 0
	for _, sameOwner := range bools {
		for _, kind := range []string{"mine", "device", "person", "everyone"} {
			for _, platformA := range []string{"android", "ios", "windows", ""} {
				for _, platformB := range []string{"android", "ios"} {
					for aToB := 0; aToB < 4; aToB++ {
						for bToA := 0; bToA < 4; bToA++ {
							for _, aRefuses := range bools {
								for _, bRefuses := range bools {
									for _, aActive := range bools {
										for _, bActive := range bools {
											cases++
											ownerB := "usr_a"
											if !sameOwner {
												ownerB = "usr_b"
											}
											a := party{Device: access.Device{ID: "enr_a", OwnerID: "usr_a", Platform: platformA}, workspace: "ws", enforces: aRefuses, active: aActive}
											b := party{Device: access.Device{ID: "enr_b", OwnerID: ownerB, Platform: platformB}, workspace: "ws", enforces: bRefuses, active: bActive}
											give := func(host *party, to party, level int) int {
												id := map[string]string{"device": to.ID, "person": to.OwnerID}[kind]
												if level > 0 { // level 0 is a device without grants, as one nothing is known about
													host.grants = []access.Grant{{Kind: kind, ID: id, Level: names[level]}}
												}
												// What the target kind can cover at all.
												if (kind == "mine" || kind == "device") && !sameOwner || kind == "person" && sameOwner {
													return 0
												}
												if host.Platform == "ios" && level > 1 {
													return 1
												}
												return level
											}
											wantBA := give(&a, b, bToA)
											wantAB := give(&b, a, aToB)
											p := pairOf(a, b)
											// One person's own devices: an iPhone's cap alone never parts them.
											ownCap := func(platform string, level int) bool {
												return sameOwner && platform == "ios" && level >= 2 && kind != "person"
											}
											paired, sees := expectPair(wantAB, wantBA, aRefuses || ownCap(platformA, bToA), bRefuses || ownCap(platformB, aToB), aActive, bActive)
											id := fmt.Sprintf("same=%v kind=%s %s/%s ab=%s ba=%s refuses=%v/%v active=%v/%v", sameOwner, kind, platformA, platformB, names[aToB], names[bToA], aRefuses, bRefuses, aActive, bActive)
											if p.paired != paired {
												t.Fatalf("%s: paired %v, want %v", id, p.paired, paired)
											}
											if got := !p.paired && p.yours >= access.See; got != sees {
												t.Fatalf("%s: seen %v, want %v", id, got, sees)
											}
											if aActive && bActive && (int(p.yours) != wantAB || int(p.theirs) != wantBA) {
												t.Fatalf("%s: access %v/%v, want %s/%s", id, p.yours, p.theirs, names[wantAB], names[wantBA])
											}
											if back := pairOf(b, a); back.paired != p.paired || back.yours != p.theirs || back.theirs != p.yours {
												t.Fatalf("%s: the two sides get different answers: %+v / %+v", id, p, back)
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
	t.Logf("%d combinations", cases)
}

func TestPairingNamedCases(t *testing.T) {
	mine := []access.Grant{{Kind: "mine", Level: "control"}}
	device := func(id, owner, platform string, caps bool, grants []access.Grant) party {
		return party{Device: access.Device{ID: id, OwnerID: owner, Platform: platform}, workspace: "ws", grants: grants, enforces: caps, active: true}
	}
	samsung := device("enr_s", "usr_b", "android", false, mine)
	for _, c := range []struct {
		name string
		a, b party
		want bool
	}{
		{"two old phones of one person", samsung, device("enr_t", "usr_b", "android", false, mine), true},
		{"new iphone and any samsung of one person", device("enr_i", "usr_b", "ios", true, mine), samsung, true},
		// An iPhone is capped at see and an app from before permissions cannot
		// refuse, but an old app's own devices keep working.
		{"iphone app from before permissions and a samsung of one person", device("enr_i", "usr_b", "ios", false, mine), samsung, true},
		{"the same when the iphone's owner gives it only see", device("enr_i", "usr_b", "ios", false, []access.Grant{{Kind: "mine", Level: "see"}}), samsung, false},
		{"the same with a teammate's samsung", device("enr_i", "usr_b", "ios", false, []access.Grant{{Kind: "everyone", Level: "control"}}), device("enr_t", "usr_c", "android", true, []access.Grant{{Kind: "everyone", Level: "control"}}), false},
		{"another workspace", samsung, func() party { p := device("enr_t", "usr_b", "android", true, mine); p.workspace = "other"; return p }(), false},
		{"no workspace", func() party { p := samsung; p.workspace = ""; return p }(), func() party { p := device("enr_t", "usr_b", "android", true, mine); p.workspace = ""; return p }(), false},
		{"nothing known about one side", device("enr_i", "usr_b", "android", true, nil), device("enr_t", "usr_b", "android", true, nil), false},
	} {
		if got := pairOf(c.a, c.b).paired; got != c.want {
			t.Errorf("%s: paired %v, want %v", c.name, got, c.want)
		}
	}
}

// shareModel is what the test believes, kept apart from the store.
type shareModel struct {
	node, enrollment, owner, platform, key string
	rev                                    int
	grants                                 []access.Grant
	caps                                   bool
	gone, denied, expired, unconfirmed     bool
}

// No sequence of changes ever gives a pair the rule refuses, in the map or at
// the relay, and none the rule allows goes missing.
func TestNoSequenceOfChangesPairsWhatTheRuleRefuses(t *testing.T) {
	for seed := int64(1); seed <= 6; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { pairingSequence(t, seed) })
	}
}

func pairingSequence(t *testing.T, seed int64) {
	r := rand.New(rand.NewSource(seed))
	st, err := Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	owners, platforms := []string{"usr_1", "usr_2", "usr_3"}, []string{"android", "ios", "windows"}
	var all []*shareModel
	enrollments := 0
	enroll := func(m *shareModel) {
		enrollments++
		m.enrollment, m.owner, m.platform = fmt.Sprintf("enr_%d", enrollments), owners[r.Intn(3)], platforms[r.Intn(3)]
		done, err := st.EnrollMulties(MultiesEnrollment{WorkspaceID: "ws_1", WorkspaceName: "W", EnrollmentID: m.enrollment, OwnerID: m.owner, DeviceName: "d", Platform: m.platform, PubKey: m.key})
		if err != nil {
			t.Fatal(err)
		}
		// A new enrollment shares nothing, and what it can do is not known.
		*m = shareModel{node: done.Node.ID, enrollment: m.enrollment, owner: m.owner, platform: m.platform, key: m.key}
	}
	add := func() {
		key := make([]byte, 32)
		r.Read(key)
		m := &shareModel{key: base64.StdEncoding.EncodeToString(key)}
		enroll(m)
		all = append(all, m)
	}
	for i := 0; i < 5; i++ {
		add()
	}
	hold := false
	level := func() string { return []string{"see", "view", "control"}[r.Intn(3)] }
	randomGrants := func() []access.Grant {
		out := []access.Grant{}
		if r.Intn(2) == 0 {
			out = append(out, access.Grant{Kind: "mine", Level: level()})
		}
		if r.Intn(3) == 0 {
			out = append(out, access.Grant{Kind: "everyone", Level: level()})
		}
		if r.Intn(2) == 0 {
			out = append(out, access.Grant{Kind: "person", ID: owners[r.Intn(3)], Level: level()})
		}
		if r.Intn(2) == 0 {
			out = append(out, access.Grant{Kind: "device", ID: all[r.Intn(len(all))].enrollment, Level: level()})
		}
		return out
	}
	check := func(step string) {
		t.Helper()
		usable := func(m *shareModel) bool { return !m.gone && !m.denied && !m.expired && !m.unconfirmed && !hold }
		for _, a := range all {
			var got *netmap.Map
			if usable(a) {
				if got, err = st.Map(a.node); err != nil {
					t.Fatalf("%s: map of a good device: %v", step, err)
				}
			}
			peers, seen := map[string]netmap.Node{}, map[string]netmap.SeenDevice{}
			if got != nil {
				for _, p := range got.Peers {
					peers[p.PubKey] = p
				}
				for _, p := range got.Seen {
					seen[p.ID] = p
				}
			}
			for _, b := range all {
				if a == b {
					continue
				}
				rate := func(viewer, host *shareModel) int {
					return int(access.Of(access.Device{ID: viewer.enrollment, OwnerID: viewer.owner}, access.Device{ID: host.enrollment, OwnerID: host.owner, Platform: host.platform}, host.grants))
				}
				// One person's own devices: an iPhone's cap alone never parts them.
				ownCap := func(host, viewer *shareModel) bool {
					if host.owner != viewer.owner || host.platform != "ios" {
						return false
					}
					for _, g := range host.grants {
						if (g.Kind == "mine" || g.Kind == "everyone" || g.Kind == "device" && g.ID == viewer.enrollment) && g.Level != "see" {
							return true
						}
					}
					return false
				}
				paired, sees := expectPair(rate(a, b), rate(b, a), a.caps || ownCap(a, b), b.caps || ownCap(b, a), usable(a), usable(b))
				if relayed := st.RelayAllowed(a.node, b.key); relayed != paired {
					t.Fatalf("%s: relay %v, the rule says %v: %+v -> %+v", step, relayed, paired, a, b)
				}
				peer, inMap := peers[b.key]
				if inMap != paired {
					t.Fatalf("%s: in the map %v, the rule says %v: %+v -> %+v", step, inMap, paired, a, b)
				}
				if inMap && (peer.YourAccess != access.Level(rate(a, b)).String() || peer.TheirAccess != access.Level(rate(b, a)).String() || peer.DeviceID != b.enrollment || peer.Sharing != nil || peer.EnrollmentID != "") {
					t.Fatalf("%s: peer %+v", step, peer)
				}
				if _, ok := seen[b.enrollment]; ok != sees {
					t.Fatalf("%s: seen %v, want %v", step, ok, sees)
				}
			}
		}
	}
	check("start")
	for step := 0; step < 250; step++ {
		m := all[r.Intn(len(all))]
		op := r.Intn(13)
		name := fmt.Sprintf("seed %d step %d op %d", seed, step, op)
		switch {
		case op <= 3 && !m.gone: // a newer sharing
			m.rev += 1 + r.Intn(2)
			g := randomGrants()
			st.ApplySharing(map[string]*multies.Sharing{m.enrollment: {DeviceName: "d", Sharing: netmap.Sharing{Rev: int64(m.rev), Grants: g, AlwaysAllowed: true}}})
			if !m.denied {
				m.grants = g
			}
			if r.Intn(3) == 0 {
				if err := st.SaveSharing(); err != nil {
					t.Fatal(err)
				}
			}
		case op == 4 && !m.gone && m.rev > 1 && !m.denied: // an older one changes nothing
			st.ApplySharing(map[string]*multies.Sharing{m.enrollment: {DeviceName: "d", Sharing: netmap.Sharing{Rev: int64(m.rev - 1), Grants: []access.Grant{{Kind: "everyone", Level: "control"}}, AlwaysAllowed: true}}})
		case op == 5 || op == 6:
			m.caps = !m.caps && !m.gone
			st.SetCaps(m.node, map[bool]string{true: "access1"}[m.caps], nil)
		case op == 7 && !m.gone: // the same key enrolled again, perhaps by someone else
			enroll(m)
		case op == 8 && !m.gone:
			st.DenyMulties([]string{m.enrollment})
			m.denied = true
		case op == 9 && m.denied && !m.gone:
			st.AllowMulties([]string{m.enrollment})
			m.denied = false
		case op == 10 && !m.gone && r.Intn(4) == 0:
			if err := st.DeleteNode(m.node); err != nil {
				t.Fatal(err)
			}
			m.gone = true
			if len(all) < 8 {
				add()
			}
		case op == 11 && !m.gone && !m.expired && r.Intn(3) == 0:
			// Time alone ends a key: nothing tells the store.
			past := time.Now().Add(-time.Second)
			st.mu.Lock()
			st.data.Nodes[m.node].KeyExpiry = &past
			st.mu.Unlock()
			m.expired = true
		case op == 12 && r.Intn(3) == 0:
			hold = !hold
			st.SetMultiesHold(hold)
		}
		check(name)
	}
}

// What a device learns about others: a peer with the access both ways, and a
// device it may only know about without key, address or endpoints.
func TestMapTellsAccessAndHidesTheRest(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, clock := multiesServer(t, fake)
	sam := teamA
	sam.userID, sam.userName = "user_fixture_2", "Sam"
	phone := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	pc := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	sams := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000003", sam)
	id := enrollmentOf(s, pc.NodeID)
	give := func(rev int, grants, always string, paused, allowed bool) {
		t.Helper()
		raw := fmt.Sprintf(`{"rev":%d,"deviceName":"Bidur's PC","grants":[%s],"alwaysAllowed":%v,"alwaysStop":0,"always":[%s],"paused":%v}`, rev, grants, allowed, always, paused)
		rec := serve(s, http.MethodPost, "/api/multies/sharing", `{"enrollments":[{"id":"`+id+`","sharing":`+raw+`}]}`, map[string]string{"Authorization": "Bearer " + fixtureServiceSecret})
		if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"applied":1}` {
			t.Fatalf("notice: %d %s", rec.Code, rec.Body)
		}
	}
	find := func(j netmap.JoinResponse) (*netmap.Node, *netmap.SeenDevice, *netmap.Map) {
		t.Helper()
		code, m := mapFor(t, s, j)
		if code != 200 || m.Access != 1 {
			t.Fatalf("map %d %+v", code, m)
		}
		for i := range m.Peers {
			if m.Peers[i].DeviceID == id {
				return &m.Peers[i], nil, m
			}
		}
		for i := range m.Seen {
			if m.Seen[i].ID == id {
				return nil, &m.Seen[i], m
			}
		}
		return nil, nil, m
	}

	if p, _, _ := find(phone.JoinResponse); p == nil || p.YourAccess != "control" || p.TheirAccess != "control" || p.AlwaysForMe != "none" {
		t.Fatalf("own device %+v", p)
	}
	if p, seen, _ := find(sams.JoinResponse); p != nil || seen != nil {
		t.Fatalf("Sam learns of a device nobody shared: %+v %+v", p, seen)
	}
	give(2, ownGrant+`,{"kind":"person","id":"user_fixture_2","level":"see"}`, "", false, true)
	p, seen, m := find(sams.JoinResponse)
	if p != nil || seen == nil || seen.Name != "Bidur's PC" || seen.YourAccess != "see" || seen.OwnerID != "user_fixture_1" || seen.Platform != "android" || seen.Online {
		t.Fatalf("see: %+v %+v", p, seen)
	}
	raw, _ := json.Marshal(m.Seen)
	node, _ := st.AuthorizeNode(pc.NodeID, pc.NodeToken)
	if strings.Contains(string(raw), node.PubKey) || strings.Contains(string(raw), node.IPv4) || strings.Contains(string(raw), node.ID) {
		t.Fatalf("a device that may only be seen gives away more: %s", raw)
	}
	// Sam may view the PC; the PC may do nothing with Sam's phone.
	until := time.Now().Add(time.Hour).UnixMilli()
	give(3, ownGrant+`,{"kind":"person","id":"user_fixture_2","level":"view"}`, fmt.Sprintf(`{"kind":"person","id":"user_fixture_2","level":"control","until":%d}`, until), false, true)
	if p, _, _ := find(sams.JoinResponse); p == nil || p.YourAccess != "view" || p.TheirAccess != "none" || p.AlwaysForMe != "view" {
		t.Fatalf("view: %+v", p)
	}
	_, _, mine := find(pc.JoinResponse)
	if mine.Self.DeviceID != id || mine.Self.Sharing == nil || mine.Self.Sharing.Rev != 3 || len(mine.Self.Sharing.Grants) != 2 || !mine.Self.Sharing.AlwaysAllowed || mine.Self.DeviceName != "Bidur's PC" {
		t.Fatalf("self %+v", mine.Self)
	}
	for _, c := range []struct {
		name, always    string
		paused, allowed bool
		want            string
	}{
		{"expired", `{"kind":"person","id":"user_fixture_2","level":"view","until":1000}`, false, true, "none"},
		{"paused", `{"kind":"person","id":"user_fixture_2","level":"view","until":null}`, true, true, "none"},
		{"not allowed by the workspace", `{"kind":"person","id":"user_fixture_2","level":"view","until":null}`, false, false, "none"},
		{"someone else", `{"kind":"person","id":"user_fixture_9","level":"view","until":null}`, false, true, "none"},
		{"for me", `{"kind":"person","id":"user_fixture_2","level":"view","until":null}`, false, true, "view"},
	} {
		give(3, ownGrant+`,{"kind":"person","id":"user_fixture_2","level":"view"}`, c.always, c.paused, c.allowed)
		if p, _, _ := find(sams.JoinResponse); p == nil || p.AlwaysForMe != c.want {
			t.Fatalf("%s: %+v", c.name, p)
		}
	}
	// Sam's app goes back to one that cannot refuse: the pair is not made.
	old := map[string]string{"X-Node-ID": sams.NodeID, "X-Node-Token": sams.NodeToken}
	rec := serve(s, http.MethodGet, "/api/map", nil, old)
	var back netmap.Map
	json.Unmarshal(rec.Body.Bytes(), &back)
	if len(back.Peers) != 0 || len(back.Seen) != 1 || back.Seen[0].YourAccess != "view" {
		t.Fatalf("an app that cannot refuse is paired one way: %+v %+v", back.Peers, back.Seen)
	}
	_ = clock
}

// The released apps read a map from this server: nothing they know changed
// its kind, and they find their own devices where they always were.
func TestReleasedAppsReadTheNewMap(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	sam := teamA
	sam.userID = "user_fixture_2"
	third := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000003", sam)
	fake.share(enrollmentOf(s, third.NodeID), sharingJSON(2, "Sam's phone", `{"kind":"everyone","id":"","level":"see"}`))
	settle(t, s, fake, third.NodeID)
	rec := serve(s, http.MethodGet, "/api/map", nil, map[string]string{"X-Node-ID": phone.NodeID, "X-Node-Token": phone.NodeToken})
	var old compat0100.Map
	if err := json.Unmarshal(rec.Body.Bytes(), &old); err != nil {
		t.Fatalf("version 0.10.0 cannot read the map: %v", err)
	}
	if len(old.Peers) != 1 || old.Peers[0].OwnerID != "user_fixture_1" || old.Peers[0].PubKey == "" || old.Peers[0].IPv4 == "" || !old.Peers[0].Approved || old.Self.IPv4 == "" || old.WorkspaceName != "Fixture Team A" || old.ValidForSeconds != 86400 {
		t.Fatalf("version 0.10.0 reads %+v", old)
	}
	if !strings.Contains(rec.Body.String(), `"seen":[{`) || !strings.Contains(rec.Body.String(), `"access":1`) {
		t.Fatalf("the map lacks the new fields: %s", rec.Body)
	}
}

func BenchmarkRelayAllowedInAWorkspace(b *testing.B) {
	st, err := Open(b.TempDir() + "/state.json")
	if err != nil {
		b.Fatal(err)
	}
	st.data.Networks["n"] = &netmap.Network{ID: "n", Name: "n", WorkspaceID: "ws"}
	grants := []access.Grant{{Kind: "mine", Level: "control"}}
	for i := 0; i < 3000; i++ {
		id := fmt.Sprintf("node-%d", i)
		st.data.Nodes[id] = &netmap.Node{ID: id, NetworkID: "n", PubKey: "key-" + id, Approved: true, EnrollmentID: "enr_" + fmt.Sprint(i), OwnerID: fmt.Sprintf("usr_%d", i/3), Platform: "android", Sharing: &netmap.Sharing{Rev: 1, Grants: grants}}
	}
	if !st.RelayAllowed("node-0", "key-node-1") || st.RelayAllowed("node-0", "key-node-3") {
		b.Fatal("fixture")
	}
	b.ReportAllocs()
	for b.Loop() {
		st.RelayAllowed("node-0", "key-node-1")
	}
}
