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
	"errors"
	"net"
	"net/http"
	"net/http/cookiejar"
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

	// A tampered retry (same attempt, different MAC) is refused and the
	// enrollment stays untouched.
	tampered := response
	tampered[1] ^= 1
	resp, _ = post(server.URL+registrar.WorkflowPrefix+"submit", registrar.WorkflowScheme, submitWire(tampered))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatal("tampered retry answered", resp.StatusCode)
	}
	if len(f.s.data.Nodes) != 1 || len(f.s.data.Registrar.Records) != 1 {
		t.Fatal("tampered retry changed the enrollment")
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

// Relay churn through the native route: a replacement dial closes the prior
// socket, and operator revocation through the admin API drops the open relay
// socket before its read deadline (hub.Detach wiring) in addition to refusing new dials.
func TestRegistrarNativeRelayChurn(t *testing.T) {
	if os.Getenv("MNET_NATIVE_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRegistrarNativeRelayChurn$", "-test.v", "-test.timeout=90s")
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
	server, client := nativeServerHub(t, f.s, true, relay.NewHub())

	post := func(url, scheme string, body any) (*http.Response, []byte) {
		resp := nativePost(t, client, url, scheme, f.secret, body)
		defer resp.Body.Close()
		var buf bytes.Buffer
		buf.ReadFrom(resp.Body)
		return resp, buf.Bytes()
	}
	resp, raw := post(server.URL+registrar.WorkflowPrefix+"begin", registrar.WorkflowScheme, contract.WorkflowBeginWire{Version: 1, Request: f.request})
	if resp.StatusCode != http.StatusOK {
		t.Fatal("begin answered", resp.StatusCode)
	}
	c, err := contract.DecodeChallengeWire(raw)
	if err != nil {
		t.Fatal(err)
	}
	_, response := f.respond(t, c)
	submitWire := contract.WorkflowSubmitWire{Version: 1, AttemptID: c.Binding.AttemptID, ChallengeID: c.ID, ResponseMAC: base64.RawURLEncoding.EncodeToString(response[:])}
	resp, raw = post(server.URL+registrar.WorkflowPrefix+"submit", registrar.WorkflowScheme, submitWire)
	if resp.StatusCode != http.StatusOK {
		t.Fatal("submit answered", resp.StatusCode)
	}
	receipt, err := contract.DecodeWorkflowReceiptWire(raw, c)
	if err != nil {
		t.Fatal(err)
	}

	relayDial := func(secret string) (*websocket.Conn, *http.Response, error) {
		refRaw, _ := json.Marshal(contract.HistoryReceiptWire{Version: 1, Receipt: receipt.Receipt, ReceiptDigest: receipt.ReceiptDigest})
		header := http.Header{}
		header.Set("Authorization", registrarRelayScheme+secret)
		header.Set(registrarRelayReferenceHeader, base64.RawURLEncoding.EncodeToString(refRaw))
		dialer := websocket.Dialer{TLSClientConfig: server.Client().Transport.(*http.Transport).TLSClientConfig}
		dialer.HandshakeTimeout = 3 * time.Second
		return dialer.Dial("wss"+strings.TrimPrefix(server.URL, "https")+registrarRelayPath, header)
	}
	requireClosed := func(label string, ws *websocket.Conn) {
		t.Helper()
		if err := ws.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		_, _, err := ws.ReadMessage()
		var timeout net.Error
		if err == nil || (errors.As(err, &timeout) && timeout.Timeout()) {
			t.Fatalf("%s did not close before the read deadline: %v", label, err)
		}
	}

	// A replacement dial with the same credential closes the prior socket.
	ws1, _, err := relayDial(f.secret)
	if err != nil {
		t.Fatal("first dial refused", err)
	}
	defer ws1.Close()
	ws2, _, err := relayDial(f.secret)
	if err != nil {
		t.Fatal("replacement dial refused", err)
	}
	defer ws2.Close()
	requireClosed("replaced socket", ws1)

	// Operator revocation through the admin API drops the open socket.
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	admin := &http.Client{Transport: server.Client().Transport, Jar: jar}
	loginReq, _ := http.NewRequest(http.MethodPost, server.URL+"/admin/api/login", strings.NewReader(`{"password":"fixture"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginResp, err := admin.Do(loginReq)
	if err != nil || loginResp.StatusCode != http.StatusOK {
		t.Fatal("admin login failed", err)
	}
	loginResp.Body.Close()
	expireReq, _ := http.NewRequest(http.MethodPost, server.URL+"/admin/api/nodes/expire", strings.NewReader(`{"node_id":"`+receipt.Receipt.NodeID+`"}`))
	expireReq.Header.Set("Content-Type", "application/json")
	expireResp, err := admin.Do(expireReq)
	if err != nil || expireResp.StatusCode != http.StatusOK {
		t.Fatal("admin expire failed", err)
	}
	expireResp.Body.Close()
	requireClosed("revoked socket", ws2)
	ws, refused, err := relayDial(f.secret)
	if ws != nil {
		ws.Close()
	}
	if refused != nil {
		refused.Body.Close()
	}
	if !errors.Is(err, websocket.ErrBadHandshake) || refused == nil || refused.StatusCode != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 on dial after revocation, got response %v, error %v", refused, err)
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

// Adversarial refusals against the native surface: cross-path scheme
// confusion, malformed wire versions, unknown JSON fields, bad digest
// grammar, unknown digests and unknown attempts. Nothing may mutate the
// store. Runs in a child process for the source TLS root, exactly like
// TestRegistrarNativeJourney.
func TestRegistrarNativeAdversarialRefusals(t *testing.T) {
	if os.Getenv("MNET_NATIVE_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRegistrarNativeAdversarialRefusals$", "-test.v", "-test.timeout=90s")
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
	beginURL := server.URL + registrar.WorkflowPrefix + "begin"
	submitURL := server.URL + registrar.WorkflowPrefix + "submit"
	historyURL := server.URL + registrar.HistoryPath
	mapURL := server.URL + "/api/mnet-node-experimental-v1/map"
	endpointsURL := server.URL + "/api/mnet-node-experimental-v1/endpoints"

	post := func(url, scheme, secret string, raw []byte) int {
		req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
		req.Header.Set("Authorization", scheme+secret)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	marshal := func(v any) []byte {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	validBegin := marshal(contract.WorkflowBeginWire{Version: 1, Request: f.request})
	// A valid begin body with an injected unknown top-level field.
	var beginMap map[string]json.RawMessage
	if json.Unmarshal(validBegin, &beginMap) != nil {
		t.Fatal("begin wire does not round-trip")
	}
	beginMap["bogus"] = json.RawMessage("1")
	unknownFieldBegin := marshal(beginMap)

	unknownDigest := registrarContractDigest(99)
	cases := []struct {
		name   string
		url    string
		scheme string
		secret string
		body   []byte
		want   int
	}{
		// Cross-path scheme confusion: each endpoint refuses a credential
		// scheme that is not its own before any store operation.
		{"begin with history scheme", beginURL, registrar.HistoryScheme, validSecret(), validBegin, http.StatusForbidden},
		{"begin with node credential scheme", beginURL, nativeNodeCredentialScheme, validSecret(), validBegin, http.StatusForbidden},
		{"submit with history scheme", submitURL, registrar.HistoryScheme, validSecret(), marshal(contract.WorkflowSubmitWire{Version: 1}), http.StatusForbidden},
		{"history with workflow scheme", historyURL, registrar.WorkflowScheme, validSecret(), marshal(contract.HistoryRequestWire{Version: 1}), http.StatusForbidden},
		{"history with node credential scheme", historyURL, nativeNodeCredentialScheme, validSecret(), marshal(contract.HistoryRequestWire{Version: 1}), http.StatusForbidden},
		{"map with workflow scheme", mapURL, registrar.WorkflowScheme, validSecret(), marshal(nativeNodeRequest{Version: 1, ReceiptDigest: validSecret()}), http.StatusForbidden},
		{"endpoints with history scheme", endpointsURL, registrar.HistoryScheme, validSecret(), marshal(nativeNodeRequest{Version: 1, ReceiptDigest: validSecret()}), http.StatusForbidden},
		// Well-formed but wrong secret on the right scheme: the workflow
		// surface refuses with 404 (as for wrong proofs), never confirming
		// the endpoint exists.
		{"begin with wrong secret", beginURL, registrar.WorkflowScheme, registrarContractDigest(58), validBegin, http.StatusNotFound},
		// Wire version confusion (right scheme and secret, so the version
		// grammar is what refuses).
		{"begin version 2", beginURL, registrar.WorkflowScheme, f.secret, marshal(contract.WorkflowBeginWire{Version: 2, Request: f.request}), http.StatusBadRequest},
		{"submit version 2", submitURL, registrar.WorkflowScheme, f.secret, marshal(contract.WorkflowSubmitWire{Version: 2}), http.StatusBadRequest},
		{"history version 2", historyURL, registrar.HistoryScheme, f.secret, marshal(contract.HistoryRequestWire{Version: 2}), http.StatusBadRequest},
		{"map version 2", mapURL, nativeNodeCredentialScheme, validSecret(), marshal(nativeNodeRequest{Version: 2, ReceiptDigest: validSecret()}), http.StatusBadRequest},
		// Unknown JSON fields and truncated JSON.
		{"begin unknown field", beginURL, registrar.WorkflowScheme, f.secret, unknownFieldBegin, http.StatusBadRequest},
		{"begin truncated json", beginURL, registrar.WorkflowScheme, f.secret, []byte("{\"version\":1,"), http.StatusBadRequest},
		// Digest grammar and unknown digests on the node credential paths.
		{"map bad digest grammar", mapURL, nativeNodeCredentialScheme, validSecret(), marshal(nativeNodeRequest{Version: 1, ReceiptDigest: "not-a-digest"}), http.StatusBadRequest},
		{"map unknown digest", mapURL, nativeNodeCredentialScheme, validSecret(), marshal(nativeNodeRequest{Version: 1, ReceiptDigest: unknownDigest}), http.StatusForbidden},
		{"endpoints unknown digest", endpointsURL, nativeNodeCredentialScheme, validSecret(), marshal(nativeNodeRequest{Version: 1, ReceiptDigest: unknownDigest, Endpoints: []string{"tcp://127.0.0.1:1"}}), http.StatusForbidden},
		// Unknown submit attempt (digest-shaped IDs, never issued).
		{"submit unknown attempt", submitURL, registrar.WorkflowScheme, f.secret, marshal(contract.WorkflowSubmitWire{Version: 1, AttemptID: registrarContractDigest(70), ChallengeID: registrarContractDigest(71), ResponseMAC: validSecret()}), http.StatusNotFound},
	}

	// Sanity: a valid begin succeeds, so refusals below are attributable to
	// the mutated field, not a broken fixture.
	if got := post(beginURL, registrar.WorkflowScheme, f.secret, validBegin); got != http.StatusOK {
		t.Fatal("valid begin answered", got)
	}
	for _, c := range cases {
		if got := post(c.url, c.scheme, c.secret, c.body); got != c.want {
			t.Fatalf("%s answered %d, want %d", c.name, got, c.want)
		}
	}

	// No refusal may have created a registrar record or node: the one valid
	// begin leaves at most a live attempt, never a commitment.
	if len(f.s.data.Nodes) != 0 || (f.s.data.Registrar != nil && len(f.s.data.Registrar.Records) != 0) {
		t.Fatal("refused requests mutated the store")
	}
}
