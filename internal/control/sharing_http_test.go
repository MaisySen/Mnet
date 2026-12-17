package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// fixtureView is a device view as Multies answers it.
const fixtureView = `{"device":{"id":"enr_0001","name":"Bidur's phone","platform":"android"},
 "grants":[{"kind":"mine","id":"","name":"","level":"control"},{"kind":"person","id":"usr_sam","name":"Sam","level":"view"}],
 "people":[{"id":"usr_sam","name":"Sam"}],
 "devices":[{"id":"enr_0002","name":"Bidur's iPhone","platform":"ios"}],
 "policy":{"always_allowed":true},"always_stop":0,
 "history":[{"id":"ses_1","viewer":null,"viewer_device":"Sam's phone","level":"view","unattended":true,"started_ms":5,"ended_ms":null,"ended_by":null}],
 "notices":[{"kind":"opened","session":{"id":"ses_1","viewer":"Sam","viewer_device":"Sam's phone","level":"view","unattended":true,"started_ms":5,"ended_ms":9,"ended_by":"viewer"},"device":"Bidur's PC"},{"kind":"joined","id":"enr_0002","name":"Pixel 7","at_ms":7}]}`

func (f *fakeMultiesService) setView(view string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.view = view
}

func TestDeviceViewIsPassedOnWithKeys(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, clock := multiesServer(t, fake)
	phone := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	second := newFixtureDevice(t)
	second.enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	get := func() *httptest.ResponseRecorder {
		clock.Advance(viewTTL) // the last answer is not given again
		return serve(s, http.MethodGet, "/api/sharing", nil, nodeHeadersFor(phone.JoinResponse))
	}
	fake.setView(fixtureView)
	rec := get()
	if got := fake.lastDevice(t); !reflect.DeepEqual(got, map[string]any{"enrollmentId": "enr_0001", "op": "get"}) {
		t.Fatalf("Multies was asked %v", got)
	}
	want := `{"device":{"id":"enr_0001","name":"Bidur's phone","platform":"android"},` +
		`"grants":[{"kind":"mine","id":"","name":"","level":"control"},{"kind":"person","id":"usr_sam","name":"Sam","level":"view"}],` +
		`"people":[{"id":"usr_sam","name":"Sam"}],` +
		`"devices":[{"id":"enr_0002","name":"Bidur's iPhone","platform":"ios","pubkey":"` + second.pubKey + `"}],` +
		`"policy":{"always_allowed":true},"always_stop":0,` +
		`"history":[{"id":"ses_1","viewer":"","viewer_device":"Sam's phone","level":"view","unattended":true,"started_ms":5,"ended_ms":0,"ended_by":""}],` +
		`"notices":[{"kind":"opened","session":{"id":"ses_1","viewer":"Sam","viewer_device":"Sam's phone","level":"view","unattended":true,"started_ms":5,"ended_ms":9,"ended_by":"viewer"},"device":"Bidur's PC"},{"kind":"joined","id":"enr_0002","name":"Pixel 7","at_ms":7}]}`
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || got != want {
		t.Fatalf("answer %d\n got %s\nwant %s", rec.Code, got, want)
	}

	// The same view in the letter case of Multies' other answers.
	fake.setView(strings.NewReplacer("always_allowed", "alwaysAllowed", "always_stop", "alwaysStop", "viewer_device", "viewerDevice", "started_ms", "startedMs", "ended_ms", "endedMs", "ended_by", "endedBy", "at_ms", "atMs").Replace(fixtureView))
	if rec := get(); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("camelCase: %d %s", rec.Code, rec.Body)
	}

	// A device its owner has not seen yet gets no history and no keys.
	var withheld map[string]any
	json.Unmarshal([]byte(fixtureView), &withheld)
	delete(withheld, "history")
	delete(withheld, "notices")
	raw, _ := json.Marshal(withheld)
	fake.setView(string(raw))
	rec = get()
	if body := rec.Body.String(); rec.Code != 200 || strings.Contains(body, "pubkey") || strings.Contains(body, "history") || strings.Contains(body, "notices") {
		t.Fatalf("withheld: %d %s", rec.Code, body)
	}
}

