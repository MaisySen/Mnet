package control_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/netmap"
)

func ssoRequest(t *testing.T, method, url, body string, headers map[string]string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func putSSO(t *testing.T, base string, auth map[string]string, network string, domains, subjects []string) (int, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"network_id": network, "allowed_email_domains": domains, "allowed_subjects": subjects})
	return ssoRequest(t, http.MethodPut, base+"/admin/api/networks/sso", string(body), auth)
}

// ssoAttempts is a server with sign-in switched on. Each attempt makes a
// network, gives it a rule when one is passed, and walks one device through
// the sign-in. One address may start only a few sign-ins, so a test makes
// fewer than ten.
func ssoAttempts(t *testing.T, fake *fakeOIDC) (base string, store *control.Store, attempt func(network string, domains, subjects []string) (netmap.JoinResponse, int, string)) {
	t.Helper()
	ts, pw, store := testEnvOIDCStore(t, fake)
	base = ts.URL
	auth := map[string]string{"Cookie": adminLogin(t, base, pw).String()}
	seed := byte(0x30)
	return base, store, func(network string, domains, subjects []string) (netmap.JoinResponse, int, string) {
		t.Helper()
		if code, body := post(t, base+"/admin/api/networks", map[string]string{"name": network}, auth); code != 200 {
			t.Fatalf("create %s: %d %s", network, code, body)
		}
		if domains != nil || subjects != nil {
			if code, body := putSSO(t, base, auth, network, domains, subjects); code != 200 {
				t.Fatalf("rule for %s: %d %s", network, code, body)
			}
		}
		seed++
		code, body := post(t, base+"/api/join", netmap.JoinRequest{Network: network, Name: "laptop", PubKey: fakePubKey(seed)}, nil)
		var joined netmap.JoinResponse
		json.Unmarshal(body, &joined)
		if code != 200 || joined.Approved || joined.ApprovalURL == "" {
			t.Fatalf("join %s: %d %s", network, code, body)
		}
		status, page := followLogin(t, joined.ApprovalURL)
		return joined, status, page
	}
}

