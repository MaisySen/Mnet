package mobile

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"

	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/daemon"
)

// fakeControl is a control server with the Multies routes of the contract.
// It checks the key proof and the PKCE pair itself, so a wrong proof or a
// wrong verifier fails here as it would there.
type fakeControl struct {
	t   *testing.T
	srv *httptest.Server
	mu  sync.Mutex

	enabled      bool
	multiesURL   string
	configStatus int
	enrollStatus int    // non-zero: answer enroll with this status
	enrollReason string // and this sentence
	mapFails     int    // answer this many map requests with 500 first
	selfName     string // the device name the map gives this device, as Multies recorded it
	asleep       int    // answer this many config requests with 503 first
	configCalls  int

	begun     map[string][2][]byte // pubkey -> server private key, nonce
	codes     map[string]bool      // handoff codes Multies would still accept
	addCodes  map[string]bool
	enrolled  []map[string]any
	nodes     int
	lastProof string
}

func newFakeControl(t *testing.T) *fakeControl {
	f := &fakeControl{t: t, enabled: true, multiesURL: "https://multies.example", begun: map[string][2][]byte{},
		codes: map[string]bool{"code-1-0123456789": true}, addCodes: map[string]bool{"ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA": true}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	saved := multiesHTTP
	t.Cleanup(func() { multiesHTTP = saved })
	return f
}

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (f *fakeControl) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fail := func(code int, msg string) {
		w.WriteHeader(code)
		fmt.Fprintf(w, `{"error":%q}`, msg)
	}
	switch r.URL.Path {
	case "/api/multies/config":
		f.configCalls++
		if f.configStatus != 0 {
			fail(f.configStatus, "nope")
			return
		}
		if f.asleep > 0 {
			// A host that is still starting answers 503 with a wait.
			f.asleep--
			w.Header().Set("Retry-After", "1")
			fail(503, "Mnet is starting. Try again in a moment.")
			return
		}
		fmt.Fprintf(w, `{"enabled":%v,"multies_url":%q}`, f.enabled, f.multiesURL)
	case "/api/multies/enroll/begin":
		var body struct{ PubKey string }
		json.NewDecoder(r.Body).Decode(&body)
		priv := make([]byte, 32)
		nonce := make([]byte, 32)
		rand.Read(priv)
		rand.Read(nonce)
		pub, _ := curve25519.X25519(priv, curve25519.Basepoint)
		f.begun[body.PubKey] = [2][]byte{priv, nonce}
		fmt.Fprintf(w, `{"nonce":%q,"server_key":%q}`, b64url(nonce), b64url(pub))
	case "/api/multies/enroll":
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.enrolled = append(f.enrolled, body)
		pubKey, _ := body["pubkey"].(string)
		begun, ok := f.begun[pubKey]
		delete(f.begun, pubKey)
		devicePub, _ := base64.StdEncoding.DecodeString(pubKey)
		if !ok || body["nonce"] != b64url(begun[1]) || len(devicePub) != 32 {
			fail(403, "No enrollment was started for this device.")
			return
		}
		shared, _ := curve25519.X25519(begun[0], devicePub)
		mac := hmac.New(sha256.New, shared)
		mac.Write(begun[1])
		f.lastProof, _ = body["proof"].(string)
		if !hmac.Equal([]byte(b64url(mac.Sum(nil))), []byte(f.lastProof)) {
			fail(403, "This device could not prove its key.")
			return
		}
		// The nonce is used up once the proof passes (contract L.6), so
		// anything after this, a 503 included, needs a new begin.
		if f.enrollStatus != 0 {
			fail(f.enrollStatus, f.enrollReason)
			return
		}
		handoff, _ := body["handoff"].(map[string]any)
		addCode, _ := body["add_code"].(string)
		switch {
		case handoff != nil && addCode == "":
			verifier, _ := handoff["verifier"].(string)
			sum := sha256.Sum256([]byte(verifier))
			code, _ := handoff["code"].(string)
			if handoff["challenge"] != b64url(sum[:]) || handoff["redirect_uri"] != "mnet://multies/callback" || !f.codes[code] || handoff["workspace_id"] != "ws_1" {
				fail(403, "This sign-in is no longer valid.")
				return
			}
			delete(f.codes, code)
		case handoff == nil && addCode != "":
			if !f.addCodes[addCode] {
				fail(403, "This code has expired. Ask for a new one in Multies.")
				return
			}
			delete(f.addCodes, addCode)
		default:
			fail(400, "bad request")
			return
		}
		f.nodes++
		fmt.Fprintf(w, `{"node_id":"node-%d","node_token":"token-%d","approved":true,"workspace_name":"Fintex","owner_name":"Priya"}`, f.nodes, f.nodes)
	case "/api/map":
		if r.Header.Get("X-Node-ID") == "" || r.Header.Get("X-Node-Token") == "" {
			fail(401, "unknown node or token")
			return
		}
		if f.mapFails > 0 {
			f.mapFails--
			fail(500, "busy")
			return
		}
		self := `{"ipv4":"100.64.0.2"}`
		if f.selfName != "" {
			self = fmt.Sprintf(`{"ipv4":"100.64.0.2","device_name":%q}`, f.selfName)
		}
		fmt.Fprintf(w, `{"version":3,"network":{"id":"net_abc","name":"ws-ws-1","workspace_id":"ws_1","workspace_name":"Fintex"},"self":%s,"workspace_name":"Fintex"}`, self)
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(404)
	}
}

