package control

// Route-level tests for the registrar enrollment HTTP surface: off without
// operator-installed workflow configuration, native-only, POST only, bounded
// bodies, and the full native journey through the real mux, including restart.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	contract "fintex.au/mnet/internal/enrollmentcontract"
)

func registrarHTTPServer(t *testing.T, s *Store) *httptest.Server {
	t.Helper()
	app, _, err := NewServer(s, nil, "http://control.invalid", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(app.Handler())
	t.Cleanup(server.Close)
	return server
}

func TestRegistrarRoutesOffWithoutOperatorConfig(t *testing.T) {
	s, err := openTestStore(t, filepath.Join(t.TempDir(), "control.json"))
	if err != nil {
		t.Fatal(err)
	}
	server := registrarHTTPServer(t, s)
	validMAC := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	wire, _ := json.Marshal(registrarSubmitWire{AttemptID: "x", ChallengeID: "y", ResponseMAC: validMAC})
	for _, route := range []struct {
		path string
		body []byte
	}{{"/api/registrar/enrollment/begin", []byte("{}")}, {"/api/registrar/enrollment/submit", wire}} {
		resp, err := http.Post(server.URL+route.path, "application/json", bytes.NewReader(route.body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s answered %d without operator config", route.path, resp.StatusCode)
		}
	}
}

func TestRegistrarRoutesRefuseBrowserShapes(t *testing.T) {
	f := newWorkflowFixture(t, "http://127.0.0.1:1")
	server := registrarHTTPServer(t, f.s)
	body := func() *bytes.Reader { raw, _ := json.Marshal(f.request); return bytes.NewReader(raw) }
	// GET is refused.
	resp, err := http.Get(server.URL + "/api/registrar/enrollment/begin")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatal("GET answered", resp.StatusCode)
	}
	// Cookies and Origin are refused even with an otherwise valid request.
	for _, h := range []struct{ k, v string }{{"Cookie", "session=x"}, {"Origin", "https://attacker.invalid"}} {
		req, _ := http.NewRequest(http.MethodPost, server.URL+"/api/registrar/enrollment/begin", body())
		req.Header.Set(h.k, h.v)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s answered %d", h.k, resp.StatusCode)
		}
	}
	// Oversized bodies are refused.
	big := make([]byte, registrarMaxBodyBytes+1)
	for i := range big {
		big[i] = ' '
	}
	copy(big, []byte("{"))
	resp, err = http.Post(server.URL+"/api/registrar/enrollment/begin", "application/json", bytes.NewReader(big))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatal("oversized body answered", resp.StatusCode)
	}
	// A zero response MAC is never a proof.
	zero := registrarSubmitWire{AttemptID: "x", ChallengeID: "y", ResponseMAC: base64.RawURLEncoding.EncodeToString(make([]byte, 32))}
	raw, _ := json.Marshal(zero)
	resp, err = http.Post(server.URL+"/api/registrar/enrollment/submit", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatal("zero MAC answered", resp.StatusCode)
	}
}