func refusalsRecorded(t *testing.T, store *control.Store) int {
	t.Helper()
	raw, err := os.ReadFile(store.Path() + ".audit.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(raw), `"event":"sso_network_refused"`)
}

// The server's sign-in rule admits a person to every network. A network's
// own rule can only narrow that: the person must pass both. A network
// without a rule behaves as before.
func TestNetworkSignInRuleNarrowsDeviceApproval(t *testing.T) {
	fake := newFakeOIDC(t, false)
	fake.emailVerified = true
	base, store, attempt := ssoAttempts(t, fake)
	for _, c := range []struct {
		network           string
		domains, subjects []string
		admitted          bool
	}{
		{"open", nil, nil, true},
		{"cleared", []string{}, []string{}, true},
		{"staff", []string{"fintex.au"}, []string{}, true},
		{"named", []string{}, []string{"user-1"}, true},
		{"either", []string{"elsewhere.test"}, []string{"user-1"}, true},
		{"other-domain", []string{"elsewhere.test"}, []string{}, false},
		{"parent-domain", []string{"au"}, []string{}, false},
		{"other-person", []string{}, []string{"user-2"}, false},
		{"neither", []string{"elsewhere.test"}, []string{"user-2"}, false},
	} {
		joined, status, page := attempt(c.network, c.domains, c.subjects)
		headers := map[string]string{"X-Node-ID": joined.NodeID, "X-Node-Token": joined.NodeToken}
		mapCode, _ := getMap(t, base, joined, headers)
		_, recorded := store.NodeApprovalIdentity(joined.NodeID)
		if c.admitted {
			if status != 200 || !strings.Contains(page, "Device approved") || mapCode != 200 || !recorded {
				t.Errorf("%s: an allowed person was refused: %d map=%d recorded=%v", c.network, status, mapCode, recorded)
			}
			continue
		}
		if status != 403 || mapCode != 403 || recorded {
			t.Errorf("%s: a person outside the network's rule approved a device: %d map=%d recorded=%v", c.network, status, mapCode, recorded)
		}
		if !strings.Contains(page, "This account is not allowed on the network "+c.network) || !strings.Contains(page, "<html") {
			t.Errorf("%s: the refusal is not a page that says why: %s", c.network, page)
		}
		// The page tells the person about the network, not about the rule.
		for _, private := range []string{"elsewhere.test", "user-2", "user-1", `{"error"`} {
			if strings.Contains(page, private) {
				t.Errorf("%s: the refusal page holds %q", c.network, private)
			}
		}
	}
	// The refusals are in the audit log.
	if n := refusalsRecorded(t, store); n != 4 {
		t.Errorf("%d network sign-in refusals recorded, want 4", n)
	}
}

func TestNetworkSignInRuleNeedsAVerifiedEmailAndTheServersConsent(t *testing.T) {
	fake := newFakeOIDC(t, false)
	base, store, attempt := ssoAttempts(t, fake)
	// An unverified address never satisfies a domain rule.
	joined, status, _ := attempt("unverified", []string{"fintex.au"}, []string{})
	if code, _ := getMap(t, base, joined, map[string]string{"X-Node-ID": joined.NodeID, "X-Node-Token": joined.NodeToken}); status != 403 || code != 403 {
		t.Errorf("an unverified email passed a domain rule: %d map=%d", status, code)
	}
	// The same address, verified, and with any letter case in the rule.
	fake.emailVerified = true
	if _, status, _ := attempt("verified", []string{"FINTEX.AU"}, []string{}); status != 200 {
		t.Errorf("a verified email at the listed domain was refused: %d", status)
	}
	// It only narrows. Someone the server's own rule refuses stays refused
	// even when a network lists them.
	fake.denyIdentity = true
	joined, status, page := attempt("lists-outsider", []string{}, []string{"unlisted-user"})
	if code, _ := getMap(t, base, joined, map[string]string{"X-Node-ID": joined.NodeID, "X-Node-Token": joined.NodeToken}); status != 403 || code != 403 || strings.Contains(page, "Device approved") {
		t.Errorf("a network rule admitted someone the server refuses: %d map=%d", status, code)
	}
	if n := refusalsRecorded(t, store); n != 1 {
		t.Errorf("%d network sign-in refusals recorded, want 1", n)
	}
}

// Signing in to the account page is a different question from adding a
// device, and a network's device rule does not answer it.
func TestNetworkSignInRuleLeavesAccountLoginAlone(t *testing.T) {
	fake := newFakeOIDC(t, false)
	ts, pw, store := testEnvOIDCStore(t, fake)
	auth := map[string]string{"Cookie": adminLogin(t, ts.URL, pw).String()}
	_, body := post(t, ts.URL+"/admin/api/networks", map[string]string{"name": "account"}, auth)
	var network netmap.Network
	json.Unmarshal(body, &network)
	if err := store.SetNetworkMember(network.ID, fake.srv.URL, "user-1", true); err != nil {
		t.Fatal(err)
	}
	if code, body := putSSO(t, ts.URL, auth, network.ID, []string{"elsewhere.test"}, []string{"user-2"}); code != 200 {
		t.Fatalf("rule: %d %s", code, body)
	}
	browser := accountBrowser(t)
	callback := accountCallbackURL(t, browser, accountStart(t, browser, ts.URL, network.ID))
	if code, page := accountGet(t, browser, callback); code != 303 {
		t.Fatalf("account sign-in was refused by the device rule: %d %s", code, page)
	}
}

func TestNetworkSSORequestsAreChecked(t *testing.T) {
	fake := newFakeOIDC(t, false)
	ts, pw, store := testEnvOIDCStore(t, fake)
	base := ts.URL
	auth := map[string]string{"Cookie": adminLogin(t, base, pw).String()}
	_, created := post(t, base+"/admin/api/networks", map[string]string{"name": "home"}, auth)
	var network netmap.Network
	json.Unmarshal(created, &network)
	url := base + "/admin/api/networks/sso"
	read := func(id string) (int, map[string]any) {
		t.Helper()
		code, body := ssoRequest(t, http.MethodGet, url+"?network_id="+id, "", auth)
		var out map[string]any
		json.Unmarshal([]byte(body), &out)
		return code, out
	}
	if code, got := read(network.ID); code != 200 || !reflect.DeepEqual(got, map[string]any{"network_id": network.ID, "allowed_email_domains": []any{}, "allowed_subjects": []any{}}) {
		t.Fatalf("a network without a rule reads as %d %v", code, got)
	}
	if code, _ := read("net-missing"); code != 404 {
		t.Fatalf("unknown network: %d", code)
	}
	good := `{"network_id":"` + network.ID + `","allowed_email_domains":["Example.Test"],"allowed_subjects":["user-9"]}`
	if code, _ := ssoRequest(t, http.MethodGet, url+"?network_id="+network.ID, "", nil); code != 401 {
		t.Fatalf("read without a session: %d", code)
	}
	if code, _ := ssoRequest(t, http.MethodPut, url, good, nil); code != 401 {
		t.Fatalf("save without a session: %d", code)
	}
	for _, method := range []string{http.MethodPost, http.MethodDelete, http.MethodPatch} {
		if code, _ := ssoRequest(t, method, url, good, auth); code != 405 {
			t.Errorf("%s: %d", method, code)
		}
	}
	req, _ := http.NewRequest(http.MethodPut, url, strings.NewReader(good))
	req.Header.Set("Cookie", auth["Cookie"])
	req.Header.Set("Content-Type", "text/plain")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 415 {
		t.Fatalf("save that is not JSON: %v %v", resp, err)
	}
	id := `"network_id":"` + network.ID + `"`
	for name, body := range map[string]string{
		"domains missing":     `{` + id + `,"allowed_subjects":[]}`,
		"subjects missing":    `{` + id + `,"allowed_email_domains":[]}`,
		"network missing":     `{"allowed_email_domains":[],"allowed_subjects":[]}`,
		"domains null":        `{` + id + `,"allowed_email_domains":null,"allowed_subjects":[]}`,
		"domains not a list":  `{` + id + `,"allowed_email_domains":"example.test","allowed_subjects":[]}`,
		"subject not text":    `{` + id + `,"allowed_email_domains":[],"allowed_subjects":[7]}`,
		"unknown key":         `{` + id + `,"allowed_email_domains":[],"allowed_subjects":[],"issuer":"x"}`,
		"repeated key":        `{` + id + `,"allowed_email_domains":["a.test"],"allowed_email_domains":[],"allowed_subjects":[]}`,
		"trailing data":       good + good,
		"not an object":       `[` + good + `]`,
		"empty":               ``,
		"bad domain":          `{` + id + `,"allowed_email_domains":["*.example.test"],"allowed_subjects":[]}`,
		"empty subject":       `{` + id + `,"allowed_email_domains":[],"allowed_subjects":[""]}`,
		"too many domains":    `{` + id + `,"allowed_email_domains":["` + strings.Repeat(`x.test","`, 64) + `y.test"],"allowed_subjects":[]}`,
		"larger than allowed": `{` + id + `,"allowed_email_domains":[],"allowed_subjects":["` + strings.Repeat("s", 70000) + `"]}`,
	} {
		code, answer := ssoRequest(t, http.MethodPut, url, body, auth)
		if name == "empty" && code == 415 {
			continue // a save with no body has no JSON content type either
		}
		if code != 400 {
			t.Errorf("%s: %d %s", name, code, answer)
		}
		var reason netmap.APIError
		if json.Unmarshal([]byte(answer), &reason) != nil || reason.Error == "" {
			t.Errorf("%s: no readable reason: %s", name, answer)
		}
	}
	if code, got := read(network.ID); code != 200 || len(got["allowed_email_domains"].([]any))+len(got["allowed_subjects"].([]any)) != 0 {
		t.Fatalf("a refused save stored something: %v", got)
	}
	if code, answer := putSSO(t, base, auth, "net-missing", []string{}, []string{}); code != 404 {
		t.Fatalf("rule for an unknown network: %d %s", code, answer)
	}
	if code, answer := ssoRequest(t, http.MethodPut, url, good, auth); code != 200 {
		t.Fatalf("well-formed save: %d %s", code, answer)
	}
	if code, got := read(network.ID); code != 200 || !reflect.DeepEqual(got, map[string]any{"network_id": network.ID, "allowed_email_domains": []any{"example.test"}, "allowed_subjects": []any{"user-9"}}) {
		t.Fatalf("saved rule reads as %d %v", code, got)
	}
	// The network may be named in a read, as for the access rules.
	if code, got := read("home"); code != 200 || got["network_id"] != network.ID {
		t.Fatalf("read by name: %d %v", code, got)
	}
	raw, err := os.ReadFile(store.Path() + ".audit.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var saved []map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		var event map[string]any
		if json.Unmarshal(line, &event) == nil && event["event"] == "network_sso_set" {
			saved = append(saved, event)
		}
	}
	if len(saved) != 1 || saved[0]["ok"] != true || saved[0]["actor"] != "admin" || saved[0]["detail"] != network.ID+" domains=1 subjects=1" {
		t.Fatalf("the save is not in the audit log once: %v", saved)
	}
}

// The dashboard shows the editor only where signing in is switched on, so
// the state it reads says whether it is.
func TestAdminStateSaysWhetherSignInIsOn(t *testing.T) {
	state := func(base, pw string) map[string]any {
		t.Helper()
		code, body := ssoRequest(t, http.MethodGet, base+"/admin/api/state", "", map[string]string{"Cookie": adminLogin(t, base, pw).String()})
		var out map[string]any
		if json.Unmarshal([]byte(body), &out) != nil || code != 200 {
			t.Fatalf("state: %d %s", code, body)
		}
		return out
	}
	plain, pw := testEnv(t)
	if got, ok := state(plain.URL, pw)["sso_enabled"]; !ok || got != false {
		t.Fatalf("a server without sign-in reports sso_enabled=%v", got)
	}
	with, pw := testEnvOIDC(t, newFakeOIDC(t, false))
	if got := state(with.URL, pw)["sso_enabled"]; got != true {
		t.Fatalf("a server with sign-in reports sso_enabled=%v", got)
	}
	var _ = control.SignInRule{}
}
