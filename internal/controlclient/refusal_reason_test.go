package controlclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

const fixtureAuthKey = "mnet-auth-fixturefixturefixture"

func refusingControl(t *testing.T, status int, header map[string]string, body string) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name, value := range header {
			w.Header().Set(name, value)
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return &Client{Base: server.URL, NodeID: "fixture-node", Token: "fixture-node-token"}
}

func joinRefusal(t *testing.T, status int, header map[string]string, body string) error {
	t.Helper()
	_, err := refusingControl(t, status, header, body).Join(context.Background(), netmap.JoinRequest{Network: "home", Name: "node", AuthKey: fixtureAuthKey})
	if err == nil {
		t.Fatal("refused join returned no error")
	}
	return err
}

// The control plane explains a refused join in its reply. A device that
// shows only the status code leaves its user with nothing to act on.
func TestJoinRefusalCarriesTheControlPlaneReason(t *testing.T) {
	const reason = "too many devices are waiting for approval in this network; ask the network operator to approve or deny waiting requests, or join with an auth key, then try again"
	err := joinRefusal(t, http.StatusTooManyRequests, map[string]string{"Retry-After": "300", "Content-Type": "application/json"}, `{"error":"`+reason+`"}`+"\n")
	if err.Error() != "control: http 429: "+reason {
		t.Fatalf("join refusal reads %q", err)
	}
	if !Unreachable(err) {
		t.Fatal("a full waiting list was classified as a decision about this device")
	}
	if got := RetryAfter(err); got != 300*time.Second {
		t.Fatalf("Retry-After: 300 was read as %v", got)
	}
}

func TestAuthorizationRefusalKeepsItsClassAndGainsTheReason(t *testing.T) {
	err := joinRefusal(t, http.StatusForbidden, nil, `{"error":"auth key expired"}`)
	if !errors.Is(err, ErrForbidden) || err.Error() != "control: forbidden: auth key expired" {
		t.Fatalf("forbidden join reads %q (forbidden=%v)", err, errors.Is(err, ErrForbidden))
	}
	err = joinRefusal(t, http.StatusUnauthorized, nil, `{"error":"existing node requires its saved credential"}`)
	if !errors.Is(err, ErrUnauthorized) || err.Error() != "control: unauthorized: existing node requires its saved credential" {
		t.Fatalf("unauthorized join reads %q (unauthorized=%v)", err, errors.Is(err, ErrUnauthorized))
	}
	if Unreachable(err) {
		t.Fatal("an authorization refusal was classified as an outage")
	}
}

func TestJoinStatusRefusalCarriesTheReason(t *testing.T) {
	client := refusingControl(t, http.StatusTooManyRequests, map[string]string{"Retry-After": "60"}, `{"error":"rate limited; retry later"}`)
	_, err := client.JoinStatus(context.Background(), "fixture-node", "fixture-node-token")
	if err == nil || err.Error() != "control: http 429: rate limited; retry later" || RetryAfter(err) != time.Minute {
		t.Fatalf("join status refusal reads %q with retry after %v", err, RetryAfter(err))
	}
}

// The reason is shown to the user and written to logs. It is one bounded
// printable line, and nothing that could carry a credential survives.
func TestRefusalReasonIsBoundedPrintableAndCarriesNoCredential(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"not the control plane's reply": {"<html><body>429 from a proxy for key " + fixtureAuthKey + "</body></html>", "control: http 429"},
		"plain text":                    {"rate limited\n", "control: http 429"},
		"empty reason":                  {`{"error":"  "}`, "control: http 429"},
		"first line only":               {`{"error":"first\nsecond"}`, "control: http 429: first"},
		"controls and non-ASCII":        {`{"error":"wait\u001b[31m é here\u0007"}`, "control: http 429: wait[31m  here"},
		"echoed auth key":               {`{"error":"key ` + fixtureAuthKey + ` is not valid"}`, "control: http 429"},
		"echoed device token":           {`{"error":"token fixture-node-token unknown"}`, "control: http 429"},
		"link":                          {`{"error":"see https://control.example/join?key=abc for help"}`, "control: http 429: see [link removed] for help"},
		"long":                          {`{"error":"` + strings.Repeat("a", 2000) + `"}`, "control: http 429"},
		"at the bound":                  {`{"error":"` + strings.Repeat("a", 400) + `"}`, "control: http 429: " + strings.Repeat("a", 256)},
	} {
		t.Run(name, func(t *testing.T) {
			if err := joinRefusal(t, http.StatusTooManyRequests, nil, tc.body); err.Error() != tc.want {
				t.Fatalf("refusal reads %q, want %q", err, tc.want)
			}
		})
	}
}

// Only enrollment replies are explained. Every other route keeps the rule
// that a refusal's body is never read.
func TestOtherRoutesStillIgnoreARefusalBody(t *testing.T) {
	client := refusingControl(t, http.StatusTooManyRequests, map[string]string{"Retry-After": "60"}, `{"error":"endpoints changed too often"}`)
	err := client.ReportEndpoints(context.Background(), []string{"192.0.2.1:41641"})
	if err == nil || err.Error() != "control: http 429" {
		t.Fatalf("endpoint refusal reads %q", err)
	}
	if got := RetryAfter(err); got != time.Minute {
		t.Fatalf("Retry-After: 60 was read as %v", got)
	}
	if !RateLimited(err) {
		t.Fatal("a 429 was not recognized as a rate limit")
	}
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusBadGateway, http.StatusServiceUnavailable} {
		if RateLimited(refusingControl(t, status, nil, "").ReportEndpoints(context.Background(), nil)) {
			t.Errorf("HTTP %d was taken for a rate limit", status)
		}
	}
	if RateLimited(nil) {
		t.Error("success was taken for a rate limit")
	}
}

func TestRetryAfterIgnoresWhatIsNotAWaitInSeconds(t *testing.T) {
	for value, want := range map[string]time.Duration{
		"":                              0,
		"0":                             0,
		"-5":                            0,
		"soon":                          0,
		"Fri, 11 Dec 2026 12:00:00 GMT": 0,
		"7":                             7 * time.Second,
		"99999999999999999999":          0,
		"864000":                        time.Hour,
	} {
		header := map[string]string{}
		if value != "" {
			header["Retry-After"] = value
		}
		if got := RetryAfter(joinRefusal(t, http.StatusTooManyRequests, header, `{}`)); got != want {
			t.Errorf("Retry-After %q was read as %v, want %v", value, got, want)
		}
	}
	if RetryAfter(nil) != 0 || RetryAfter(ErrForbidden) != 0 {
		t.Error("an error without a reply asked for a wait")
	}
}
