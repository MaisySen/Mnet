package controlclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMultiesConfigReadsEnabledAndTreatsAMissingRouteAsOff(t *testing.T) {
	answer := `{"enabled":true,"multies_url":"https://multies.example"}`
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/multies/config" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	defer srv.Close()
	c := &Client{Base: srv.URL}

	cfg, err := c.MultiesConfig(context.Background())
	if err != nil || !cfg.Enabled || cfg.MultiesURL != "https://multies.example" {
		t.Fatalf("enabled config = %+v, %v", cfg, err)
	}

	answer = `{"enabled":false,"multies_url":"https://ignored.example"}`
	cfg, err = c.MultiesConfig(context.Background())
	if err != nil || cfg.Enabled || cfg.MultiesURL != "" {
		t.Fatalf("disabled config = %+v, %v", cfg, err)
	}

	// A server from before the feature has no such route.
	status, answer = http.StatusNotFound, `{"error":"not found"}`
	cfg, err = c.MultiesConfig(context.Background())
	if err != nil || cfg.Enabled {
		t.Fatalf("404 config = %+v, %v; want off without an error", cfg, err)
	}

	// A server that is failing is not a server without the feature.
	status = http.StatusBadGateway
	if _, err = c.MultiesConfig(context.Background()); err == nil || !Unreachable(err) {
		t.Fatalf("502 config err = %v; want unreachable", err)
	}
}

func TestMultiesConfigUnreachableServerIsATransportError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close()
	_, err := (&Client{Base: base}).MultiesConfig(context.Background())
	if err == nil || !Transport(err) || !Unreachable(err) {
		t.Fatalf("closed server err = %v; want a transport error", err)
	}
}

func TestMultiesEnrollSendsTheContractShapeAndRequiresAnApprovedCredential(t *testing.T) {
	var got map[string]any
	reply := `{"node_id":"node-1","node_token":"tok-1","approved":true,"workspace_name":"Fintex","owner_name":"Sam"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/multies/enroll/begin":
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			if body["pubkey"] != "PUB" || len(body) != 1 {
				t.Errorf("begin body = %v", body)
			}
			io.WriteString(w, `{"nonce":"N","server_key":"K"}`)
		case "/api/multies/enroll":
			got = nil
			json.NewDecoder(r.Body).Decode(&got)
			io.WriteString(w, reply)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	c := &Client{Base: srv.URL}

	begin, err := c.MultiesEnrollBegin(context.Background(), "PUB")
	if err != nil || begin.Nonce != "N" || begin.ServerKey != "K" {
		t.Fatalf("begin = %+v, %v", begin, err)
	}

	out, err := c.MultiesEnroll(context.Background(), MultiesEnroll{
		PubKey: "PUB", Name: "bidurs-galaxy-s23", DeviceName: "Bidur's Galaxy S23", Platform: "android",
		Nonce: "N", Proof: "P",
		Handoff: &MultiesHandoff{Code: "C", Verifier: "V", WorkspaceID: "W", State: "S", Challenge: "CH", RedirectURI: "mnet://multies/callback"},
	})
	if err != nil || out.NodeID != "node-1" || out.NodeToken != "tok-1" || out.WorkspaceName != "Fintex" || out.OwnerName != "Sam" {
		t.Fatalf("enroll = %+v, %v", out, err)
	}
	handoff, _ := got["handoff"].(map[string]any)
	for key, want := range map[string]string{"code": "C", "verifier": "V", "workspace_id": "W", "state": "S", "challenge": "CH", "redirect_uri": "mnet://multies/callback"} {
		if handoff[key] != want {
			t.Errorf("handoff %s = %v, want %s", key, handoff[key], want)
		}
	}
	if _, present := got["add_code"]; present {
		t.Errorf("a handoff enrollment also sent add_code: %v", got)
	}
	for key, want := range map[string]string{"pubkey": "PUB", "name": "bidurs-galaxy-s23", "device_name": "Bidur's Galaxy S23", "platform": "android", "nonce": "N", "proof": "P"} {
		if got[key] != want {
			t.Errorf("%s = %v, want %s", key, got[key], want)
		}
	}

	if _, err = c.MultiesEnroll(context.Background(), MultiesEnroll{PubKey: "PUB", Nonce: "N", Proof: "P", AddCode: "ADD"}); err != nil {
		t.Fatalf("add code enroll: %v", err)
	}
	if got["add_code"] != "ADD" || got["handoff"] != nil {
		t.Errorf("add code body = %v", got)
	}

	// Both or neither is refused before anything is sent.
	got = map[string]any{"untouched": true}
	if _, err = c.MultiesEnroll(context.Background(), MultiesEnroll{PubKey: "PUB", AddCode: "ADD", Handoff: &MultiesHandoff{}}); err == nil {
		t.Fatal("an enrollment with both a handoff and an add code was sent")
	}
	if _, err = c.MultiesEnroll(context.Background(), MultiesEnroll{PubKey: "PUB"}); err == nil {
		t.Fatal("an enrollment with neither a handoff nor an add code was sent")
	}
	if got["untouched"] != true {
		t.Fatal("a refused enrollment reached the server")
	}

	reply = `{"node_id":"node-1","node_token":"tok-1","approved":false}`
	if _, err = c.MultiesEnroll(context.Background(), MultiesEnroll{PubKey: "PUB", AddCode: "ADD"}); err == nil {
		t.Fatal("an unapproved enrollment was accepted")
	}
	reply = `{"node_id":"","node_token":"tok-1","approved":true}`
	if _, err = c.MultiesEnroll(context.Background(), MultiesEnroll{PubKey: "PUB", AddCode: "ADD"}); err == nil {
		t.Fatal("an enrollment without a device id was accepted")
	}
}

func TestMultiesEnrollRefusalKeepsTheSentenceButNeverASecret(t *testing.T) {
	status, body := http.StatusForbidden, `{"error":"This code has expired. Ask for a new one in Multies."}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer srv.Close()
	c := &Client{Base: srv.URL}
	req := MultiesEnroll{PubKey: "PUB", Nonce: "N", Proof: "proof-secret",
		Handoff: &MultiesHandoff{Code: "code-secret", Verifier: "verifier-secret", State: "state-secret"}}

	_, err := c.MultiesEnroll(context.Background(), req)
	if !errors.Is(err, ErrForbidden) || StatusCode(err) != http.StatusForbidden {
		t.Fatalf("403 err = %v", err)
	}
	if Reason(err) != "This code has expired. Ask for a new one in Multies." {
		t.Fatalf("reason = %q", Reason(err))
	}
	if Unreachable(err) {
		t.Fatal("a refusal was reported as unreachable")
	}

	for _, secret := range []string{"code-secret", "verifier-secret", "proof-secret", "state-secret"} {
		body = `{"error":"bad value ` + secret + `"}`
		_, err = c.MultiesEnroll(context.Background(), req)
		if strings.Contains(err.Error(), secret) || Reason(err) != "" {
			t.Fatalf("a refusal repeating %s was kept: %v", secret, err)
		}
	}

	status, body = http.StatusServiceUnavailable, `{"error":"Multies cannot be reached"}`
	_, err = c.MultiesEnroll(context.Background(), req)
	if StatusCode(err) != http.StatusServiceUnavailable || !Unreachable(err) {
		t.Fatalf("503 err = %v; want unreachable with status 503", err)
	}
}