// Each op reaches Multies in its agreed shape and for the caller only.
func TestDeviceOpsReachMultiesForTheCallerOnly(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	viewer := newFixtureDevice(t)
	viewer.enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	fake.setView(fixtureView)
	s.sharingLim = newIPLimiters(100000, 100000)
	defer wideOpen(s)()
	post := func(body string) int {
		return serve(s, http.MethodPost, "/api/sharing", body, nodeHeadersFor(phone.JoinResponse)).Code
	}
	for _, c := range [][2]string{
		{`{"op":"get"}`, `{"op":"get"}`},
		{`{"op":"grant","kind":"person","target_id":"usr_sam","level":"view"}`, `{"op":"grant","kind":"person","targetId":"usr_sam","level":"view"}`},
		{`{"op":"grant","kind":"everyone","level":"none"}`, `{"op":"grant","kind":"everyone","targetId":"","level":"none"}`},
		{`{"op":"rename","device_name":" Bidur's  phone "}`, `{"op":"rename","deviceName":"Bidur's phone"}`},
		{`{"op":"always","always":[{"kind":"device","target_id":"enr_0002","level":"control","until":null}],"paused":true,"stop_seen":2}`,
			`{"op":"always","always":[{"kind":"device","targetId":"enr_0002","level":"control","until":null}],"paused":true,"stopSeen":2}`},
		{`{"op":"always","always":[],"paused":false,"stop_seen":0}`, `{"op":"always","always":[],"paused":false,"stopSeen":0}`},
		{`{"op":"session_start","session_id":"ses_1","viewer_pubkey":"` + viewer.pubKey + `","level":"view","unattended":false}`,
			`{"op":"session_start","sessionId":"ses_1","viewerEnrollmentId":"enr_0002","level":"view","unattended":false}`},
		{`{"op":"session_level","session_id":"ses_1","level":"control"}`, `{"op":"session_level","sessionId":"ses_1","level":"control"}`},
		{`{"op":"session_end","session_id":"ses_1","ended_by":"permission"}`, `{"op":"session_end","sessionId":"ses_1","endedBy":"permission"}`},
		{`{"op":"seen","sessions":["ses_1"],"joins":["enr_0002"]}`, `{"op":"seen","sessions":["ses_1"],"joins":["enr_0002"]}`},
		{`{"op":"seen","sessions":["ses_1"]}`, `{"op":"seen","sessions":["ses_1"],"joins":[]}`},
		{`{"op":"remove","enrollment_id2":"enr_0002"}`, `{"op":"remove","enrollmentId2":"enr_0002"}`},
	} {
		if code := post(c[0]); code != 200 {
			t.Errorf("%s: %d", c[0], code)
			continue
		}
		var want map[string]any
		json.Unmarshal([]byte(c[1]), &want)
		want["enrollmentId"] = "enr_0001"
		if got := fake.lastDevice(t); !reflect.DeepEqual(got, want) {
			t.Errorf("%s\n sent %v\n want %v", c[0], got, want)
		}
	}
	// A viewer removed before its session was reported is still named.
	if _, err := s.store.RemoveMultiesEnrollments([]string{"enr_0002"}); err != nil {
		t.Fatal(err)
	}
	if code := post(`{"op":"session_start","session_id":"ses_2","viewer_pubkey":"` + viewer.pubKey + `","level":"view","unattended":true}`); code != 200 || fake.lastDevice(t)["viewerEnrollmentId"] != "enr_0002" {
		t.Errorf("a removed viewer: %d, sent %v", code, fake.lastDevice(t))
	}
	calls := fake.count("device")
	for _, body := range []string{
		``, `[]`, `{}`, `{"op":"stop-always"}`, `{"op":"get","op":"grant"}`,
		`{"op":"get","enrollment_id":"enr_0002"}`, `{"op":"get","enrollmentId":"enr_0002"}`,
		`{"op":"grant","kind":"person","target_id":"","level":"view"}`, `{"op":"grant","kind":"mine","target_id":"","level":"admin"}`,
		`{"op":"grant","kind":"person","target_id":"usr_sam"}`, `{"op":"rename","device_name":"   "}`,
		`{"op":"always","always":[]}`, `{"op":"always","always":[{"kind":"everyone","target_id":"","level":"view","until":null}],"paused":false,"stop_seen":0}`,
		`{"op":"session_start","session_id":"ses_1","viewer_pubkey":"` + newFixtureDevice(t).pubKey + `","level":"view","unattended":false}`,
		`{"op":"session_start","session_id":"ses_1","viewer_pubkey":"","level":"view","unattended":false}`,
		`{"op":"session_level","session_id":"ses_1","level":"see"}`, `{"op":"session_end","session_id":"ses_1","ended_by":"admin"}`,
		`{"op":"remove","enrollment_id2":"enr_0001"}`, `{"op":"seen","sessions":["../x"]}`,
	} {
		if code := post(body); code != 400 {
			t.Errorf("%s: %d, want 400", body, code)
		}
	}
	if fake.count("device") != calls {
		t.Error("a request that cannot be right reached Multies")
	}
}

