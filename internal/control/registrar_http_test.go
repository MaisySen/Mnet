package control

// Route-level tests for the native registrar transport: the designed ingress
// surface (workflow/history/node wires), off without operator-installed
// configuration, TLS-only, browser shapes refused, and the full native
// journey including restart, all over real TLS through the real mux.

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
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	contract "fintex.au/mnet/internal/enrollmentcontract"
	registrar "fintex.au/mnet/internal/enrollmentregistrar"
	"fintex.au/mnet/internal/relay"
)

func nativeServer(t *testing.T, s *Store, tls bool) (*httptest.Server, *http.Client) {
	return nativeServerHub(t, s, tls, nil)
}

func nativeServerHub(t *testing.T, s *Store, tls bool, hub *relay.Hub) (*httptest.Server, *http.Client) {
	t.Helper()
	app, _, err := NewServer(s, hub, "http://control.invalid", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	var server *httptest.Server
	if tls {
		server = httptest.NewTLSServer(app.Handler())
	} else {
		server = httptest.NewServer(app.Handler())
	}
	t.Cleanup(server.Close)
	return server, server.Client()
}

func nativePost(t *testing.T, client *http.Client, url, scheme, secret string, body any) *http.Response {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if scheme != "" {
		req.Header.Set("Authorization", scheme+secret)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func validSecret() string { return registrarContractDigest(57) }

// validChallenge satisfies contract.Encode without belonging to any attempt;
// the Store still refuses history for it.
func validChallenge() contract.Challenge {
	d := registrarContractDigest
	return contract.Challenge{
		Binding: contract.Binding{
			PrincipalAuthority: "https://principal.invalid", PrincipalNamespace: contract.PrincipalNamespace, PrincipalID: "principal-1", SessionBinding: d(11), IssuerLabel: "https://issuer.invalid", RegistrarOrigin: "https://registrar.invalid", Audience: "aud", ServiceID: "svc", WorkspaceID: "ws", NetworkID: "net", MappingRevision: "rev", HandoffID: d(12), AttemptID: d(13), ReserveID: d(14), DescriptorDigest: d(15), DescriptorEncodingVersion: 1, DevicePublicKey: d(16), CredentialDigest: d(17), CheckedAtMS: 1000, ReserveDeadlineMS: 3000, AccessUntilMS: 2000,
		},
		ID: d(18), Nonce: d(19), EphemeralPublicKey: d(20), ExpiresAtMS: 1500,
	}
}

func TestRegistrarNativeOffWithoutOperatorConfig(t *testing.T) {
	s, err := openTestStore(t, filepath.Join(t.TempDir(), "control.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateNetwork("development"); err != nil {
		t.Fatal(err)
	}
	server, client := nativeServer(t, s, true)
	begin := contract.WorkflowBeginWire{Version: 1}
	submit := contract.WorkflowSubmitWire{Version: 1, AttemptID: registrarContractDigest(1), ChallengeID: registrarContractDigest(2), ResponseMAC: registrarContractDigest(3)}
	history := contract.HistoryRequestWire{Version: 1, Challenge: validChallenge()}
	node := nativeNodeRequest{Version: 1, ReceiptDigest: registrarContractDigest(4)}
	for _, route := range []struct {
		path   string
		scheme string
		body   any
		want   int
	}{
		{registrar.WorkflowPrefix + "begin", registrar.WorkflowScheme, begin, http.StatusNotFound},
		{registrar.WorkflowPrefix + "submit", registrar.WorkflowScheme, submit, http.StatusNotFound},
		{registrar.HistoryPath, registrar.HistoryScheme, history, http.StatusNotFound},
		{"/api/mnet-node-experimental-v1/map", nativeNodeCredentialScheme, node, http.StatusForbidden},
		{"/api/mnet-node-experimental-v1/endpoints", nativeNodeCredentialScheme, node, http.StatusForbidden},
	} {
		resp := nativePost(t, client, server.URL+route.path, route.scheme, validSecret(), route.body)
		resp.Body.Close()
		if resp.StatusCode != route.want {
			t.Fatalf("%s answered %d without operator config, want %d", route.path, resp.StatusCode, route.want)
		}
	}
}

func TestRegistrarNativeRefusesBrowserAndPlainShapes(t *testing.T) {
	f := newWorkflowFixture(t, "http://127.0.0.1:1")
	server, client := nativeServer(t, f.s, true)
	url := server.URL + registrar.WorkflowPrefix + "begin"
	body := func() *bytes.Reader {
		raw, _ := json.Marshal(contract.WorkflowBeginWire{Version: 1, Request: f.request})
		return bytes.NewReader(raw)
	}
	// GET is refused by the ingress.
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatal("GET answered", resp.StatusCode)
	}
	// Browser-carried headers are refused.
	for _, h := range []struct{ k, v string }{{"Cookie", "session=x"}, {"Origin", "https://attacker.invalid"}, {"Referer", "https://attacker.invalid/"}} {
		req, _ := http.NewRequest(http.MethodPost, url, body())
		req.Header.Set("Authorization", registrar.WorkflowScheme+validSecret())
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(h.k, h.v)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s answered %d", h.k, resp.StatusCode)
		}
	}
	// Missing credential is refused at the ingress; wrong scheme, wrong length
	// or a non-native secret is refused before any Store operation.
	for _, route := range []struct {
		auth string
		want int
	}{{"", http.StatusBadRequest}, {"Bearer " + validSecret(), http.StatusForbidden}, {registrar.WorkflowScheme + "short", http.StatusForbidden}} {
		req, _ := http.NewRequest(http.MethodPost, url, body())
		req.Header.Set("Content-Type", "application/json")
		if route.auth != "" {
			req.Header.Set("Authorization", route.auth)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != route.want {
			t.Fatalf("auth %q answered %d, want %d", route.auth, resp.StatusCode, route.want)
		}
	}
	// Oversized bodies are refused.
	big := make([]byte, contract.ProofWireMaxBytes+1)
	for i := range big {
		big[i] = ' '
	}
	copy(big, []byte("{"))
	req, _ = http.NewRequest(http.MethodPost, url, bytes.NewReader(big))
	req.Header.Set("Authorization", registrar.WorkflowScheme+validSecret())
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatal("oversized body answered", resp.StatusCode)
	}

	// Plain HTTP is never registrar ingress: a fresh store gets a plain server.
	s2, err := openTestStore(t, filepath.Join(t.TempDir(), "control.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.CreateNetwork("development"); err != nil {
		t.Fatal(err)
	}
	plain, plainClient := nativeServer(t, s2, false)
	resp = nativePost(t, plainClient, plain.URL+registrar.WorkflowPrefix+"begin", registrar.WorkflowScheme, validSecret(), contract.WorkflowBeginWire{Version: 1})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatal("plain HTTP answered", resp.StatusCode)
	}
}

// TLS source root installs via SSL_CERT_FILE, so the journey runs in a child
// process exactly like TestRegistrarWorkflowFreshTLSChild.
func TestRegistrarNativeJourney(t *testing.T) {
	if os.Getenv("MNET_NATIVE_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRegistrarNativeJourney$", "-test.v", "-test.timeout=90s")
		cmd.Env = append(os.Environ(), "MNET_NATIVE_CHILD=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("native child: %v\n%s", err, out)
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
	server, client := nativeServer(t, f.s, true)

	post := func(url, scheme string, body any) (*http.Response, []byte) {
		resp := nativePost(t, client, url, scheme, f.secret, body)
		defer resp.Body.Close()
		raw := make([]byte, 0, 1024)
		buf := make([]byte, 1024)
		for {
			n, err := resp.Body.Read(buf)
			raw = append(raw, buf[:n]...)
			if err != nil {
				break
			}
		}
		return resp, raw
	}

	beginWire := contract.WorkflowBeginWire{Version: 1, Request: f.request}
	resp, raw := post(server.URL+registrar.WorkflowPrefix+"begin", registrar.WorkflowScheme, beginWire)
	if resp.StatusCode != http.StatusOK {
		t.Fatal("begin answered", resp.StatusCode)
	}
	c, err := contract.DecodeChallengeWire(raw)
	if err != nil {
		t.Fatal("begin wire undecodable", err)
	}
	n, response := f.respond(t, c)

	submitWire := func(mac [32]byte) contract.WorkflowSubmitWire {
		return contract.WorkflowSubmitWire{Version: 1, AttemptID: c.Binding.AttemptID, ChallengeID: c.ID, ResponseMAC: base64.RawURLEncoding.EncodeToString(mac[:])}
	}
	// A wrong proof is refused and does not consume the attempt.
	wrong := response
	wrong[0] ^= 1
	resp, _ = post(server.URL+registrar.WorkflowPrefix+"submit", registrar.WorkflowScheme, submitWire(wrong))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatal("wrong proof answered", resp.StatusCode)
	}

	// The real proof enrolls; receipt authenticates against the pinned
	// challenge and the confirmation MAC verifies natively.
	resp, raw = post(server.URL+registrar.WorkflowPrefix+"submit", registrar.WorkflowScheme, submitWire(response))
	if resp.StatusCode != http.StatusOK {
		t.Fatal("submit answered", resp.StatusCode)
	}
	receipt, err := contract.DecodeWorkflowReceiptWire(raw, c)
	if err != nil {
		t.Fatal("receipt wire does not authenticate", err)
	}
	confirmation, err := base64.RawURLEncoding.Strict().DecodeString(receipt.ConfirmationMAC)
	if err != nil || len(confirmation) != 32 {
		t.Fatal("confirmation is not a MAC")
	}
	var confirm [32]byte
	copy(confirm[:], confirmation)
	if n.Confirm(confirm, time.Now()) != nil {
		t.Fatal("confirmation does not verify")
	}

	// Exact retry returns the identical receipt, no re-enroll.
	resp, raw = post(server.URL+registrar.WorkflowPrefix+"submit", registrar.WorkflowScheme, submitWire(response))
	if resp.StatusCode != http.StatusOK {
		t.Fatal("retry answered", resp.StatusCode)
	}
	retry, err := contract.DecodeWorkflowReceiptWire(raw, c)
	if err != nil || retry != receipt {
		t.Fatal("retry changed the receipt")
	}
	if len(f.s.data.Nodes) != 1 || len(f.s.data.Registrar.Records) != 1 {
		t.Fatal("retry re-enrolled")
	}

	// History returns the same committed receipt through its own scheme.
	resp, raw = post(server.URL+registrar.HistoryPath, registrar.HistoryScheme, contract.HistoryRequestWire{Version: 1, Challenge: c})
	if resp.StatusCode != http.StatusOK {
		t.Fatal("history answered", resp.StatusCode)
	}
	hist, err := contract.DecodeHistoryReceiptWire(raw, c)
	if err != nil || hist.Receipt != receipt.Receipt || hist.ReceiptDigest != receipt.ReceiptDigest {
		t.Fatal("history disagrees with the committed receipt")
	}

	// The node credential reads its own map; a wrong secret is denied.
	nodeBody := func() nativeNodeRequest {
		return nativeNodeRequest{Version: 1, Receipt: receipt.Receipt, ReceiptDigest: receipt.ReceiptDigest}
	}
	resp, raw = post(server.URL+"/api/mnet-node-experimental-v1/map", nativeNodeCredentialScheme, nodeBody())
	if resp.StatusCode != http.StatusOK {
		t.Fatal("map answered", resp.StatusCode)
	}
	var mapReply struct {
		Version       int    `json:"version"`
		ReceiptDigest string `json:"receipt_digest"`
		Map           struct {
			Self struct {
				ID        string `json:"id"`
				NetworkID string `json:"network_id"`
			} `json:"self"`
		} `json:"map"`
	}
	if json.Unmarshal(raw, &mapReply) != nil || mapReply.Version != 1 || mapReply.ReceiptDigest != receipt.ReceiptDigest || mapReply.Map.Self.ID != receipt.Receipt.NodeID {
		t.Fatal("map does not match the committed receipt")
	}
	bad := nativePost(t, client, server.URL+"/api/mnet-node-experimental-v1/map", nativeNodeCredentialScheme, registrarContractDigest(58), nodeBody())
	bad.Body.Close()
	if bad.StatusCode != http.StatusForbidden {
		t.Fatal("wrong node secret answered", bad.StatusCode)
	}

	// Endpoints update through the same credential.
	ep := nodeBody()
	ep.Endpoints = []string{"127.0.0.1:41641"}
	resp, raw = post(server.URL+"/api/mnet-node-experimental-v1/endpoints", nativeNodeCredentialScheme, ep)
	if resp.StatusCode != http.StatusOK {
		t.Fatal("endpoints answered", resp.StatusCode)
	}
	var epReply nativeEndpointsResponse
	if json.Unmarshal(raw, &epReply) != nil || epReply.Version != 1 || epReply.ReceiptDigest != receipt.ReceiptDigest || !epReply.Updated {
		t.Fatal("endpoints reply malformed")
	}

	// Restart (reopen the store, serve the routes again): history still
	// returns the committed receipt; the consumed proof cannot enroll again.
	server.Close()
	f.s = reopenRegistrarFixture(t, f.s)
	server2, client2 := nativeServer(t, f.s, true)
	resp, raw = func() (*http.Response, []byte) {
		r := nativePost(t, client2, server2.URL+registrar.HistoryPath, registrar.HistoryScheme, f.secret, contract.HistoryRequestWire{Version: 1, Challenge: c})
		defer r.Body.Close()
		var buf bytes.Buffer
		buf.ReadFrom(r.Body)
		return r, buf.Bytes()
	}()
	if resp.StatusCode != http.StatusOK {
		t.Fatal("history after restart answered", resp.StatusCode)
	}
	hist2, err := contract.DecodeHistoryReceiptWire(raw, c)
	if err != nil || hist2.Receipt != receipt.Receipt {
		t.Fatal("restart changed the committed receipt")
	}
	resp2 := nativePost(t, client2, server2.URL+registrar.WorkflowPrefix+"submit", registrar.WorkflowScheme, f.secret, submitWire(response))
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Fatal("resubmitted consumed proof answered", resp2.StatusCode)
	}
	if len(f.s.data.Nodes) != 1 || len(f.s.data.Registrar.Records) != 1 || len(f.s.data.Registrar.ConsumedProofs) != 1 {
		t.Fatal("a second enrollment mutated authority state after restart")
	}
}

// Revocation through the native surface: enroll, operator-revoke, then every
// access path must fail closed while the immutable receipt stays readable,
// across a restart. The same device can never enroll again.
func TestRegistrarNativeRevocation(t *testing.T) {
	if os.Getenv("MNET_REVOKE_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRegistrarNativeRevocation$", "-test.v", "-test.timeout=90s")
		cmd.Env = append(os.Environ(), "MNET_REVOKE_CHILD=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("revocation child: %v\n%s", err, out)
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
	server, client := nativeServerHub(t, f.s, true, relay.NewHub())

	post := func(target *httptest.Server, c *http.Client, url, scheme string, body any) (*http.Response, []byte) {
		resp := nativePost(t, c, url, scheme, f.secret, body)
		defer resp.Body.Close()
		var buf bytes.Buffer
		buf.ReadFrom(resp.Body)
		return resp, buf.Bytes()
	}

	resp, raw := post(server, client, server.URL+registrar.WorkflowPrefix+"begin", registrar.WorkflowScheme, contract.WorkflowBeginWire{Version: 1, Request: f.request})
	if resp.StatusCode != http.StatusOK {
		t.Fatal("begin answered", resp.StatusCode)
	}
	c, err := contract.DecodeChallengeWire(raw)
	if err != nil {
		t.Fatal(err)
	}
	_, response := f.respond(t, c)
	submitWire := contract.WorkflowSubmitWire{Version: 1, AttemptID: c.Binding.AttemptID, ChallengeID: c.ID, ResponseMAC: base64.RawURLEncoding.EncodeToString(response[:])}
	resp, raw = post(server, client, server.URL+registrar.WorkflowPrefix+"submit", registrar.WorkflowScheme, submitWire)
	if resp.StatusCode != http.StatusOK {
		t.Fatal("submit answered", resp.StatusCode)
	}
	receipt, err := contract.DecodeWorkflowReceiptWire(raw, c)
	if err != nil {
		t.Fatal(err)
	}
	nodeBody := nativeNodeRequest{Version: 1, Receipt: receipt.Receipt, ReceiptDigest: receipt.ReceiptDigest}

	// The bounded native relay accepts the exact credential and reference.
	relayDial := func(target *httptest.Server, secret string) (*websocket.Conn, *http.Response, error) {
		refRaw, _ := json.Marshal(contract.HistoryReceiptWire{Version: 1, Receipt: receipt.Receipt, ReceiptDigest: receipt.ReceiptDigest})
		header := http.Header{}
		header.Set("Authorization", registrarRelayScheme+secret)
		header.Set(registrarRelayReferenceHeader, base64.RawURLEncoding.EncodeToString(refRaw))
		dialer := websocket.Dialer{TLSClientConfig: target.Client().Transport.(*http.Transport).TLSClientConfig}
		return dialer.Dial("wss"+strings.TrimPrefix(target.URL, "https")+registrarRelayPath, header)
	}
	ws, _, err := relayDial(server, f.secret)
	if err != nil {
		t.Fatal("relay before revocation refused the credential", err)
	}
	ws.Close()
	if _, badResp, err := relayDial(server, registrarContractDigest(58)); err == nil {
		t.Fatal("relay accepted a wrong secret")
	} else if badResp != nil && badResp.StatusCode != http.StatusForbidden {
		t.Fatal("wrong secret answered", badResp.StatusCode)
	}

	// Access works before revocation.
	resp, _ = post(server, client, server.URL+"/api/mnet-node-experimental-v1/map", nativeNodeCredentialScheme, nodeBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatal("map before revocation answered", resp.StatusCode)
	}

	// Operator revocation.
	if err := f.s.ExpireNode(receipt.Receipt.NodeID); err != nil {
		t.Fatal("revoke", err)
	}
	if r := f.s.registrarNodeLocked(receipt.Receipt.NodeID); r == nil || r.Phase != "revoked" {
		t.Fatal("claim not revoked")
	}

	// Relay, map and endpoints are denied; history stays a readable immutable receipt.
	if _, badResp, err := relayDial(server, f.secret); err == nil {
		t.Fatal("relay accepted a revoked credential")
	} else if badResp != nil && badResp.StatusCode != http.StatusForbidden {
		t.Fatal("revoked relay answered", badResp.StatusCode)
	}
	resp, _ = post(server, client, server.URL+"/api/mnet-node-experimental-v1/map", nativeNodeCredentialScheme, nodeBody)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatal("map after revocation answered", resp.StatusCode)
	}
	resp, _ = post(server, client, server.URL+"/api/mnet-node-experimental-v1/endpoints", nativeNodeCredentialScheme, nodeBody)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatal("endpoints after revocation answered", resp.StatusCode)
	}
	resp, raw = post(server, client, server.URL+registrar.HistoryPath, registrar.HistoryScheme, contract.HistoryRequestWire{Version: 1, Challenge: c})
	if resp.StatusCode != http.StatusOK {
		t.Fatal("history after revocation answered", resp.StatusCode)
	}
	if hist, err := contract.DecodeHistoryReceiptWire(raw, c); err != nil || hist.Receipt != receipt.Receipt {
		t.Fatal("revocation changed the immutable receipt")
	}

	// The same device cannot enroll again: begin may refuse outright or the
	// submit must; either way no authority changes.
	resp, raw = post(server, client, server.URL+registrar.WorkflowPrefix+"begin", registrar.WorkflowScheme, contract.WorkflowBeginWire{Version: 1, Request: f.request})
	if resp.StatusCode == http.StatusOK {
		c2, err := contract.DecodeChallengeWire(raw)
		if err != nil {
			t.Fatal(err)
		}
		_, response2 := f.respond(t, c2)
		resp2, _ := post(server, client, server.URL+registrar.WorkflowPrefix+"submit", registrar.WorkflowScheme, contract.WorkflowSubmitWire{Version: 1, AttemptID: c2.Binding.AttemptID, ChallengeID: c2.ID, ResponseMAC: base64.RawURLEncoding.EncodeToString(response2[:])})
		if resp2.StatusCode != http.StatusNotFound {
			t.Fatal("second enrollment after revocation answered", resp2.StatusCode)
		}
	}
	if len(f.s.data.Nodes) != 1 || len(f.s.data.Registrar.Records) != 1 {
		t.Fatal("revocation retry mutated authority state")
	}

	// Deleting the node keeps the revoked claim and denies everything.
	if err := f.s.DeleteNode(receipt.Receipt.NodeID); err != nil {
		t.Fatal("delete", err)
	}
	resp, _ = post(server, client, server.URL+"/api/mnet-node-experimental-v1/map", nativeNodeCredentialScheme, nodeBody)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatal("map after delete answered", resp.StatusCode)
	}

	// Restart: revocation persists, history still exact, still denied.
	server.Close()
	f.s = reopenRegistrarFixture(t, f.s)
	if r := f.s.registrarNodeLocked(receipt.Receipt.NodeID); r == nil || r.Phase != "revoked" {
		t.Fatal("revocation did not survive restart")
	}
	server2, client2 := nativeServer(t, f.s, true)
	resp, _ = post(server2, client2, server2.URL+"/api/mnet-node-experimental-v1/map", nativeNodeCredentialScheme, nodeBody)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatal("map after restart answered", resp.StatusCode)
	}
	resp, raw = post(server2, client2, server2.URL+registrar.HistoryPath, registrar.HistoryScheme, contract.HistoryRequestWire{Version: 1, Challenge: c})
	if resp.StatusCode != http.StatusOK {
		t.Fatal("history after restart answered", resp.StatusCode)
	}
	if hist, err := contract.DecodeHistoryReceiptWire(raw, c); err != nil || hist.Receipt != receipt.Receipt {
		t.Fatal("restart changed the immutable receipt")
	}
	if len(f.s.data.Nodes) != 0 || len(f.s.data.Registrar.Records) != 1 || len(f.s.data.Registrar.ConsumedProofs) != 1 {
		t.Fatal("restart mutated revoked authority state")
	}
}
