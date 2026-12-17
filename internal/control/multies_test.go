package control

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"fintex.au/mnet/internal/multies"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

func TestMultiesRoutesAreOffWithoutConfiguration(t *testing.T) {
	st, err := Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, opts := range []ServerOptions{{}, {MultiesURL: "https://multies.example"}, {MultiesSecret: fixtureServiceSecret}} {
		s, _, err := NewServerWithOptions(st, relay.NewHub(), "https://control.test", "fixture-admin", opts)
		if err != nil {
			t.Fatal(err)
		}
		rec := serve(s, http.MethodGet, "/api/multies/config", nil, nil)
		if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"enabled":false}` {
			t.Fatalf("config while off: %d %s", rec.Code, rec.Body)
		}
		for _, route := range []struct{ method, path string }{
			{"POST", "/api/multies/enroll/begin"}, {"POST", "/api/multies/enroll"},
			{"GET", "/api/multies/presence?workspace_id=ws_fixture_a"}, {"POST", "/api/multies/revoked"},
		} {
			rec := serve(s, route.method, route.path, "{}", map[string]string{"Authorization": "Bearer " + fixtureServiceSecret})
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s %s while off: %d", route.method, route.path, rec.Code)
			}
		}
		if s.MultiesEnabled() {
			t.Fatal("enabled with half a configuration")
		}
	}
}

func TestMultiesConfigurationIsCheckedAtStart(t *testing.T) {
	st, err := Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, opts := range []ServerOptions{
		{MultiesURL: "http://multies.example", MultiesSecret: fixtureServiceSecret},
		{MultiesURL: "https://multies.example", MultiesSecret: "short"},
	} {
		_, _, err := NewServerWithOptions(st, relay.NewHub(), "https://control.test", "fixture-admin", opts)
		if err == nil {
			t.Fatalf("%s accepted", opts.MultiesURL)
		}
		if strings.Contains(err.Error(), opts.MultiesSecret) {
			t.Fatal("error repeats the secret")
		}
	}
}

func TestMultiesConfigNamesMultiesWhenOn(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, _ := multiesServer(t, fake)
	rec := serve(s, http.MethodGet, "/api/multies/config", nil, nil)
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"enabled":true,"multies_url":"`+fake.srv.URL+`"}` {
		t.Fatalf("config: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), fixtureServiceSecret) {
		t.Fatal("config shows the secret")
	}
}

func TestMultiesPathAEnrollsIntoTheWorkspaceNetwork(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	got := phone.enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	if !got.Approved || got.NodeID == "" || got.NodeToken == "" || got.WorkspaceName != "Fixture Team A" || got.OwnerName != "Fixture Person One" || got.ApprovalURL != "" {
		t.Fatalf("enroll response %+v", got)
	}
	nets := st.Networks()
	if len(nets) != 1 || nets[0].WorkspaceID != "ws_fixture_a" || nets[0].WorkspaceName != "Fixture Team A" || nets[0].Name != "ws-ws-fixture-a" {
		t.Fatalf("network %+v", nets)
	}
	code, m := mapFor(t, s, got.JoinResponse)
	if code != 200 {
		t.Fatalf("map: %d", code)
	}
	self := m.Self
	if self.EnrollmentID == "" || self.OwnerID != "user_fixture_1" || self.OwnerName != "Fixture Person One" || self.DeviceName != "Fixture Device" || self.Platform != "android" || self.Name != "fixture-phone" || !self.Approved {
		t.Fatalf("self %+v", self)
	}
	if m.WorkspaceName != "Fixture Team A" || m.Network.WorkspaceID != "ws_fixture_a" {
		t.Fatalf("map workspace %q / %+v", m.WorkspaceName, m.Network)
	}
	if fake.count("exchange") != 1 {
		t.Fatalf("exchange called %d times", fake.count("exchange"))
	}
}

func TestMultiesPathBEnrollsWithAnAddCodeAndPeersSeeOwners(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	first := phone.enrollVia(t, s, fake, "fixture-code-0000000001", teamA)

	tablet := newFixtureDevice(t)
	second := teamA
	second.userID, second.userName = "user_fixture_3", "Fixture Person Three"
	fake.approve("fixture-add-code-0000000001", second)
	nonce, proof := tablet.begin(t, s)
	rec := serve(s, http.MethodPost, "/api/multies/enroll", tablet.addCodeBody(nonce, proof, "fixture-add-code-0000000001"), nil)
	if rec.Code != 200 {
		t.Fatalf("add code enroll: %d %s", rec.Code, rec.Body)
	}
	var got enrolled
	json.Unmarshal(rec.Body.Bytes(), &got)
	if got.OwnerName != "Fixture Person Three" || got.WorkspaceName != "Fixture Team A" || fake.count("redeem") != 1 {
		t.Fatalf("add code response %+v", got)
	}
	if len(st.Networks()) != 1 {
		t.Fatal("the same workspace got a second network")
	}
	// Another person's device is not there until it is shared.
	settle(t, s, fake, got.NodeID)
	if _, m := mapFor(t, s, first.JoinResponse); len(m.Peers) != 0 || len(m.Seen) != 0 {
		t.Fatalf("a device nobody shared is in the map: %+v / %+v", m.Peers, m.Seen)
	}
	fake.share(enrollmentOf(s, got.NodeID), sharingJSON(2, "Fixture Tablet", ownGrant+`,{"kind":"everyone","id":"","level":"view"}`))
	settle(t, s, fake, got.NodeID)
	_, m := mapFor(t, s, first.JoinResponse)
	if len(m.Peers) != 1 {
		t.Fatalf("peers %+v", m.Peers)
	}
	peer := m.Peers[0]
	if peer.OwnerID != "user_fixture_3" || peer.OwnerName != "Fixture Person Three" || peer.DeviceName != "Fixture Tablet" || peer.Platform != "android" {
		t.Fatalf("peer %+v", peer)
	}
	if peer.EnrollmentID != "" {
		t.Fatal("a peer was given another device's enrollment ID")
	}
	raw, _ := json.Marshal(peer)
	if strings.Contains(string(raw), "enrollment_id") {
		t.Fatalf("peer JSON carries enrollment_id: %s", raw)
	}
}

func TestMultiesEnrollRefusesAMissingOrWrongProof(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone, other := newFixtureDevice(t), newFixtureDevice(t)
	fake.approve("fixture-code-0000000001", withChallenge(teamA))
	nonce, proof := phone.begin(t, s)
	otherNonce, _ := other.begin(t, s)
	for name, alter := range map[string]func(map[string]any){
		"missing proof":                      func(b map[string]any) { delete(b, "proof") },
		"empty proof":                        func(b map[string]any) { b["proof"] = "" },
		"wrong proof":                        func(b map[string]any) { b["proof"] = strings.Repeat("A", 43) },
		"proof for the nonce of another key": func(b map[string]any) { b["nonce"] = otherNonce },
		"proof made with another server key": func(b map[string]any) {
			b["proof"] = phone.proofFor(t, nonce, newFixtureDevice(t).pubKeyURL())
		},
		"unknown nonce": func(b map[string]any) { b["nonce"] = strings.Repeat("B", 43) },
		"missing nonce": func(b map[string]any) { delete(b, "nonce") },
	} {
		body := phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID)
		alter(body)
		rec := serve(s, http.MethodPost, "/api/multies/enroll", body, nil)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if fake.count("exchange") != 0 || len(st.Snapshot().Nodes) != 0 {
		t.Fatal("an unproven request reached Multies or saved a device")
	}
	// None of those used up the owner's attempt.
	rec := serve(s, http.MethodPost, "/api/multies/enroll", phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID), nil)
	if rec.Code != 200 {
		t.Fatalf("owner after refused attempts: %d %s", rec.Code, rec.Body)
	}
}