// The TLS source root installs via SSL_CERT_FILE, so the journey runs in a
// child process exactly like TestRegistrarWorkflowFreshTLSChild.
func TestRegistrarRouteNativeJourney(t *testing.T) {
	if os.Getenv("MNET_ROUTE_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRegistrarRouteNativeJourney$", "-test.v", "-test.timeout=90s")
		cmd.Env = append(os.Environ(), "MNET_ROUTE_CHILD=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("route child: %v\n%s", err, out)
		}
		return
	}
	var active atomic.Value
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { active.Load().(http.HandlerFunc)(w, r) }))
	defer source.Close()
	root := filepath.Join(t.TempDir(), "fixture.pem")
	if err := os.WriteFile(root, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: source.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", root)
	t.Setenv("SSL_CERT_DIR", t.TempDir())

	f := newWorkflowFixture(t, source.URL)
	active.Store(f.handler(t))
	server := registrarHTTPServer(t, f.s)

	begin := func() contract.Challenge {
		raw, _ := json.Marshal(f.request)
		req, _ := http.NewRequest(http.MethodPost, server.URL+"/api/registrar/enrollment/begin", bytes.NewReader(raw))
		req.Header.Set("X-Registrar-Bootstrap", f.secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatal("begin answered", resp.StatusCode)
		}
		var began struct {
			Challenge contract.Challenge `json:"challenge"`
		}
		if json.NewDecoder(resp.Body).Decode(&began) != nil {
			t.Fatal("begin body undecodable")
		}
		return began.Challenge
	}
	submit := func(target *httptest.Server, c contract.Challenge, response [32]byte) (*http.Response, registrarSubmitReply) {
		wire := registrarSubmitWire{AttemptID: c.Binding.AttemptID, ChallengeID: c.ID, ResponseMAC: base64.RawURLEncoding.EncodeToString(response[:])}
		raw, _ := json.Marshal(wire)
		req, _ := http.NewRequest(http.MethodPost, target.URL+"/api/registrar/enrollment/submit", bytes.NewReader(raw))
		req.Header.Set("X-Registrar-Bootstrap", f.secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var reply registrarSubmitReply
		if resp.StatusCode == http.StatusOK {
			if json.NewDecoder(resp.Body).Decode(&reply) != nil {
				resp.Body.Close()
				t.Fatal("submit body undecodable")
			}
		}
		resp.Body.Close()
		return resp, reply
	}

	c := begin()
	n, response := f.respond(t, c)

	// A wrong proof is refused and does not consume the attempt.
	wrong := response
	wrong[0] ^= 1
	bad, _ := submit(server, c, wrong)
	if bad.StatusCode != http.StatusNotFound {
		t.Fatal("wrong proof answered", bad.StatusCode)
	}

	// The real proof enrolls; the returned confirmation verifies natively.
	ok, reply := submit(server, c, response)
	if ok.StatusCode != http.StatusOK {
		t.Fatal("submit answered", ok.StatusCode)
	}
	confirmation, err := base64.RawURLEncoding.Strict().DecodeString(reply.Confirmation)
	if err != nil || len(confirmation) != 32 {
		t.Fatal("confirmation is not a MAC")
	}
	var confirm [32]byte
	copy(confirm[:], confirmation)
	if n.Confirm(confirm, time.Now()) != nil {
		t.Fatal("route confirmation does not verify")
	}
	if reply.Receipt.NodeID == "" || reply.ReceiptDigest == "" {
		t.Fatal("route returned no receipt")
	}

	// Exact retry through the route returns the identical receipt, no re-enroll.
	again, repeated := submit(server, c, response)
	if again.StatusCode != http.StatusOK || repeated != reply {
		t.Fatal("route retry changed the receipt")
	}
	if len(f.s.data.Nodes) != 1 || len(f.s.data.Registrar.Records) != 1 {
		t.Fatal("route retry re-enrolled")
	}

	// Restart (reopen the store, serve the routes again): the consumed proof
	// cannot enroll a second time. The old in-memory attempt is gone, so its
	// resubmission is refused; a fresh begin+submit for the same claimed device
	// is refused as well, and nothing mutates.
	server.Close()
	f.s = reopenRegistrarFixture(t, f.s)
	server2 := registrarHTTPServer(t, f.s)
	replay, _ := submit(server2, c, response)
	if replay.StatusCode != http.StatusNotFound {
		t.Fatal("resubmitted consumed proof answered", replay.StatusCode)
	}
	if len(f.s.data.Nodes) != 1 || len(f.s.data.Registrar.Records) != 1 {
		t.Fatal("restart replay mutated state")
	}
	raw, _ := json.Marshal(f.request)
	req, _ := http.NewRequest(http.MethodPost, server2.URL+"/api/registrar/enrollment/begin", bytes.NewReader(raw))
	req.Header.Set("X-Registrar-Bootstrap", f.secret)
	second, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if second.StatusCode == http.StatusOK {
		var began struct {
			Challenge contract.Challenge `json:"challenge"`
		}
		json.NewDecoder(second.Body).Decode(&began)
		second.Body.Close()
		_, response2 := f.respond(t, began.Challenge)
		dup, _ := submit(server2, began.Challenge, response2)
		if dup.StatusCode != http.StatusNotFound {
			t.Fatal("second enrollment after restart answered", dup.StatusCode)
		}
	} else {
		second.Body.Close()
	}
	if len(f.s.data.Nodes) != 1 || len(f.s.data.Registrar.Records) != 1 || len(f.s.data.Registrar.ConsumedProofs) != 1 {
		t.Fatal("a second enrollment mutated authority state after restart")
	}
}
