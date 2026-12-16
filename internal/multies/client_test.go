package multies

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const fixtureSecret = "fixture-service-secret-0123456789"

// fakeService answers one route with a fixed status and body and records
// what it was sent. The record is handed over through a channel so the
// race detector sees the hand-off.
func fakeService(t *testing.T, status int, body string) (*Client, func() (*http.Request, []byte)) {
	t.Helper()
	type call struct {
		req  *http.Request
		body []byte
	}
	calls := make(chan call, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		calls <- call{r.Clone(context.Background()), raw}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, fixtureSecret)
	if err != nil {
		t.Fatal(err)
	}
	last := func() (*http.Request, []byte) {
		select {
		case got := <-calls:
			return got.req, got.body
		default:
			t.Fatal("Multies was not called")
			return nil, nil
		}
	}
	return c, last
}

func TestNewClientAcceptsOnlyAnHTTPSOriginAndAGoodSecret(t *testing.T) {
	for _, base := range []string{"https://multies.example", "https://multies.example/", "http://127.0.0.1:8787", "http://localhost:8787", "http://[::1]:8787"} {
		if _, err := NewClient(base, fixtureSecret); err != nil {
			t.Errorf("%s refused: %v", base, err)
		}
	}
	for _, base := range []string{"", "multies.example", "http://multies.example", "https://multies.example/api", "https://user@multies.example", "https://multies.example?x=1", "ftp://multies.example"} {
		if _, err := NewClient(base, fixtureSecret); err == nil {
			t.Errorf("%q accepted", base)
		}
	}
	for _, secret := range []string{"", "short", "has a space in it 0123456789", strings.Repeat("a", 1025), "tab\tinside-0123456789"} {
		_, err := NewClient("https://multies.example", secret)
		if err == nil {
			t.Errorf("secret %q accepted", secret)
		} else if secret != "" && strings.Contains(err.Error(), secret) {
			t.Errorf("error repeats the secret: %v", err)
		}
	}
	c, _ := NewClient("https://multies.example", fixtureSecret)
	for _, shown := range []string{c.String(), c.GoString()} {
		if strings.Contains(shown, fixtureSecret) {
			t.Fatal("client formatting shows the secret")
		}
	}
}

func TestExchangeSendsTheContractBodyWithTheSecretOnly(t *testing.T) {
	req := handoffRequest()
	answer, _ := json.Marshal(answerFor(req))
	c, last := fakeService(t, 200, string(answer))
	enr, err := c.Enroll(context.Background(), req)
	if err != nil || enr.EnrollmentID != "enr_fixture" || enr.UserName != "Fixture Person" {
		t.Fatalf("exchange %+v / %v", enr, err)
	}
	got, sent := last()
	if got.URL.Path != "/api/mnet/service/exchange" || got.Method != http.MethodPost {
		t.Fatalf("called %s %s", got.Method, got.URL.Path)
	}
	if got.Header.Get("Authorization") != "Bearer "+fixtureSecret || got.Header.Get("Cookie") != "" || got.Header.Get("Origin") != "" {
		t.Fatalf("headers %v", got.Header)
	}
	var body map[string]string
	if err := json.Unmarshal(sent, &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"code": req.Handoff.Code, "verifier": req.Handoff.Verifier, "workspaceId": "ws_fixture", "deviceKey": req.DeviceKey, "platform": "android", "redirectUri": AndroidRedirect, "state": req.Handoff.State, "challenge": req.Handoff.Challenge}
	if len(body) != len(want) {
		t.Fatalf("body keys %v", body)
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("%s = %q, want %q", k, body[k], v)
		}
	}
}