// pubKeyURL is the device's public key in the encoding server_key uses.
func (d fixtureDevice) pubKeyURL() string {
	return strings.TrimRight(strings.NewReplacer("+", "-", "/", "_").Replace(d.pubKey), "=")
}

func withChallenge(a fakeApproval) fakeApproval {
	a.challenge = fixtureChallenge()
	return a
}

func TestMultiesNonceIsUsedOnce(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	fake.approve("fixture-code-0000000001", withChallenge(teamA))
	fake.approve("fixture-code-0000000002", withChallenge(teamA))
	nonce, proof := phone.begin(t, s)
	if rec := serve(s, http.MethodPost, "/api/multies/enroll", phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID), nil); rec.Code != 200 {
		t.Fatalf("first: %d %s", rec.Code, rec.Body)
	}
	rec := serve(s, http.MethodPost, "/api/multies/enroll", phone.handoffBody(nonce, proof, "fixture-code-0000000002", teamA.workspaceID), nil)
	if rec.Code != http.StatusForbidden || fake.count("exchange") != 1 {
		t.Fatalf("replayed nonce: %d %s, exchanges %d", rec.Code, rec.Body, fake.count("exchange"))
	}
}

func TestMultiesNonceExpiresAfterTwoMinutes(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, clock := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	fake.approve("fixture-code-0000000001", withChallenge(teamA))
	nonce, proof := phone.begin(t, s)
	clock.Advance(enrollAttemptLifetime + time.Second)
	rec := serve(s, http.MethodPost, "/api/multies/enroll", phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID), nil)
	if rec.Code != http.StatusForbidden || fake.count("exchange") != 0 {
		t.Fatalf("expired nonce: %d %s", rec.Code, rec.Body)
	}
}