// wideOpen makes the budget of calls to Multies no concern of a test: time
// for it runs fast.
func wideOpen(s *Server) (stop func()) {
	before := s.multies.now
	var at time.Time
	s.multies.now = func() time.Time {
		if at.IsZero() {
			at = before()
		}
		at = at.Add(time.Second)
		return at
	}
	return func() { s.multies.now = before }
}

func TestSharingRouteRefusalsAndLimits(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, clock := multiesServer(t, fake)
	phone := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	other := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	fake.setView(fixtureView)
	get := func(j netmap.JoinResponse) *httptest.ResponseRecorder {
		return serve(s, http.MethodGet, "/api/sharing", nil, nodeHeadersFor(j))
	}
	if rec := serve(s, http.MethodGet, "/api/sharing?node_id="+phone.NodeID+"&token="+phone.NodeToken, nil, nil); rec.Code != 401 {
		t.Fatalf("a credential in the address: %d", rec.Code)
	}
	if rec := get(netmap.JoinResponse{NodeID: phone.NodeID, NodeToken: other.NodeToken}); rec.Code != 401 {
		t.Fatalf("another device's credential: %d", rec.Code)
	}
	before, _ := st.Map(phone.NodeID)
	for status, want := range map[int]int{500: 503, 503: 503, 429: 503, 404: 404, 401: 503, 403: 403, 400: 400, 409: 400} {
		fake.set("device", status)
		rec := get(phone.JoinResponse)
		if rec.Code != want || strings.Contains(rec.Body.String(), "upstream") {
			t.Errorf("Multies answers %d: %d %s, want %d", status, rec.Code, rec.Body, want)
		}
		if want == 404 && strings.TrimSpace(rec.Body.String()) != `{"error":"Not available yet. Try again later."}` {
			t.Errorf("a Multies from before permissions: %s", rec.Body)
		}
		if want == 503 && rec.Header().Get("Retry-After") != "5" {
			t.Errorf("Multies answers %d: Retry-After %q", status, rec.Header().Get("Retry-After"))
		}
	}
	fake.set("device", 0)
	fake.setView(`{"device":{}}`)
	if rec := get(phone.JoinResponse); rec.Code != 503 {
		t.Fatalf("an answer that is not a view: %d", rec.Code)
	}
	if after, _ := st.Map(phone.NodeID); after.Version != before.Version || len(after.Peers) != len(before.Peers) {
		t.Fatal("Multies being down changed something")
	}
	fake.setView(fixtureView)
	limited := 0
	for i := 0; i < 70; i++ {
		if rec := get(phone.JoinResponse); rec.Code == 429 {
			limited++
			if rec.Header().Get("Retry-After") == "" {
				t.Fatal("no Retry-After")
			}
		}
	}
	if limited == 0 {
		t.Fatal("one device is not limited")
	}
	if rec := get(other.JoinResponse); rec.Code != 200 {
		t.Fatalf("one device's limit stopped another: %d", rec.Code)
	}

	// All devices of a person together, and the minute check does not come
	// out of it.
	clock.Advance(time.Hour)
	s.sharingLim = newIPLimiters(100000, 100000)
	calls := fake.count("device")
	for i := 0; i < 100; i++ {
		// Not a question: the answer to one is given again for a moment.
		serve(s, http.MethodPost, "/api/sharing", `{"op":"seen","sessions":["ses_1"]}`, nodeHeadersFor(phone.JoinResponse))
	}
	if n := fake.count("device") - calls; n != ownerCallBurst {
		t.Fatalf("%d calls at once, want one person's %d", n, ownerCallBurst)
	}
	checks := fake.count("check")
	s.multiesRecheck(context.Background())
	if fake.count("check") != checks+1 {
		t.Fatal("the check was starved")
	}

	// A device joined with an invite has none of this.
	inv, invStore := goldenInviteNetwork(t)
	inv.multies = s.multies
	if rec := serve(inv, http.MethodGet, "/api/sharing", nil, map[string]string{"X-Node-ID": "node-phone", "X-Node-Token": "token-phone"}); rec.Code != 404 {
		t.Fatalf("an invite device: %d", rec.Code)
	}
	if invStore.Version() != 0 {
		t.Fatal("the question changed an invite network")
	}
}