func TestRedeemSendsTheContractBody(t *testing.T) {
	req := handoffRequest()
	req.Handoff, req.AddCode = nil, "fixture-add-code-0123456789"
	answer, _ := json.Marshal(answerFor(req))
	c, last := fakeService(t, 200, string(answer))
	if _, err := c.Enroll(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	got, sent := last()
	var body map[string]string
	json.Unmarshal(sent, &body)
	if got.URL.Path != "/api/mnet/service/redeem" || len(body) != 4 || body["code"] != req.AddCode || body["deviceKey"] != req.DeviceKey || body["deviceName"] != "Fixture Phone" || body["platform"] != "android" {
		t.Fatalf("redeem %s %v", got.URL.Path, body)
	}
}

func TestServiceStatusesAreClassifiedNeverLeakingTheBody(t *testing.T) {
	for status, unreachable := range map[int]bool{
		429: true, 500: true, 502: true, 503: true, 401: true, 404: true, 408: true, 302: true,
		400: false, 403: false, 409: false, 410: false, 422: false,
	} {
		c, _ := fakeService(t, status, `{"error":"private upstream detail"}`)
		_, err := c.Enroll(context.Background(), handoffRequest())
		if errors.Is(err, ErrUnavailable) != unreachable {
			t.Errorf("HTTP %d: unreachable=%v, want %v (%v)", status, errors.Is(err, ErrUnavailable), unreachable, err)
		}
		if err == nil || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), fixtureSecret) {
			t.Errorf("HTTP %d: error %v", status, err)
		}
	}
}

// Multies' 403 for a workspace that does not have Mnet turned on is the one
// refusal with its own meaning. Only its error code is read; the rest of the
// body never reaches the error.
func TestWorkspaceOffIsItsOwnRefusal(t *testing.T) {
	off := `{"error":{"code":"mnet_workspace_off","message":"private upstream detail"}}`
	for _, tc := range []struct {
		status int
		body   string
		off    bool
	}{
		{403, off, true},
		{403, `{"error":{"code":"forbidden","message":"private upstream detail"}}`, false},
		{403, `{"error":"private upstream detail"}`, false},
		{403, `not json, private upstream detail`, false},
		{410, off, false},
		{503, off, false},
	} {
		c, _ := fakeService(t, tc.status, tc.body)
		_, err := c.Enroll(context.Background(), handoffRequest())
		if errors.Is(err, ErrWorkspaceOff) != tc.off {
			t.Errorf("HTTP %d %s: workspace off %v, want %v (%v)", tc.status, tc.body, errors.Is(err, ErrWorkspaceOff), tc.off, err)
		}
		if err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("HTTP %d: error %v", tc.status, err)
		}
	}
}