func TestMultiesPendingAttemptsAreBoundedWithoutEviction(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, clock := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	fake.approve("fixture-code-0000000001", withChallenge(teamA))
	nonce, proof := phone.begin(t, s)
	for i := 1; i < maxEnrollAttempts; i++ {
		if _, ok := s.multies.begin(phone.pubKey, make([]byte, 32), fmt.Sprintf("198.51.100.%d", i)); !ok {
			t.Fatalf("refused at %d", i)
		}
	}
	if _, ok := s.multies.begin(phone.pubKey, make([]byte, 32), "198.51.100.250"); ok {
		t.Fatal("pending set grew past its bound")
	}
	s.multiesLim = newIPLimiters(6000, 6000)
	rec := serve(s, http.MethodPost, "/api/multies/enroll/begin", map[string]string{"pubkey": phone.pubKey}, nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("full begin: %d", rec.Code)
	}
	// The first attempt was not pushed out.
	if rec := serve(s, http.MethodPost, "/api/multies/enroll", phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID), nil); rec.Code != 200 {
		t.Fatalf("first attempt after the set filled: %d %s", rec.Code, rec.Body)
	}
	clock.Advance(enrollAttemptLifetime + time.Second)
	if _, ok := s.multies.begin(phone.pubKey, make([]byte, 32), "198.51.100.1"); !ok {
		t.Fatal("expired attempts were not cleared")
	}
}

func TestMultiesEnrollRefusesAnApprovalForAnotherDevice(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone, other := newFixtureDevice(t), newFixtureDevice(t)
	approval := withChallenge(teamA)
	approval.deviceKey = other.deviceKey()
	fake.approve("fixture-code-0000000001", approval)
	nonce, proof := phone.begin(t, s)
	rec := serve(s, http.MethodPost, "/api/multies/enroll", phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID), nil)
	if rec.Code != http.StatusForbidden || len(st.Snapshot().Nodes) != 0 || len(st.Networks()) != 0 {
		t.Fatalf("other device key: %d %s", rec.Code, rec.Body)
	}
}

func TestMultiesEnrollRefusedWhenMultiesDenies(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	for _, status := range []int{400, 403, 409, 410} {
		fake.set("exchange", status)
		fake.approve("fixture-code-0000000001", withChallenge(teamA))
		nonce, proof := phone.begin(t, s)
		rec := serve(s, http.MethodPost, "/api/multies/enroll", phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID), nil)
		if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "fixture upstream") {
			t.Fatalf("Multies %d: %d %s", status, rec.Code, rec.Body)
		}
	}
	fake.set("exchange", 0)
	nonce, proof := phone.begin(t, s)
	guest := withChallenge(teamA)
	guest.role = "guest"
	fake.approve("fixture-code-0000000002", guest)
	if rec := serve(s, http.MethodPost, "/api/multies/enroll", phone.handoffBody(nonce, proof, "fixture-code-0000000002", teamA.workspaceID), nil); rec.Code != http.StatusForbidden {
		t.Fatalf("guest: %d", rec.Code)
	}
	if len(st.Snapshot().Nodes) != 0 || len(st.Networks()) != 0 {
		t.Fatal("a refused enrollment saved something")
	}
}

func TestMultiesEnrollUnreachableIs503AndSavesNothing(t *testing.T) {
	for _, route := range []string{"exchange", "redeem"} {
		for _, status := range []int{429, 500, 502, 503, 401, 404} {
			fake := newFakeMulties(t)
			s, st, _ := multiesServer(t, fake)
			phone := newFixtureDevice(t)
			fake.set(route, status)
			fake.approve("fixture-code-0000000001", withChallenge(teamA))
			nonce, proof := phone.begin(t, s)
			body := phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID)
			if route == "redeem" {
				body = phone.addCodeBody(nonce, proof, "fixture-code-0000000001")
			}
			rec := serve(s, http.MethodPost, "/api/multies/enroll", body, nil)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Can't reach Multies right now") || strings.Contains(rec.Body.String(), "fixture upstream") {
				t.Fatalf("%s %d: %d %s", route, status, rec.Code, rec.Body)
			}
			if len(st.Snapshot().Nodes) != 0 || len(st.Networks()) != 0 {
				t.Fatalf("%s %d: something was saved", route, status)
			}
		}
	}
	// No answer at all.
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	nonce, proof := phone.begin(t, s)
	fake.srv.Close()
	rec := serve(s, http.MethodPost, "/api/multies/enroll", phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID), nil)
	if rec.Code != http.StatusServiceUnavailable || len(st.Snapshot().Nodes) != 0 {
		t.Fatalf("closed Multies: %d %s", rec.Code, rec.Body)
	}
}

