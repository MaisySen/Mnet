package control

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"fintex.au/mnet/internal/multies"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

const fixtureServiceSecret = "fixture-service-secret-0123456789"

// fakeApproval is what a person approved in the fake Multies: a workspace
// and a user. deviceKey, when set, is answered instead of the one asked for.
type fakeApproval struct {
	workspaceID, workspaceName, userID, userName, role string
	challenge                                          string // handoff only
	deviceKey                                          string
}

// fakeMultiesService is a stand-in for Multies' service routes, for tests
// only. It checks the service secret like Multies does.
type fakeMultiesService struct {
	t   *testing.T
	srv *httptest.Server

	mu          sync.Mutex
	status      map[string]int    // route name -> forced HTTP status
	statusBody  map[string]string // route name -> body with the forced status
	codes       map[string]fakeApproval
	enrollments map[string]multies.Enrollment
	denied      map[string]bool   // enrollment ID -> answer allowed:false
	ownerSwap   map[string]string // enrollment ID -> answer this user ID instead
	calls       map[string]int
	left        [][]string
	next        int

	state *fakeStateStore // GET and PUT /api/mnet/service/state

	sharing map[string]json.RawMessage // enrollment ID -> sharing in a check; absent: see sharingOfLocked
	noShare bool                       // answer checks the way Multies did before permissions
	device  []map[string]any           // bodies of service/device, oldest first
	view    string                     // the device view it answers
}

const ownGrant = `{"kind":"mine","id":"","level":"control"}`

// sharingJSON is a device's sharing as Multies writes it.
func sharingJSON(rev int, name, grants string) string {
	return fmt.Sprintf(`{"rev":%d,"deviceName":%q,"grants":[%s],"alwaysAllowed":true,"alwaysStop":0,"always":[],"paused":false}`, rev, name, grants)
}

// sharingOfLocked is what Multies says id shares: what a test set, else what a new
// device shares, which is everything with its owner's other devices.
func (f *fakeMultiesService) sharingOfLocked(id string) json.RawMessage {
	if set, ok := f.sharing[id]; ok {
		return set
	}
	return json.RawMessage(sharingJSON(1, f.enrollments[id].DeviceName, ownGrant))
}

func (f *fakeMultiesService) share(id, sharing string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sharing == nil {
		f.sharing = map[string]json.RawMessage{}
	}
	f.sharing[id] = json.RawMessage(sharing)
}

func (f *fakeMultiesService) lastDevice(t *testing.T) map[string]any {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.device) == 0 {
		t.Fatal("no service/device call")
	}
	return f.device[len(f.device)-1]
}

func newFakeMulties(t *testing.T) *fakeMultiesService {
	f := &fakeMultiesService{t: t, status: map[string]int{}, codes: map[string]fakeApproval{}, enrollments: map[string]multies.Enrollment{}, denied: map[string]bool{}, ownerSwap: map[string]string{}, calls: map[string]int{}, state: newFakeStateStore(t)}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMultiesService) set(route string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if status == 0 {
		delete(f.status, route)
	} else {
		f.status[route] = status
	}
}

// setAnswer forces one route's status and body, as Multies writes its errors.
func (f *fakeMultiesService) setAnswer(route string, status int, body string) {
	f.set(route, status)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statusBody == nil {
		f.statusBody = map[string]string{}
	}
	f.statusBody[route] = body
}

func (f *fakeMultiesService) approve(code string, a fakeApproval) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a.role == "" {
		a.role = "member"
	}
	f.codes[code] = a
}

func (f *fakeMultiesService) count(route string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[route]
}

func (f *fakeMultiesService) leftCalls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.left...)
}