func TestBrokenAnswersAreUnreachableNotDecisions(t *testing.T) {
	valid, _ := json.Marshal(answerFor(handoffRequest()))
	for name, body := range map[string]string{
		"not json":                        "<html>",
		"duplicate key":                   strings.Replace(string(valid), `"role"`, `"userId":"user_other","role"`, 1),
		"other case":                      strings.Replace(string(valid), `"userId"`, `"UserID"`, 1),
		"case alias added":                strings.Replace(string(valid), `"role"`, `"UserID":"user_other","role"`, 1),
		"wrong type":                      strings.Replace(string(valid), `"role":"member"`, `"role":7`, 1),
		"missing id":                      strings.Replace(string(valid), `"enrollmentId":"enr_fixture",`, ``, 1),
		"missing role":                    strings.Replace(string(valid), `,"role":"member"`, ``, 1),
		"duplicate inside an added field": strings.Replace(string(valid), `"role"`, `"extra":{"a":1,"a":2},"role"`, 1),
		"broken added field":              strings.Replace(string(valid), `"role"`, `"extra":[1,,2],"role"`, 1),
		"trailing":                        string(valid) + "{}",
		"too large":                       `{"enrollmentId":"` + strings.Repeat("a", maxEnrollBody) + `"}`,
	} {
		if body == string(valid) {
			t.Fatalf("%s: fixture did not change the answer", name)
		}
		c, _ := fakeService(t, 200, body)
		if _, err := c.Enroll(context.Background(), handoffRequest()); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Multies may add a field to an answer before Mnet knows it. That must not
// turn every answer into "unreachable", which would pause every device after
// 15 minutes. An added field is ignored, at any depth and of any type.
func TestAnswersIgnoreFieldsMultiesAdds(t *testing.T) {
	valid, _ := json.Marshal(answerFor(handoffRequest()))
	for name, body := range map[string]string{
		"number":       strings.Replace(string(valid), `"role"`, `"extra":1,"role"`, 1),
		"nested":       strings.Replace(string(valid), `"role"`, `"extra":{"list":[{"a":[1,2,{"b":null}]}],"flag":true},"role"`, 1),
		"string first": `{"note":"added later",` + string(valid)[1:],
		"null":         strings.Replace(string(valid), `"role"`, `"extra":null,"role"`, 1),
	} {
		c, _ := fakeService(t, 200, body)
		enr, err := c.Enroll(context.Background(), handoffRequest())
		if err != nil || enr.EnrollmentID != "enr_fixture" || enr.UserID != "user_fixture" || enr.Role != "member" {
			t.Errorf("%s: %+v / %v", name, enr, err)
		}
	}
	c, _ := fakeService(t, 200, `{"results":[{"id":"enr_a","allowed":true,"userId":"user_a","userName":"A","workspaceId":"ws_fixture","role":"member","since":1700000000000},{"id":"enr_b","allowed":false,"reason":{"code":"removed"}}],"checkedAt":"now"}`)
	got, err := c.Check(context.Background(), []string{"enr_a", "enr_b"})
	if err != nil || !got["enr_a"].Allowed || got["enr_a"].UserID != "user_a" || got["enr_b"].Allowed {
		t.Fatalf("check with added fields: %+v / %v", got, err)
	}
	c, _ = fakeService(t, 200, `{"removed":1,"audit":"enr_a"}`)
	if n, err := c.Left(context.Background(), []string{"enr_a"}); err != nil || n != 1 {
		t.Fatalf("left with an added field: %d / %v", n, err)
	}
	// Still refused in a check: a result without its id or allowed value.
	for name, body := range map[string]string{
		"id missing":    `{"results":[{"allowed":false},{"id":"enr_b","allowed":false}]}`,
		"wrong type":    `{"results":[{"id":"enr_a","allowed":"false"},{"id":"enr_b","allowed":false}]}`,
		"duplicate key": `{"results":[{"id":"enr_a","allowed":true,"allowed":false},{"id":"enr_b","allowed":false}]}`,
		"no results":    `{"other":[]}`,
	} {
		c, _ := fakeService(t, 200, body)
		if _, err := c.Check(context.Background(), []string{"enr_a", "enr_b"}); !errors.Is(err, ErrUnavailable) {
			t.Errorf("check %s: %v", name, err)
		}
	}
	c, _ = fakeService(t, 200, `{"count":1}`)
	if _, err := c.Left(context.Background(), []string{"enr_a"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("left without removed: %v", err)
	}
}

func TestDecodeAnswerSkipsAdditionsAndKeepsTheRules(t *testing.T) {
	type inner struct {
		A string `json:"a" mnet:"required"`
	}
	type body struct {
		Name  string   `json:"name" mnet:"required"`
		Inner *inner   `json:"inner"`
		Count int      `json:"count"`
		List  []string `json:"list"`
	}
	var b body
	if err := DecodeAnswer([]byte(`{"name":"x","new":{"deep":[1,{"k":"v"}]},"inner":{"a":"y","more":2},"count":2,"list":["p"],"tail":"t"}`), &b); err != nil || b.Name != "x" || b.Inner.A != "y" || b.Count != 2 || len(b.List) != 1 {
		t.Fatalf("answer with additions: %+v / %v", b, err)
	}
	// A key that differs from a known one only in letter case is not an
	// addition: encoding/json would fold it into the known field.
	b = body{}
	if err := DecodeAnswer([]byte(`{"name":"x","NAME":"y"}`), &b); err == nil {
		t.Fatalf("case alias accepted: %+v", b)
	}
	for _, raw := range []string{
		`{"inner":{"a":"y"}}`,              // required name missing
		`{"name":"x","inner":{}}`,          // required a missing inside
		`{"name":"x","name":"y"}`,          // duplicate known key
		`{"name":"x","new":1,"new":2}`,     // duplicate added key
		`{"name":"x","new":{"k":1,"k":2}}`, // duplicate inside an addition
		`{"name":"x","count":"2"}`,         // wrong type
		`{"name":"x","count":null}`,        // null for a number
		`{"name":"x","list":[1]}`,          // wrong element type
		`{"name":"x"} {}`,                  // trailing value
		`{"name":"x","new":[1,2}`,          // broken addition
		`[]`,                               // not an object
		``,                                 // empty
	} {
		if DecodeAnswer([]byte(raw), &body{}) == nil {
			t.Errorf("%s accepted", raw)
		}
	}
	deep := strings.Repeat(`{"x":`, 40) + `1` + strings.Repeat(`}`, 40)
	if DecodeAnswer([]byte(`{"name":"x","new":`+deep+`}`), &body{}) == nil {
		t.Error("an addition nested past the depth limit was accepted")
	}
}

func TestRedirectsAreNotFollowedSoTheSecretStaysWithMulties(t *testing.T) {
	var reached atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Store(true)
	}))
	defer other.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	c, err := NewClient(redirect.URL, fixtureSecret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Enroll(context.Background(), handoffRequest()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("redirect: %v", err)
	}
	if reached.Load() {
		t.Fatal("the redirect target was called")
	}
}

func TestNoAnswerIsUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close()
	c, err := NewClient(base, fixtureSecret)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Enroll(context.Background(), handoffRequest())
	if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), base) {
		t.Fatalf("closed server: %v", err)
	}
}