func TestMultiesEnrollNeedsExactlyOneOfHandoffAndAddCode(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	fake.approve("fixture-code-0000000001", withChallenge(teamA))
	nonce, proof := phone.begin(t, s)
	both := phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID)
	both["add_code"] = "fixture-add-code-0000000001"
	neither := phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID)
	delete(neither, "handoff")
	for name, body := range map[string]map[string]any{"both": both, "neither": neither} {
		rec := serve(s, http.MethodPost, "/api/multies/enroll", body, nil)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not both") {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	for name, raw := range map[string]string{
		"unknown field":  `{"pubkey":"` + phone.pubKey + `","extra":1}`,
		"duplicate key":  `{"pubkey":"` + phone.pubKey + `","pubkey":"` + phone.pubKey + `"}`,
		"not an object":  `[]`,
		"other case key": `{"PubKey":"` + phone.pubKey + `"}`,
	} {
		if rec := serve(s, http.MethodPost, "/api/multies/enroll", raw, nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	if fake.count("exchange")+fake.count("redeem") != 0 {
		t.Fatal("a malformed request reached Multies")
	}
	// The attempt is still there for a well formed request.
	if rec := serve(s, http.MethodPost, "/api/multies/enroll", phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID), nil); rec.Code != 200 {
		t.Fatalf("after malformed requests: %d %s", rec.Code, rec.Body)
	}
}