// signIn begins a sign-in and returns its link's query.
func signIn(t *testing.T, f *fakeControl, dir string) url.Values {
	t.Helper()
	link, err := MultiesBeginSignIn(dir, f.srv.URL, "https://multies.example", "  Priya's\tGalaxy S23 \x07 ")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host != "multies.example" || u.Path != "/mnet/authorize" {
		t.Fatalf("authorize link = %q", link)
	}
	return u.Query()
}

func callback(state, code string) string {
	return "mnet://multies/callback?state=" + url.QueryEscape(state) + "&workspaceId=ws_1&code=" + url.QueryEscape(code)
}

func savedAttempt(t *testing.T, dir string) *attempt {
	t.Helper()
	a, err := loadAttempt(dir)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func kind(err error) string { return MultiesErrorKind(err) }

func TestMultiesConfigOffersSignInOnlyForAUsableMulties(t *testing.T) {
	f := newFakeControl(t)
	got, err := MultiesConfig(f.srv.URL)
	if err != nil || got != `{"enabled":true,"multies_url":"https://multies.example"}` {
		t.Fatalf("config = %s, %v", got, err)
	}
	for _, bad := range []string{"http://multies.example", "https://user@multies.example", "https://multies.example/path", "javascript:alert(1)", ""} {
		f.multiesURL = bad
		if got, err = MultiesConfig(f.srv.URL); err != nil || !strings.Contains(got, `"enabled":false`) {
			t.Errorf("multies url %q: config = %s, %v; want off", bad, got, err)
		}
	}
	f.multiesURL = "https://multies.example"
	f.configStatus = 404
	if got, err = MultiesConfig(f.srv.URL); err != nil || !strings.Contains(got, `"enabled":false`) {
		t.Fatalf("404 config = %s, %v; want off", got, err)
	}
	f.configStatus = 503
	if _, err = MultiesConfig(f.srv.URL); kind(err) != MultiesDown {
		t.Fatalf("503 config err = %v", err)
	}
	f.configStatus = 429
	if _, err = MultiesConfig(f.srv.URL); kind(err) != MultiesBusy {
		t.Fatalf("429 config err = %v", err)
	}
	f.srv.Close()
	if _, err = MultiesConfig(f.srv.URL); kind(err) != MultiesUnreachable {
		t.Fatalf("closed server err = %v; want unreachable", err)
	}
	if _, err = MultiesConfig("ftp://control.example"); kind(err) != MultiesBadLink {
		t.Fatalf("ftp control err = %v", err)
	}
}

func TestSignInLinkCarriesTheContractFieldsAndSavesTheAttemptPrivately(t *testing.T) {
	f := newFakeControl(t)
	dir := t.TempDir()
	q := signIn(t, f, dir)
	st, err := daemon.LoadState(dir)
	if err != nil || st.PublicKey == "" || st.NodeID != "" {
		t.Fatalf("state after begin = %+v, %v", st, err)
	}
	raw, _ := base64.StdEncoding.DecodeString(st.PublicKey)
	sum := sha256.Sum256(raw)
	a := savedAttempt(t, dir)
	verifierSum := sha256.Sum256([]byte(a.Verifier))
	want := map[string]string{
		"redirectUri": "mnet://multies/callback", "deviceKey": b64url(sum[:]), "challenge": b64url(verifierSum[:]),
		"state": a.State, "platform": "android", "capability": "enroll", "deviceName": "Priya's Galaxy S23",
	}
	for key, value := range want {
		if q.Get(key) != value {
			t.Errorf("%s = %q, want %q", key, q.Get(key), value)
		}
	}
	if len(q) != len(want) {
		t.Errorf("link has %d fields, want %d: %v", len(q), len(want), q)
	}
	if len(q.Get("deviceKey")) != 43 || len(a.State) != 43 || len(a.Verifier) < 43 || len(a.Verifier) > 128 {
		t.Errorf("deviceKey/state/verifier lengths: %d %d %d", len(q.Get("deviceKey")), len(a.State), len(a.Verifier))
	}
	if strings.Contains(q.Encode(), a.Verifier) {
		t.Error("the verifier is in the link")
	}
	if a.Name != "priya-s-galaxy-s23" || a.PubKey != st.PublicKey {
		t.Errorf("attempt = %+v", a)
	}
	if !MultiesPendingSignIn(dir) {
		t.Error("no sign-in is pending after begin")
	}
	assertPrivate(t, attemptPath(dir))

	if _, err := MultiesBeginSignIn(dir, f.srv.URL, "http://multies.example", "x"); kind(err) != MultiesBadLink {
		t.Errorf("plain http multies err = %v", err)
	}
	if _, err := MultiesBeginSignIn(dir, "ftp://x", "https://multies.example", "x"); kind(err) != MultiesBadLink {
		t.Errorf("ftp control err = %v", err)
	}
}

func TestSignInCompletesAndSavesTheCredentialWhereAnInviteJoinWould(t *testing.T) {
	f := newFakeControl(t)
	dir := t.TempDir()
	q := signIn(t, f, dir)
	out, err := MultiesCompleteSignIn(dir, callback(q.Get("state"), "code-1-0123456789"))
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]string
	json.Unmarshal([]byte(out), &result)
	want := map[string]string{"server": f.srv.URL, "network": "net_abc", "name": "priya-s-galaxy-s23",
		"device_name": "Priya's Galaxy S23", "workspace_name": "Fintex", "owner_name": "Priya"}
	for key, value := range want {
		if result[key] != value {
			t.Errorf("result %s = %q, want %q", key, result[key], value)
		}
	}
	st, err := daemon.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.NodeID != "node-1" || st.NodeToken != "token-1" || st.Server != f.srv.URL || st.Network != "net_abc" ||
		st.NodeName != "priya-s-galaxy-s23" || st.AuthKey != "" || st.Enrollment != daemon.EnrollmentMulties {
		t.Fatalf("saved state = %+v", st)
	}
	if MultiesPendingSignIn(dir) {
		t.Error("the finished sign-in is still pending")
	}
	if _, err := os.Stat(attemptPath(dir)); !os.IsNotExist(err) {
		t.Error("the finished attempt file is still there")
	}
	sent := f.enrolled[0]
	if sent["platform"] != "android" || sent["name"] != "priya-s-galaxy-s23" || sent["device_name"] != "Priya's Galaxy S23" || sent["add_code"] != nil {
		t.Errorf("enrollment body = %v", sent)
	}

	// The same answer again changes nothing.
	if _, err := MultiesCompleteSignIn(dir, callback(q.Get("state"), "code-1-0123456789")); kind(err) != MultiesNoAttempt {
		t.Fatalf("replayed callback err = %v; want no-attempt", err)
	}
	if again, _ := daemon.LoadState(dir); again.NodeID != "node-1" || len(f.enrolled) != 1 {
		t.Fatalf("a replayed callback enrolled again: %+v, %d", again, len(f.enrolled))
	}
	// A phone on a network does not start another sign-in.
	if _, err := MultiesBeginSignIn(dir, f.srv.URL, "https://multies.example", "x"); kind(err) != MultiesAlreadyJoined {
		t.Fatalf("begin on a joined phone err = %v", err)
	}
}