func (f *fakeMultiesService) serve(w http.ResponseWriter, r *http.Request) {
	route := strings.TrimPrefix(r.URL.Path, "/api/mnet/service/")
	if route == "state" {
		// Its own lock: a held write must not block checks.
		f.state.serve(w, r)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[route]++
	if r.Header.Get("Authorization") != "Bearer "+fixtureServiceSecret || r.Header.Get("Cookie") != "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if status := f.status[route]; status != 0 {
		body := `{"error":"fixture upstream detail"}`
		if b, ok := f.statusBody[route]; ok {
			body = b
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
		return
	}
	var body map[string]any
	if json.Unmarshal(raw, &body) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	str := func(k string) string { s, _ := body[k].(string); return s }
	answer := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	switch route {
	case "exchange", "redeem":
		a, ok := f.codes[str("code")]
		if !ok || (route == "exchange" && (a.challenge != str("challenge") || a.workspaceID != str("workspaceId"))) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		delete(f.codes, str("code"))
		f.next++
		key := str("deviceKey")
		if a.deviceKey != "" {
			key = a.deviceKey
		}
		name := str("deviceName")
		if name == "" {
			name = "Fixture Device"
		}
		e := multies.Enrollment{EnrollmentID: fmt.Sprintf("enr_%04d", f.next), UserID: a.userID, UserName: a.userName, WorkspaceID: a.workspaceID, WorkspaceName: a.workspaceName, DeviceKey: key, DeviceName: name, Platform: str("platform"), Role: a.role}
		f.enrollments[e.EnrollmentID] = e
		answer(e)
	case "check":
		type result struct {
			ID          string          `json:"id"`
			Allowed     bool            `json:"allowed"`
			UserID      *string         `json:"userId"`
			UserName    *string         `json:"userName"`
			WorkspaceID *string         `json:"workspaceId"`
			Role        *string         `json:"role"`
			Sharing     json.RawMessage `json:"sharing,omitempty"`
		}
		out := struct {
			Results []result `json:"results"`
		}{Results: []result{}}
		ids, _ := body["enrollmentIds"].([]any)
		for _, v := range ids {
			id, _ := v.(string)
			e, known := f.enrollments[id]
			if !known || f.denied[id] {
				out.Results = append(out.Results, result{ID: id})
				continue
			}
			user := e.UserID
			if swap := f.ownerSwap[id]; swap != "" {
				user = swap
			}
			r := result{ID: id, Allowed: true, UserID: &user, UserName: &e.UserName, WorkspaceID: &e.WorkspaceID, Role: &e.Role}
			if !f.noShare {
				r.Sharing = f.sharingOfLocked(id)
			}
			out.Results = append(out.Results, r)
		}
		answer(out)
	case "left":
		var ids []string
		list, _ := body["enrollmentIds"].([]any)
		for _, v := range list {
			id, _ := v.(string)
			ids = append(ids, id)
			delete(f.enrollments, id)
		}
		f.left = append(f.left, ids)
		answer(map[string]int{"removed": len(ids)})
	case "device":
		f.device = append(f.device, body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, f.view)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// fakeClock is a settable time source.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// multiesServer is a control server with enrollment through the fake
// Multies, a real relay hub and a settable clock.
func multiesServer(t *testing.T, fake *fakeMultiesService) (*Server, *Store, *fakeClock) {
	t.Helper()
	st, err := Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := NewServerWithOptions(st, relay.NewHub(), "https://control.test", "fixture-admin", ServerOptions{MultiesURL: fake.srv.URL, MultiesSecret: fixtureServiceSecret})
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{now: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	s.multies.now = clock.Now
	s.multies.policy.Now = clock.Now
	s.multies.lastOK = clock.Now()
	s.multies.leftDelays = []time.Duration{0, time.Millisecond, time.Millisecond}
	t.Cleanup(s.multies.leftWG.Wait)
	return s, st, clock
}

// fixtureDevice is a phone with a WireGuard key pair.
type fixtureDevice struct {
	priv   *ecdh.PrivateKey
	pubKey string // standard base64, as in netmap.JoinRequest
}

func newFixtureDevice(t *testing.T) fixtureDevice {
	t.Helper()
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return fixtureDevice{priv: priv, pubKey: base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes())}
}

func (d fixtureDevice) deviceKey() string {
	return multies.DeviceKeyFor(d.priv.PublicKey().Bytes())
}

func serve(s *Server, method, target string, body any, headers map[string]string) *httptest.ResponseRecorder {
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	default:
		raw, _ := json.Marshal(b)
		reader = bytes.NewReader(raw)
	}
	r := httptest.NewRequest(method, "https://control.test"+target, reader)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	return rec
}

// begin starts an attempt and returns the nonce and the proof this device
// computes for it.
func (d fixtureDevice) begin(t *testing.T, s *Server) (nonce, proof string) {
	t.Helper()
	rec := serve(s, http.MethodPost, "/api/multies/enroll/begin", map[string]string{"pubkey": d.pubKey}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("begin: %d %s", rec.Code, rec.Body)
	}
	var got struct {
		Nonce     string `json:"nonce"`
		ServerKey string `json:"server_key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got.Nonce, d.proofFor(t, got.Nonce, got.ServerKey)
}

func (d fixtureDevice) proofFor(t *testing.T, nonce, serverKey string) string {
	t.Helper()
	rawKey, err := base64.RawURLEncoding.DecodeString(serverKey)
	if err != nil {
		t.Fatal(err)
	}
	server, err := ecdh.X25519().NewPublicKey(rawKey)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := d.priv.ECDH(server)
	if err != nil {
		t.Fatal(err)
	}
	rawNonce, err := base64.RawURLEncoding.DecodeString(nonce)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, shared)
	mac.Write(rawNonce)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

const fixtureVerifier = "fixture-verifier-0123456789-abcdefghijklmnopqrstuvwxyz"

func fixtureChallenge() string {
	sum := sha256.Sum256([]byte(fixtureVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// handoffBody is a path A enrollment for code in workspace.
func (d fixtureDevice) handoffBody(nonce, proof, code, workspace string) map[string]any {
	return map[string]any{
		"pubkey": d.pubKey, "name": "fixture-phone", "device_name": "Fixture Phone", "platform": "android",
		"nonce": nonce, "proof": proof,
		"handoff": map[string]string{"code": code, "verifier": fixtureVerifier, "workspace_id": workspace, "state": "fixture-state-0123456789", "challenge": fixtureChallenge(), "redirect_uri": "mnet://multies/callback"},
	}
}

// addCodeBody is a path B enrollment.
func (d fixtureDevice) addCodeBody(nonce, proof, code string) map[string]any {
	return map[string]any{
		"pubkey": d.pubKey, "name": "fixture-tablet", "device_name": "Fixture Tablet", "platform": "android",
		"nonce": nonce, "proof": proof, "add_code": code,
	}
}

type enrolled struct {
	netmap.JoinResponse
	WorkspaceName string `json:"workspace_name"`
	OwnerName     string `json:"owner_name"`
}

// enrollVia runs begin and enroll for an approval the fake Multies holds.
func (d fixtureDevice) enrollVia(t *testing.T, s *Server, fake *fakeMultiesService, code string, a fakeApproval) enrolled {
	t.Helper()
	a.challenge = fixtureChallenge()
	fake.approve(code, a)
	nonce, proof := d.begin(t, s)
	rec := serve(s, http.MethodPost, "/api/multies/enroll", d.handoffBody(nonce, proof, code, a.workspaceID), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("enroll: %d %s", rec.Code, rec.Body)
	}
	var out enrolled
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	settle(t, s, fake, out.NodeID)
	return out
}

func enrollmentOf(s *Server, nodeID string) string {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if n := s.store.data.Nodes[nodeID]; n != nil {
		return n.EnrollmentID
	}
	return ""
}

// settle is what happens in the moments after an enrollment: a check says
// what the device shares, and the device asks for its map.
func settle(t *testing.T, s *Server, fake *fakeMultiesService, nodeID string) {
	t.Helper()
	id := enrollmentOf(s, nodeID)
	fake.mu.Lock()
	raw := fake.sharingOfLocked(id)
	fake.mu.Unlock()
	s.store.ApplySharing(map[string]*multies.Sharing{id: mustSharing(t, string(raw))})
	if err := s.store.SaveSharing(); err != nil {
		t.Logf("sharing not saved: %v", err)
	}
	s.store.SetCaps(nodeID, netmap.CapAccess1, nil)
}

func mustSharing(t *testing.T, raw string) *multies.Sharing {
	t.Helper()
	sh, ok := multies.ParseSharing([]byte(raw))
	if !ok {
		t.Fatalf("not a sharing: %s", raw)
	}
	return sh
}

func nodeHeadersFor(j netmap.JoinResponse) map[string]string {
	return map[string]string{"X-Node-ID": j.NodeID, "X-Node-Token": j.NodeToken, netmap.CapsHeader: netmap.CapAccess1}
}

func mapFor(t *testing.T, s *Server, j netmap.JoinResponse) (int, *netmap.Map) {
	t.Helper()
	rec := serve(s, http.MethodGet, "/api/map", nil, nodeHeadersFor(j))
	if rec.Code != http.StatusOK {
		return rec.Code, nil
	}
	var m netmap.Map
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return rec.Code, &m
}

func waitLeft(s *Server) { s.multies.leftWG.Wait() }

var teamA = fakeApproval{workspaceID: "ws_fixture_a", workspaceName: "Fixture Team A", userID: "user_fixture_1", userName: "Fixture Person One"}
var teamB = fakeApproval{workspaceID: "ws_fixture_b", workspaceName: "Fixture Team B", userID: "user_fixture_2", userName: "Fixture Person Two"}

var _ = context.Background