func TestCheckRemovesOnlyOnAnExplicitFalse(t *testing.T) {
	ids := []string{"enr_a", "enr_b"}
	c, last := fakeService(t, 200, `{"results":[{"id":"enr_a","allowed":true,"userId":"user_a","userName":"A","workspaceId":"ws_fixture","role":"member"},{"id":"enr_b","allowed":false,"userId":null,"userName":null,"workspaceId":null,"role":null}]}`)
	got, err := c.Check(context.Background(), ids)
	if err != nil || !got["enr_a"].Allowed || got["enr_b"].Allowed || len(got) != 2 {
		t.Fatalf("check %+v / %v", got, err)
	}
	if _, sent := last(); string(sent) != `{"enrollmentIds":["enr_a","enr_b"]}` {
		t.Fatalf("check body %s", sent)
	}
	for name, body := range map[string]string{
		"missing id":     `{"results":[{"id":"enr_a","allowed":true,"userId":"user_a","userName":"A","workspaceId":"ws_fixture","role":"member"}]}`,
		"extra id":       `{"results":[{"id":"enr_a","allowed":false},{"id":"enr_b","allowed":false},{"id":"enr_c","allowed":false}]}`,
		"twice":          `{"results":[{"id":"enr_a","allowed":false},{"id":"enr_a","allowed":false}]}`,
		"allowed absent": `{"results":[{"id":"enr_a"},{"id":"enr_b","allowed":false}]}`,
		"allowed null":   `{"results":[{"id":"enr_a","allowed":null},{"id":"enr_b","allowed":false}]}`,
		"no results":     `{}`,
	} {
		c, _ := fakeService(t, 200, body)
		if _, err := c.Check(context.Background(), ids); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, status := range []int{429, 500} {
		c, _ := fakeService(t, status, `{"results":[]}`)
		if _, err := c.Check(context.Background(), ids); !errors.Is(err, ErrUnavailable) {
			t.Errorf("HTTP %d: %v", status, err)
		}
	}
	if _, err := c.Check(context.Background(), make([]string, MaxCheckBatch+1)); err == nil {
		t.Fatal("oversized batch sent")
	}
}

func TestLeftReportsRemovedCount(t *testing.T) {
	c, last := fakeService(t, 200, `{"removed":2}`)
	n, err := c.Left(context.Background(), []string{"enr_a", "enr_b"})
	got, sent := last()
	if err != nil || n != 2 || got.URL.Path != "/api/mnet/service/left" || string(sent) != `{"enrollmentIds":["enr_a","enr_b"]}` {
		t.Fatalf("left %d %v %s %s", n, err, got.URL.Path, sent)
	}
	c, _ = fakeService(t, 500, `{}`)
	if _, err := c.Left(context.Background(), []string{"enr_a"}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestDecodeStrictRefusesAliasesAndDuplicates(t *testing.T) {
	type inner struct {
		A string `json:"a"`
	}
	type body struct {
		Name  string `json:"name"`
		Inner *inner `json:"inner"`
		Count int    `json:"count"`
	}
	var b body
	if err := DecodeStrict([]byte(`{"name":"x","inner":{"a":"y"},"count":2}`), &b); err != nil || b.Inner.A != "y" {
		t.Fatalf("valid body: %v", err)
	}
	if err := DecodeStrict([]byte(`{"name":null,"inner":null}`), &b); err != nil {
		t.Fatalf("null string and pointer: %v", err)
	}
	for _, raw := range []string{`{"Name":"x"}`, `{"name":"x","name":"y"}`, `{"inner":{"a":"1","a":"2"}}`, `{"other":1}`, `{"count":null}`, `{"count":"2"}`, `[]`, `{"name":"x"} {}`, ``} {
		if DecodeStrict([]byte(raw), &b) == nil {
			t.Errorf("%s accepted", raw)
		}
	}
}