// The person who allows the device may rename it on the Multies Allow page.
// Multies records that name, control puts it in every map and the other
// devices show it, so the name the app keeps for this phone is that one too,
// not the one the phone suggested.
func TestTheNameChosenOnTheAllowPageIsTheOneThePhoneKeeps(t *testing.T) {
	f := newFakeControl(t)
	f.selfName = "Priya's work phone"
	dir := t.TempDir()
	q := signIn(t, f, dir)
	out, err := MultiesCompleteSignIn(dir, callback(q.Get("state"), "code-1-0123456789"))
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]string
	json.Unmarshal([]byte(out), &result)
	if result["device_name"] != "Priya's work phone" {
		t.Fatalf("device_name = %q, want the name Multies recorded", result["device_name"])
	}
	// The network name the phone asked for does not change with it.
	if result["name"] != "priya-s-galaxy-s23" {
		t.Fatalf("name = %q", result["name"])
	}
}

func TestSignInSurvivesTheAppBeingEndedWhileTheBrowserIsOpen(t *testing.T) {
	f := newFakeControl(t)
	dir := t.TempDir()
	q := signIn(t, f, dir)
	// Nothing in memory is needed: only the files in the private folder.
	saved, err := os.ReadFile(attemptPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(attemptPath(dir))
	if MultiesPendingSignIn(dir) {
		t.Fatal("pending without its file")
	}
	if err := os.WriteFile(attemptPath(dir), saved, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := MultiesCompleteSignIn(dir, callback(q.Get("state"), "code-1-0123456789")); err != nil {
		t.Fatalf("resumed sign-in: %v", err)
	}
}

func TestAnswerForAnotherSignInIsRefusedAndTheWaitingOneStays(t *testing.T) {
	f := newFakeControl(t)
	dir := t.TempDir()
	q := signIn(t, f, dir)
	for _, state := range []string{"wrong-state", q.Get("state") + "x", strings.ToUpper(q.Get("state"))} {
		if _, err := MultiesCompleteSignIn(dir, callback(state, "code-1-0123456789")); kind(err) != MultiesWrongState {
			t.Fatalf("state %q err = %v", state, err)
		}
	}
	if len(f.enrolled) != 0 || !MultiesPendingSignIn(dir) {
		t.Fatal("a wrong state enrolled or cancelled the sign-in")
	}
	if _, err := MultiesCompleteSignIn(dir, callback(q.Get("state"), "code-1-0123456789")); err != nil {
		t.Fatalf("the right answer after a wrong one: %v", err)
	}
}

func TestDeclinedSignInLeavesNothing(t *testing.T) {
	f := newFakeControl(t)
	dir := t.TempDir()
	q := signIn(t, f, dir)
	_, err := MultiesCompleteSignIn(dir, "mnet://multies/callback?state="+q.Get("state")+"&error=access_denied")
	if kind(err) != MultiesDeclined {
		t.Fatalf("declined err = %v", err)
	}
	if MultiesPendingSignIn(dir) || len(f.enrolled) != 0 {
		t.Fatal("a declined sign-in is still pending or enrolled")
	}
	st, _ := daemon.LoadState(dir)
	if st.NodeID != "" {
		t.Fatal("a declined sign-in saved a credential")
	}
	// Begin again after a decline works.
	signIn(t, f, dir)
}

func TestGarbageCallbacksAreRefusedWithoutTouchingTheSignIn(t *testing.T) {
	f := newFakeControl(t)
	dir := t.TempDir()
	q := signIn(t, f, dir)
	s := q.Get("state")
	for _, link := range []string{
		"", "not a link", "https://multies.example/callback?state=" + s + "&workspaceId=ws_1&code=code-1",
		"mnet://invite?state=" + s, "mnet://multies/add?state=" + s + "&workspaceId=ws_1&code=code-1",
		"mnet://multies/callback/extra?state=" + s + "&workspaceId=ws_1&code=code-1",
		"mnet://evil@multies/callback?state=" + s + "&workspaceId=ws_1&code=code-1",
		"mnet://multies/callback?workspaceId=ws_1&code=code-1",
		"mnet://multies/callback?state=" + s + "&state=" + s + "&workspaceId=ws_1&code=code-1",
		"mnet://multies/callback?state=" + s + "&workspaceId=ws_1&code=code-1&code=code-2",
		"mnet://multies/callback?state=" + s + "&workspaceId=ws_1&code=%3Cscript%3E",
		"mnet://multies/callback?state=" + s + "&workspaceId=ws%201&code=code-1",
		"mnet://multies/callback?state=" + s + "&workspaceId=ws_1&code=" + strings.Repeat("a", 600),
		"mnet://multies/callback?state=" + s + "&workspaceId=ws_1&code=code-1#frag",
		"mnet://multies/callback?state=" + s + "&workspaceId=ws_1&code=code-1&x=" + strings.Repeat("y", 5000),
		"mnet://multies/callback?state=" + s + "&workspaceId=ws_1&code=%zz",
		"mnet://multies/callback?state=" + s + "&workspaceId=ws_1",
		callback(s, "code-1-0123456789") + "&error=access_denied",
		callback(s, "code-1-0123456789") + "&error=",
		callback(s, "code-1-0123456789") + "&other=value",
		"mnet://multies/callback?state=" + s + "&error=access_denied&workspaceId=ws_1",
		"mnet://multies/callback?state=" + s + "&error=access%20denied",
	} {
		_, err := MultiesCompleteSignIn(dir, link)
		if kind(err) != MultiesBadLink {
			t.Errorf("link %.80q err = %v; want bad-link", link, err)
		}
	}
	if len(f.enrolled) != 0 || !MultiesPendingSignIn(dir) {
		t.Fatal("garbage enrolled or ended the sign-in")
	}
	if a := savedAttempt(t, dir); a.Code != "" {
		t.Fatal("garbage was recorded as the answer")
	}
}

func TestMultiesUnreachableKeepsTheAnswerForTryAgain(t *testing.T) {
	f := newFakeControl(t)
	dir := t.TempDir()
	q := signIn(t, f, dir)
	f.enrollStatus, f.enrollReason = 503, "Multies cannot be reached"
	_, err := MultiesCompleteSignIn(dir, callback(q.Get("state"), "code-1-0123456789"))
	if kind(err) != MultiesDown {
		t.Fatalf("503 err = %v; want multies-unreachable", err)
	}
	if !MultiesPendingSignIn(dir) {
		t.Fatal("the answer was lost on a 503")
	}
	// The browser firing the same answer again is a replay, not a retry.
	if _, err := MultiesCompleteSignIn(dir, callback(q.Get("state"), "code-1-0123456789")); kind(err) != MultiesReplayed {
		t.Fatalf("second callback err = %v; want replayed", err)
	}
	f.enrollStatus = 0
	if _, err := MultiesRetrySignIn(dir); err != nil {
		t.Fatalf("try again: %v", err)
	}
	if st, _ := daemon.LoadState(dir); st.NodeID == "" {
		t.Fatal("try again saved no credential")
	}
	if _, err := MultiesRetrySignIn(dir); kind(err) != MultiesNoAttempt {
		t.Fatalf("try again after success err = %v", err)
	}
}

func TestRefusedEnrollmentKeepsOnlyTheServersSentence(t *testing.T) {
	f := newFakeControl(t)
	dir := t.TempDir()
	q := signIn(t, f, dir)
	f.enrollStatus, f.enrollReason = 403, "You no longer have access to this workspace."
	_, err := MultiesCompleteSignIn(dir, callback(q.Get("state"), "code-1-0123456789"))
	if kind(err) != MultiesRefused || err.Error() != "refused: You no longer have access to this workspace." {
		t.Fatalf("refused err = %v", err)
	}
	if MultiesPendingSignIn(dir) {
		t.Fatal("a refused answer is still pending")
	}
	// A sentence that repeats the code is not kept.
	q = signIn(t, f, dir)
	f.codes["code-2-0123456789"] = true
	f.enrollReason = "code code-2-0123456789 is bad"
	_, err = MultiesCompleteSignIn(dir, callback(q.Get("state"), "code-2-0123456789"))
	if err.Error() != "refused" {
		t.Fatalf("err repeating the code = %q", err)
	}
	// Unreachable control: no reply at all.
	q = signIn(t, f, dir)
	f.srv.Close()
	_, err = MultiesCompleteSignIn(dir, callback(q.Get("state"), "code-3-0123456789"))
	if kind(err) != MultiesUnreachable {
		t.Fatalf("closed control err = %v", err)
	}
}

func TestExpiredSignInCannotFinish(t *testing.T) {
	f := newFakeControl(t)
	dir := t.TempDir()
	q := signIn(t, f, dir)
	a := savedAttempt(t, dir)
	a.Created = time.Now().Add(-attemptLifetime - time.Minute).Unix()
	if err := saveAttempt(dir, a); err != nil {
		t.Fatal(err)
	}
	if MultiesPendingSignIn(dir) {
		t.Fatal("an expired sign-in is pending")
	}
	if _, err := MultiesCompleteSignIn(dir, callback(q.Get("state"), "code-1-0123456789")); kind(err) != MultiesExpired {
		t.Fatalf("expired err = %v", err)
	}
	if len(f.enrolled) != 0 {
		t.Fatal("an expired sign-in enrolled")
	}
}

func TestSignInForAKeyThePhoneNoLongerHoldsIsDropped(t *testing.T) {
	f := newFakeControl(t)
	dir := t.TempDir()
	q := signIn(t, f, dir)
	os.Remove(dir + "/state.json") // the identity was reset meanwhile
	if _, err := MultiesCompleteSignIn(dir, callback(q.Get("state"), "code-1-0123456789")); kind(err) != MultiesExpired {
		t.Fatalf("changed key err = %v", err)
	}
	if len(f.enrolled) != 0 {
		t.Fatal("enrolled a key that was not approved")
	}
}

func TestAddLinkEnrollsOnceWithItsCode(t *testing.T) {
	f := newFakeControl(t)
	for _, bad := range []string{"", "mnet://multies/add", "mnet://multies/add?c=short", "mnet://multies/add?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA67890&c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"mnet://multies/add?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA67890&x=1", "mnet://multies/callback?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "https://multies.example/mnet/add?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"mnet://multies/add?c=ADD%20CODE-12345", "mnet://multies/add?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA#f"} {
		if MultiesAddCode(bad) != "" {
			t.Errorf("add link %q was accepted", bad)
		}
		if _, err := MultiesAddDevice(t.TempDir(), f.srv.URL, bad, "Phone"); kind(err) != MultiesBadLink {
			t.Errorf("add %q err = %v", bad, err)
		}
	}
	if len(f.enrolled) != 0 {
		t.Fatal("a bad add link reached the server")
	}
	link := "mnet://multies/add?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	if MultiesAddCode(link) != "ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatal("a good add link was refused")
	}
	dir := t.TempDir()
	f.mapFails = 1 // the first map read fails once and is tried again
	out, err := MultiesAddDevice(dir, f.srv.URL, link, "Sam's Pixel")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"network":"net_abc"`) || !strings.Contains(out, `"workspace_name":"Fintex"`) {
		t.Fatalf("add result = %s", out)
	}
	sent := f.enrolled[0]
	if sent["add_code"] != "ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" || sent["handoff"] != nil || sent["device_name"] != "Sam's Pixel" || sent["name"] != "sam-s-pixel" {
		t.Fatalf("add body = %v", sent)
	}
	st, _ := daemon.LoadState(dir)
	if st.Enrollment != daemon.EnrollmentMulties || st.Network != "net_abc" {
		t.Fatalf("saved state = %+v", st)
	}
	// The same code on another phone is refused by the server.
	_, err = MultiesAddDevice(t.TempDir(), f.srv.URL, link, "Other")
	if kind(err) != MultiesRefused || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("reused code err = %v", err)
	}
	if strings.Contains(err.Error(), "ADDCODE") {
		t.Fatal("the code is in the error")
	}
	// And a phone already on a network does not use one.
	f.addCodes["ADDCODE-BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA"] = true
	if _, err = MultiesAddDevice(dir, f.srv.URL, "mnet://multies/add?c=ADDCODE-BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA", "x"); kind(err) != MultiesAlreadyJoined {
		t.Fatalf("add on a joined phone err = %v", err)
	}
}

func TestProofIsHMACOfTheNonceUnderTheSharedKey(t *testing.T) {
	devicePriv := make([]byte, 32)
	serverPriv := make([]byte, 32)
	nonce := make([]byte, 32)
	rand.Read(devicePriv)
	rand.Read(serverPriv)
	rand.Read(nonce)
	devicePub, _ := curve25519.X25519(devicePriv, curve25519.Basepoint)
	serverPub, _ := curve25519.X25519(serverPriv, curve25519.Basepoint)
	got, err := proof(base64.StdEncoding.EncodeToString(devicePriv), b64url(serverPub), b64url(nonce))
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := curve25519.X25519(serverPriv, devicePub)
	mac := hmac.New(sha256.New, shared)
	mac.Write(nonce)
	if got != b64url(mac.Sum(nil)) {
		t.Fatal("the proof is not what the server computes")
	}
	// Padded base64url is read too; short values are refused.
	if padded, err := proof(base64.StdEncoding.EncodeToString(devicePriv), base64.URLEncoding.EncodeToString(serverPub), base64.URLEncoding.EncodeToString(nonce)); err != nil || padded != got {
		t.Fatalf("padded inputs: %q, %v", padded, err)
	}
	if _, err := proof(base64.StdEncoding.EncodeToString(devicePriv), b64url(serverPub[:16]), b64url(nonce)); err == nil {
		t.Fatal("a short server key was accepted")
	}
}

func TestDeviceNamesAreCleanedForMultiesAndTheNetwork(t *testing.T) {
	for raw, want := range map[string][2]string{
		"Priya's Galaxy S23":     {"Priya's Galaxy S23", "priya-s-galaxy-s23"},
		"  \t\n ":                {"Android phone", "android-phone"},
		strings.Repeat("Ab", 30): {strings.Repeat("Ab", 20), strings.Repeat("ab", 16)},
		"Phone\u0000‮ name":      {"Phone name", "phone-name"},
		"Ünïcode Phone":          {"Ünïcode Phone", "n-code-phone"},
	} {
		if got := cleanDeviceName(raw); got != want[0] {
			t.Errorf("cleanDeviceName(%q) = %q, want %q", raw, got, want[0])
		}
		if got := nodeName(cleanDeviceName(raw)); got != want[1] {
			t.Errorf("nodeName(%q) = %q, want %q", raw, got, want[1])
		}
	}
	if got := workspaceNetwork("WS_Abc.1"); got != "ws-ws-abc-1" {
		t.Errorf("workspaceNetwork = %q", got)
	}
}

func TestRemovedMultiesDeviceHasItsOwnFailureCode(t *testing.T) {
	if got := failureCode(fmt.Errorf("join: %w", daemon.ErrRemoved), false); got != FailureDeviceRemoved {
		t.Fatalf("failure code = %q, want %q", got, FailureDeviceRemoved)
	}
}

func TestNoSecretReachesAnErrorText(t *testing.T) {
	f := newFakeControl(t)
	dir := t.TempDir()
	q := signIn(t, f, dir)
	a := savedAttempt(t, dir)
	for _, status := range []int{400, 403, 409, 429, 500, 503} {
		q = signIn(t, f, dir)
		a = savedAttempt(t, dir)
		f.enrollStatus, f.enrollReason = status, "refused "+a.Verifier+" "+q.Get("state")
		f.codes["c-0123456789-"+fmt.Sprint(status)] = true
		_, err := MultiesCompleteSignIn(dir, callback(q.Get("state"), "c-0123456789-"+fmt.Sprint(status)))
		if err == nil {
			t.Fatalf("status %d enrolled", status)
		}
		for _, secret := range []string{a.Verifier, a.State, "c-0123456789-" + fmt.Sprint(status), f.lastProof} {
			if secret != "" && strings.Contains(err.Error(), secret) {
				t.Fatalf("status %d error %q carries a secret", status, err)
			}
		}
	}
}

// assertPrivate checks the attempt file is readable by its owner only, where
// the platform has Unix permissions (Android does).
func assertPrivate(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("%s has mode %v; want owner only", path, info.Mode().Perm())
	}
}

// Contract L.6: the fixed vector both sides check themselves against.
func TestProofMatchesTheContractTestVector(t *testing.T) {
	const (
		devicePrivate = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA="
		devicePublic  = "B6N8vBQgk8i3VdwbEOhstCY3StFqqFPtC9/AsrhtHHw="
		wantDeviceKey = "qqj_9wO1CyKX9PbhNQj3JCDZb9Aeu4TLB0RJyq72QEE"
		serverKey     = "WGmv9FBUlzLLqu1eXfmzCm2jHLDldCutWtShp2jxpns"
		nonce         = "QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVpbXF1eX2A"
		wantProof     = "JD-Hr-klV13gQDno_qqoTHEEsVYtZPkATDAS4Kv5j4U"
	)
	priv, _ := base64.StdEncoding.DecodeString(devicePrivate)
	pub, err := curve25519.X25519(priv, curve25519.Basepoint)
	if err != nil || base64.StdEncoding.EncodeToString(pub) != devicePublic {
		t.Fatalf("device public key = %s, %v", base64.StdEncoding.EncodeToString(pub), err)
	}
	if got, _ := deviceKey(devicePublic); got != wantDeviceKey {
		t.Fatalf("deviceKey = %s, want %s", got, wantDeviceKey)
	}
	if got, err := proof(devicePrivate, serverKey, nonce); err != nil || got != wantProof {
		t.Fatalf("proof = %s, %v; want %s", got, err, wantProof)
	}
}

// A sleeping control server answers 503 while it starts. The first call of
// an enrollment waits for it, once, before asking for a challenge.
func TestTheFirstCallWaitsOnceForASleepingServer(t *testing.T) {
	f := newFakeControl(t)
	f.asleep = 1
	if got, err := MultiesConfig(f.srv.URL); err != nil || !strings.Contains(got, `"enabled":true`) {
		t.Fatalf("config after waking = %s, %v", got, err)
	}
	if f.configCalls != 2 {
		t.Fatalf("config calls = %d, want 2", f.configCalls)
	}
	f.asleep, f.configCalls = 2, 0
	if _, err := MultiesConfig(f.srv.URL); kind(err) != MultiesDown || f.configCalls != 2 {
		t.Fatalf("still asleep after one retry: %v, %d calls", err, f.configCalls)
	}
	// An enrollment starts with the same call, then the challenge.
	dir := t.TempDir()
	q := signIn(t, f, dir)
	f.asleep, f.configCalls = 1, 0
	if _, err := MultiesCompleteSignIn(dir, callback(q.Get("state"), "code-1-0123456789")); err != nil {
		t.Fatalf("enroll after waking: %v", err)
	}
	if f.configCalls != 2 {
		t.Fatalf("enrollment did not wake the server first: %d config calls", f.configCalls)
	}
	// Sign-in switched off meanwhile: the enrollment stops before the challenge.
	f.enabled = false
	if _, err := MultiesAddDevice(t.TempDir(), f.srv.URL, "mnet://multies/add?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "x"); kind(err) != MultiesOff {
		t.Fatalf("enroll with sign-in off err = %v", err)
	}
}

// Codes and states shorter than the server takes are refused here first.
func TestNonCanonicalAddCodesAreRefusedBeforeTheServer(t *testing.T) {
	for _, code := range []string{"ADDCODE-1234567890", "ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAB", ".DDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="} {
		if MultiesAddCode("mnet://multies/add?c="+code) != "" {
			t.Error("accepted a non-canonical add code")
		}
	}
}

func TestShortCodesAreRefusedBeforeTheServer(t *testing.T) {
	f := newFakeControl(t)
	dir := t.TempDir()
	q := signIn(t, f, dir)
	if _, err := MultiesCompleteSignIn(dir, callback(q.Get("state"), "short-code")); kind(err) != MultiesBadLink {
		t.Fatalf("short code err = %v", err)
	}
	if MultiesAddCode("mnet://multies/add?c=ADDCODE-12345") != "" {
		t.Fatal("a 13 character add code was accepted")
	}
}

// The add code is spent once the server answers. A map that cannot be read
// afterwards must not lose the credential it paid for.
func TestAnIssuedCredentialIsKeptWhenTheFirstMapFails(t *testing.T) {
	f := newFakeControl(t)
	f.mapFails = 10
	dir := t.TempDir()
	out, err := MultiesAddDevice(dir, f.srv.URL, "mnet://multies/add?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "Phone")
	if err != nil {
		t.Fatalf("add with no map: %v", err)
	}
	st, _ := daemon.LoadState(dir)
	if st.NodeID != "node-1" || st.Network == "" || !strings.Contains(out, `"network":"`+st.Network+`"`) {
		t.Fatalf("saved state = %+v, result %s", st, out)
	}
}

func TestAPausedMultiesStartHasItsOwnFailureCode(t *testing.T) {
	if got := failureCode(fmt.Errorf("first map: %w: %w", daemon.ErrPaused, controlclient.ErrForbidden), false); got != FailurePaused {
		t.Fatalf("failure code = %q, want %q", got, FailurePaused)
	}
}