func TestMultiesBeginRefusesBadAndLowOrderKeys(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, _ := multiesServer(t, fake)
	for name, key := range map[string]string{
		"not base64":         "not a key",
		"short":              "AAAA",
		"all zero":           strings.Repeat("A", 43) + "=",
		"low order point":    "AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		"non canonical form": strings.Repeat("A", 42) + "B=",
	} {
		rec := serve(s, http.MethodPost, "/api/multies/enroll/begin", map[string]string{"pubkey": key}, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if rec := serve(s, http.MethodPost, "/api/multies/enroll/begin", `{"pubkey":"x","more":1}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("extra field: %d", rec.Code)
	}
	if rec := serve(s, http.MethodGet, "/api/multies/enroll/begin", nil, nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
}

func TestMultiesBeginIsRateLimitedPerAddress(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	limited := false
	for i := 0; i < 40 && !limited; i++ {
		limited = serve(s, http.MethodPost, "/api/multies/enroll/begin", map[string]string{"pubkey": phone.pubKey}, nil).Code == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("begin was never rate limited")
	}
}

func TestMultiesProofTestVector(t *testing.T) {
	// A fixed example another implementation can check itself against.
	// shared = X25519(device private, server_key); proof = base64url without
	// padding of HMAC-SHA256(key = the 32 shared bytes, message = the 32 raw
	// nonce bytes, not the nonce text). deviceKey = base64url without padding
	// of SHA-256 over the 32 raw public key bytes.
	const (
		devicePrivate = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA=" // bytes 0x01..0x20
		devicePublic  = "B6N8vBQgk8i3VdwbEOhstCY3StFqqFPtC9/AsrhtHHw="
		deviceKey     = "qqj_9wO1CyKX9PbhNQj3JCDZb9Aeu4TLB0RJyq72QEE"
		serverPrivate = "ISIjJCUmJygpKissLS4vMDEyMzQ1Njc4OTo7PD0-P0A" // bytes 0x21..0x40
		serverKey     = "WGmv9FBUlzLLqu1eXfmzCm2jHLDldCutWtShp2jxpns"
		nonce         = "QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVpbXF1eX2A" // bytes 0x41..0x60
		proof         = "JD-Hr-klV13gQDno_qqoTHEEsVYtZPkATDAS4Kv5j4U"
	)
	rawDevice, _ := base64.StdEncoding.DecodeString(devicePrivate)
	device, err := ecdh.X25519().NewPrivateKey(rawDevice)
	if err != nil {
		t.Fatal(err)
	}
	if got := base64.StdEncoding.EncodeToString(device.PublicKey().Bytes()); got != devicePublic {
		t.Fatalf("device public %s", got)
	}
	if got := multies.DeviceKeyFor(device.PublicKey().Bytes()); got != deviceKey {
		t.Fatalf("device key %s", got)
	}
	rawServer, _ := base64.RawURLEncoding.DecodeString(serverPrivate)
	server, err := ecdh.X25519().NewPrivateKey(rawServer)
	if err != nil {
		t.Fatal(err)
	}
	if got := base64.RawURLEncoding.EncodeToString(server.PublicKey().Bytes()); got != serverKey {
		t.Fatalf("server key %s", got)
	}
	d := fixtureDevice{priv: device, pubKey: devicePublic}
	if got := d.proofFor(t, nonce, serverKey); got != proof {
		t.Fatalf("device proof %s", got)
	}
	shared, _ := server.ECDH(device.PublicKey())
	rawNonce, _ := base64.RawURLEncoding.DecodeString(nonce)
	if !proofMatches(shared, rawNonce, proof) {
		t.Fatal("the server does not accept the vector")
	}
	if proofMatches(shared, []byte(nonce), proof) {
		t.Fatal("a proof over the nonce text must not match")
	}
}

func TestMultiesServiceRoutesNeedTheSecret(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, _ := multiesServer(t, fake)
	tight := s.serviceAuthLim
	s.serviceAuthLim = newIPLimiters(6000, 6000)
	for name, auth := range map[string]string{"missing": "", "wrong": "Bearer wrong-secret-0123456789", "no scheme": fixtureServiceSecret, "other scheme": "Basic " + fixtureServiceSecret, "padded": "Bearer " + fixtureServiceSecret + " "} {
		h := map[string]string{}
		if auth != "" {
			h["Authorization"] = auth
		}
		if rec := serve(s, http.MethodGet, "/api/multies/presence?workspace_id=ws_fixture_a", nil, h); rec.Code != http.StatusUnauthorized {
			t.Errorf("presence %s: %d", name, rec.Code)
		}
		if rec := serve(s, http.MethodPost, "/api/multies/revoked", `{"enrollment_ids":["enr_0001"]}`, h); rec.Code != http.StatusUnauthorized {
			t.Errorf("revoked %s: %d", name, rec.Code)
		}
	}
	s.serviceAuthLim = tight
	ok := map[string]string{"Authorization": "Bearer " + fixtureServiceSecret}
	if rec := serve(s, http.MethodGet, "/api/multies/presence?workspace_id=ws_fixture_a", nil, ok); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"devices":[]}` {
		t.Fatalf("presence: %d %s", rec.Code, rec.Body)
	}
	if rec := serve(s, http.MethodPost, "/api/multies/revoked", `{"enrollment_ids":[]}`, ok); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"removed":0}` {
		t.Fatalf("revoked: %d %s", rec.Code, rec.Body)
	}
	for _, body := range []string{`{}`, `{"enrollment_ids":null}`, `{"enrollment_ids":["a b"]}`, `{"enrollment_ids":[],"more":1}`} {
		if rec := serve(s, http.MethodPost, "/api/multies/revoked", body, ok); rec.Code != http.StatusBadRequest {
			t.Errorf("revoked %s: %d", body, rec.Code)
		}
	}
	// Failed authentication is rate limited.
	limited := false
	for i := 0; i < 30 && !limited; i++ {
		limited = serve(s, http.MethodGet, "/api/multies/presence?workspace_id=ws_fixture_a", nil, nil).Code == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("failed service authentication is not rate limited")
	}
}

func TestMultiesPresenceListsEveryEnrolledDevice(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	got := phone.enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	tablet := newFixtureDevice(t)
	tablet.enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000003", teamB)
	st.Touch(got.NodeID)
	rec := serve(s, http.MethodGet, "/api/multies/presence?workspace_id=ws_fixture_a", nil, map[string]string{"Authorization": "Bearer " + fixtureServiceSecret})
	var out struct {
		Devices []struct {
			EnrollmentID string `json:"enrollment_id"`
			Online       *bool  `json:"online"`
			LastSeenMS   *int64 `json:"last_seen_ms"`
			MeshIP       string `json:"mesh_ip"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 {
		t.Fatalf("presence: %d %s", rec.Code, rec.Body)
	}
	if len(out.Devices) != 2 {
		t.Fatalf("presence lists %d devices, want both of team A, connected or not: %s", len(out.Devices), rec.Body)
	}
	for _, d := range out.Devices {
		if d.EnrollmentID == "" || d.Online == nil || *d.Online || d.LastSeenMS == nil || *d.LastSeenMS == 0 || !strings.HasPrefix(d.MeshIP, "100.") {
			t.Fatalf("presence entry %+v", d)
		}
	}
}

func TestMultiesRevokedRemovesTheDeviceAndPeersForgetIt(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone, tablet := newFixtureDevice(t), newFixtureDevice(t)
	a := phone.enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	b := tablet.enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	_, before := mapFor(t, s, a.JoinResponse)
	if len(before.Peers) != 1 {
		t.Fatalf("peers before %+v", before.Peers)
	}
	gone := st.Snapshot()
	var revoked string
	for _, n := range gone.Nodes {
		if n.ID == b.NodeID {
			revoked = n.EnrollmentID
		}
	}
	waited := make(chan int64, 1)
	go func() {
		network := before.Network.ID
		waited <- st.WaitForChange(network, before.Version, 5*time.Second)
	}()
	time.Sleep(20 * time.Millisecond)
	rec := serve(s, http.MethodPost, "/api/multies/revoked", map[string][]string{"enrollment_ids": {revoked, "enr_unknown"}}, map[string]string{"Authorization": "Bearer " + fixtureServiceSecret})
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"removed":1}` {
		t.Fatalf("revoked: %d %s", rec.Code, rec.Body)
	}
	if v := <-waited; v <= before.Version {
		t.Fatal("the peer's long poll was not woken")
	}
	_, after := mapFor(t, s, a.JoinResponse)
	if len(after.Peers) != 0 || after.Version <= before.Version {
		t.Fatalf("peers after %+v (version %d -> %d)", after.Peers, before.Version, after.Version)
	}
	if code, _ := mapFor(t, s, b.JoinResponse); code != http.StatusUnauthorized {
		t.Fatalf("revoked device's map: %d", code)
	}
	waitLeft(s)
	if len(fake.leftCalls()) != 0 {
		t.Fatal("Multies was told about a removal it asked for")
	}
}

func TestMultiesRecheckRemovesDevicesMultiesNoLongerAllows(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	keep := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	deny := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	moved := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000003", teamA)
	ids := enrollmentIDs(st)
	fake.mu.Lock()
	fake.denied[ids[deny.NodeID]] = true
	fake.ownerSwap[ids[moved.NodeID]] = "user_fixture_9"
	fake.mu.Unlock()
	before := s.multies.lastOK
	s.multiesRecheck(context.Background())
	if code, _ := mapFor(t, s, keep.JoinResponse); code != 200 {
		t.Fatalf("allowed device: %d", code)
	}
	if code, _ := mapFor(t, s, deny.JoinResponse); code != http.StatusUnauthorized {
		t.Fatalf("device Multies no longer allows: %d", code)
	}
	// Allowed under another owner is not a decision: nothing is removed and
	// the round does not count as answered.
	if code, _ := mapFor(t, s, moved.JoinResponse); code != 200 {
		t.Fatalf("device allowed under another owner was removed: %d", code)
	}
	if s.metrics.MultiesChecksFailed != 1 || s.multies.lastOK != before {
		t.Fatalf("disagreeing answer counted as a successful check (%d failures)", s.metrics.MultiesChecksFailed)
	}
	waitLeft(s)
	if len(fake.leftCalls()) != 0 {
		t.Fatal("Multies was told about removals it decided")
	}
}

func enrollmentIDs(st *Store) map[string]string {
	out := map[string]string{}
	for _, n := range st.Snapshot().Nodes {
		out[n.ID] = n.EnrollmentID
	}
	return out
}

func TestMultiesRecheckKeepsDevicesWhenMultiesIsUnreachable(t *testing.T) {
	for _, status := range []int{429, 500} {
		fake := newFakeMulties(t)
		s, _, clock := multiesServer(t, fake)
		phone := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
		fake.set("check", status)
		s.multiesRecheck(context.Background())
		if code, _ := mapFor(t, s, phone.JoinResponse); code != 200 {
			t.Fatalf("HTTP %d: device removed or paused at once: %d", status, code)
		}
		clock.Advance(MultiesOutageLimit - time.Minute)
		s.multiesRecheck(context.Background())
		if code, _ := mapFor(t, s, phone.JoinResponse); code != 200 {
			t.Fatalf("HTTP %d: paused before the limit: %d", status, code)
		}
		if s.metrics.MultiesChecksFailed != 2 {
			t.Fatalf("check failures counted %d", s.metrics.MultiesChecksFailed)
		}
		clock.Advance(time.Minute)
		s.multiesRecheck(context.Background())
		if code, _ := mapFor(t, s, phone.JoinResponse); code != http.StatusForbidden {
			t.Fatalf("HTTP %d: still served after the outage limit: %d", status, code)
		}
	}
}

func TestMultiesOutagePausesDevicesUntilACheckSucceeds(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, clock := multiesServer(t, fake)
	a := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	b := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	fake.set("check", 503)
	clock.Advance(MultiesOutageLimit)
	s.multiesRecheck(context.Background())
	if !st.MultiesHold() {
		t.Fatal("not paused after the outage limit")
	}
	rec := serve(s, http.MethodGet, "/api/map", nil, nodeHeadersFor(a.JoinResponse))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Multies") {
		t.Fatalf("paused map: %d %s", rec.Code, rec.Body)
	}
	node, _ := st.AuthorizeNode(a.NodeID, a.NodeToken)
	if st.RelayAdmitted(node.ID, node.NetworkID, node.PubKey) {
		t.Fatal("a paused device may still hold a relay connection")
	}
	other, _ := st.AuthorizeNode(b.NodeID, b.NodeToken)
	if st.RelayAllowed(node.ID, other.PubKey) {
		t.Fatal("a paused device may still relay")
	}
	rec = serve(s, http.MethodGet, "/api/relay/ws", nil, nodeHeadersFor(a.JoinResponse))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("paused relay: %d", rec.Code)
	}
	fake.set("check", 0)
	s.multiesRecheck(context.Background())
	if st.MultiesHold() {
		t.Fatal("still paused after a successful check")
	}
	if code, m := mapFor(t, s, a.JoinResponse); code != 200 || len(m.Peers) != 1 {
		t.Fatalf("after recovery: %d", code)
	}
}

func TestMultiesPauseDoesNotTouchOtherNetworks(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, clock := multiesServer(t, fake)
	newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	if _, err := st.CreateNetwork("home"); err != nil {
		t.Fatal(err)
	}
	key, _ := st.CreateAuthKey(st.Network("home").ID, "", true, 0)
	invited, err := st.Join(netmap.JoinRequest{Network: "home", Name: "laptop", PubKey: newFixtureDevice(t).pubKey, AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	fake.set("check", 500)
	clock.Advance(MultiesOutageLimit)
	s.multiesRecheck(context.Background())
	if code, _ := mapFor(t, s, *invited); code != 200 {
		t.Fatalf("an invited device was paused: %d", code)
	}
}

func TestMultiesWorkspacesStayIsolated(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	a1 := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	a2 := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	b1 := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000003", teamB)
	b2 := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000004", teamB)
	if len(st.Networks()) != 2 {
		t.Fatalf("networks %d", len(st.Networks()))
	}
	members := map[string][]enrolled{"ws_fixture_a": {a1, a2}, "ws_fixture_b": {b1, b2}}
	for workspace, devices := range members {
		for _, d := range devices {
			_, m := mapFor(t, s, d.JoinResponse)
			if m.Network.WorkspaceID != workspace || len(m.Peers) != 1 {
				t.Fatalf("%s: map %+v", workspace, m)
			}
			for _, p := range m.Peers {
				if p.NetworkID != m.Network.ID {
					t.Fatalf("%s sees a device of another workspace", workspace)
				}
			}
		}
	}
	a, _ := st.AuthorizeNode(a1.NodeID, a1.NodeToken)
	b, _ := st.AuthorizeNode(b1.NodeID, b1.NodeToken)
	if st.RelayAllowed(a.ID, b.PubKey) {
		t.Fatal("relay crosses workspaces")
	}
}

func TestMultiesReenrollingTheSameKeyKeepsTheDeviceAndRotatesItsCredential(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	first := phone.enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	firstNode, _ := st.AuthorizeNode(first.NodeID, first.NodeToken)
	again := teamA
	again.userID, again.userName = "user_fixture_4", "Fixture Person Four"
	second := phone.enrollVia(t, s, fake, "fixture-code-0000000002", again)
	if second.NodeID != first.NodeID || second.NodeToken == first.NodeToken {
		t.Fatalf("re-enroll: %+v after %+v", second, first)
	}
	node, err := st.AuthorizeNode(second.NodeID, second.NodeToken)
	if err != nil || node.IPv4 != firstNode.IPv4 || node.Name != firstNode.Name || node.OwnerID != "user_fixture_4" || node.EnrollmentID == firstNode.EnrollmentID {
		t.Fatalf("re-enrolled node %+v / %v", node, err)
	}
	if code, _ := mapFor(t, s, first.JoinResponse); code != http.StatusUnauthorized {
		t.Fatalf("the old credential still works: %d", code)
	}
	if len(st.Snapshot().Nodes) != 1 {
		t.Fatal("re-enrolling made a second device")
	}
	// The first enrollment being revoked later does not remove the device.
	rec := serve(s, http.MethodPost, "/api/multies/revoked", map[string][]string{"enrollment_ids": {firstNode.EnrollmentID}}, map[string]string{"Authorization": "Bearer " + fixtureServiceSecret})
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"removed":0}` {
		t.Fatalf("stale revocation: %d %s", rec.Code, rec.Body)
	}
}

func TestMultiesWorkspaceNetworksAdmitDevicesOnlyThroughMulties(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	got := phone.enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	network := st.Networks()[0]
	if _, err := st.Join(netmap.JoinRequest{Network: network.Name, Name: "stranger", PubKey: newFixtureDevice(t).pubKey}); err != ErrNotFound {
		t.Fatalf("a new device asked to join a workspace network: %v", err)
	}
	if _, err := st.CreateAuthKey(network.ID, "", true, 0); err != ErrWorkspaceNetwork {
		t.Fatalf("auth key for a workspace network: %v", err)
	}
	// The enrolled device may still refresh itself with its own credential.
	resp, err := st.Join(netmap.JoinRequest{Network: network.Name, Name: "fixture-phone", PubKey: phone.pubKey, NodeID: got.NodeID, NodeToken: got.NodeToken})
	if err != nil || !resp.Approved || resp.NodeID != got.NodeID {
		t.Fatalf("refresh: %+v / %v", resp, err)
	}
	if _, err := st.Join(netmap.JoinRequest{Network: network.Name, Name: "fixture-phone", PubKey: phone.pubKey, NodeID: got.NodeID, NodeToken: got.NodeToken, AuthKey: "mnet_fixture"}); err != ErrNotFound {
		t.Fatalf("refresh with a key: %v", err)
	}
}

func TestMultiesEnrollmentSurvivesARestart(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	got := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	reopened, err := Open(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	node, err := reopened.AuthorizeNode(got.NodeID, got.NodeToken)
	if err != nil || node.EnrollmentID == "" || node.OwnerID != "user_fixture_1" || node.OwnerName != "Fixture Person One" || node.DeviceName != "Fixture Device" || node.Platform != "android" || !node.Approved {
		t.Fatalf("after restart %+v / %v", node, err)
	}
	network := reopened.Network(node.NetworkID)
	if network == nil || network.WorkspaceID != "ws_fixture_a" || network.WorkspaceName != "Fixture Team A" {
		t.Fatalf("network after restart %+v", network)
	}
	// A later enrollment in the same workspace finds it by workspace ID.
	again, err := reopened.EnrollMulties(MultiesEnrollment{WorkspaceID: "ws_fixture_a", EnrollmentID: "enr_later", OwnerID: "user_fixture_1", Name: "later", PubKey: newFixtureDevice(t).pubKey})
	if err != nil || again.Network.ID != network.ID {
		t.Fatalf("later enrollment %+v / %v", again, err)
	}
}

func TestMultiesConcurrentEnrollmentsMakeOneNetwork(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	s.multiesLim = newIPLimiters(6000, 6000)
	var wg sync.WaitGroup
	const devices = 16
	results := make(chan int, devices)
	for i := 0; i < devices; i++ {
		d := newFixtureDevice(t)
		code := "fixture-code-concurrent-" + string(rune('a'+i))
		fake.approve(code, withChallenge(teamA))
		// One address per device: a client address may hold only a few
		// begun enrollments at once.
		addr := fmt.Sprintf("198.51.100.%d:4000", i+1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, nonce, proof := d.beginFrom(t, s, addr)
			results <- enrollFrom(s, addr, d.handoffBody(nonce, proof, code, teamA.workspaceID)).Code
		}()
	}
	wg.Wait()
	close(results)
	for code := range results {
		if code != 200 {
			t.Fatalf("concurrent enroll: %d", code)
		}
	}
	if n := len(st.Networks()); n != 1 {
		t.Fatalf("%d networks for one workspace", n)
	}
	seen := map[string]bool{}
	for _, n := range st.Snapshot().Nodes {
		if seen[n.IPv4] {
			t.Fatal("two devices share an address")
		}
		seen[n.IPv4] = true
	}
	if len(seen) != devices {
		t.Fatalf("%d devices saved", len(seen))
	}
}

// The exact JSON the app reads, with its keys pinned. Run with -v to see a
// sample of each.
func TestMultiesResponseShapes(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	fake.approve("fixture-code-0000000001", withChallenge(teamA))
	nonce, proof := phone.begin(t, s)
	rec := serve(s, http.MethodPost, "/api/multies/enroll", phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID), nil)
	var response map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != 200 {
		t.Fatalf("enroll: %d %s", rec.Code, rec.Body)
	}
	if !sameKeys(response, "node_id", "node_token", "approved", "workspace_name", "owner_name") {
		t.Fatalf("enroll response keys: %s", rec.Body)
	}
	t.Logf("enroll response: %s", rec.Body)
	var first netmap.JoinResponse
	json.Unmarshal(rec.Body.Bytes(), &first)
	settle(t, s, fake, first.NodeID)
	newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	mapRec := serve(s, http.MethodGet, "/api/map", nil, nodeHeadersFor(first))
	var m struct {
		Self          map[string]any   `json:"self"`
		Peers         []map[string]any `json:"peers"`
		Network       map[string]any   `json:"network"`
		WorkspaceName string           `json:"workspace_name"`
	}
	if err := json.Unmarshal(mapRec.Body.Bytes(), &m); err != nil || len(m.Peers) != 1 {
		t.Fatalf("map: %d %s", mapRec.Code, mapRec.Body)
	}
	for _, key := range []string{"owner_id", "owner_name", "device_name", "platform"} {
		if _, ok := m.Peers[0][key]; !ok {
			t.Errorf("peer lacks %s", key)
		}
		if _, ok := m.Self[key]; !ok {
			t.Errorf("self lacks %s", key)
		}
	}
	if _, ok := m.Peers[0]["enrollment_id"]; ok {
		t.Error("peer carries enrollment_id")
	}
	if m.WorkspaceName != "Fixture Team A" || m.Network["workspace_id"] != "ws_fixture_a" {
		t.Fatalf("map workspace: %s", mapRec.Body)
	}
	peer, _ := json.Marshal(m.Peers[0])
	t.Logf("map peer entry: %s", peer)
	self, _ := json.Marshal(m.Self)
	t.Logf("map self entry: %s", self)
	network, _ := json.Marshal(m.Network)
	t.Logf("map network: %s workspace_name=%q", network, m.WorkspaceName)
}

func sameKeys(m map[string]any, keys ...string) bool {
	if len(m) != len(keys) {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}

func TestMultiesCodeUsedTwiceIsRefused(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	thief := newFixtureDevice(t)
	nonce, proof := thief.begin(t, s)
	rec := serve(s, http.MethodPost, "/api/multies/enroll", thief.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID), nil)
	if rec.Code != http.StatusForbidden || len(st.Snapshot().Nodes) != 1 {
		t.Fatalf("second use of a code: %d %s", rec.Code, rec.Body)
	}
}
