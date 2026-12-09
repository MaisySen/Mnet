package control

// Installed-binary journey: the REAL mnet-control binary runs as a subprocess
// behind a local TLS-terminating reverse proxy (the binary itself serves
// plain HTTP; the native ingress requires genuine TLS, which the proxy
// provides end-to-end on loopback). The Multies enrollment service remains
// the in-process fixture stand-in - this test is fixture-only on the source
// side and installed-binary on the control side. No real Multies, no device.
//
// Skips unless MNET_CONTROL_BINARY points at a built cmd/mnet-control.

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	config "fintex.au/mnet/internal/enrollmentconfig"
	contract "fintex.au/mnet/internal/enrollmentcontract"
	proof "fintex.au/mnet/internal/enrollmentproof"
	registrar "fintex.au/mnet/internal/enrollmentregistrar"
)

// selfSignedLoopback issues a disposable self-signed certificate for literal
// 127.0.0.1 and returns its PEM pair plus a pool that trusts exactly it.
func selfSignedLoopback(t *testing.T) (certPEM, keyPEM []byte, pool *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		t.Fatal(err)
	}
	template := x509.Certificate{SerialNumber: serial, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	pool = x509.NewCertPool()
	pool.AddCert(&x509.Certificate{})
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool = x509.NewCertPool()
	pool.AddCert(ca)
	return certPEM, keyPEM, pool
}

// installedControl runs the REAL mnet-control binary over its own TLS listener
// on loopback (the native ingress requires genuine TLS; no plaintext proxy hop
// is accepted by design). The client verifies the disposable certificate
// properly - no InsecureSkipVerify.
func installedControl(t *testing.T, dataPath string) (url string, client *http.Client, stop func()) {
	t.Helper()
	binary := os.Getenv("MNET_CONTROL_BINARY")
	if binary == "" {
		t.Skip("MNET_CONTROL_BINARY not set; build cmd/mnet-control and rerun")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()

	certPEM, keyPEM, pool := selfSignedLoopback(t)
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binary, "-listen", fmt.Sprintf("127.0.0.1:%d", port), "-data", dataPath, "-admin-password", "fixture-admin", "-default-network", "development", "-tls-cert", certPath, "-tls-key", keyPath, "-base-url", fmt.Sprintf("https://127.0.0.1:%d", port))
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
	client = &http.Client{Transport: transport}
	url = fmt.Sprintf("https://127.0.0.1:%d", port)

	deadline := time.Now().Add(15 * time.Second)
	for {
		resp, err := client.Get(url + "/healthz")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			t.Fatal("installed control never became ready", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return url, client, func() { cmd.Process.Kill(); cmd.Wait() }
}

// readInstalledNetwork returns the ID of the single default network the
// binary created in its state file.
func readInstalledNetwork(t *testing.T, dataPath string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		raw, err := os.ReadFile(dataPath)
		if err == nil {
			var state struct {
				Networks map[string]struct {
					ID string `json:"id"`
				} `json:"networks"`
			}
			if json.Unmarshal(raw, &state) == nil && len(state.Networks) == 1 {
				for id := range state.Networks {
					return id
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("installed control state has no default network")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestInstalledControlNativeJourney(t *testing.T) {
	binary := os.Getenv("MNET_CONTROL_BINARY")
	if binary == "" {
		t.Skip("MNET_CONTROL_BINARY not set; build cmd/mnet-control and rerun")
	}

	// Fixture source service (stand-in for Multies), trusted by the binary
	// through SSL_CERT_FILE set before the binary starts.
	var active atomic.Value
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { active.Load().(http.HandlerFunc)(w, r) }))
	defer source.Close()
	root := filepath.Join(t.TempDir(), "fixture.pem")
	if err := os.WriteFile(root, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: source.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", root)
	t.Setenv("SSL_CERT_DIR", t.TempDir())

	dataPath := filepath.Join(t.TempDir(), "control.json")
	url, client, stop := installedControl(t, dataPath)
	defer stop()
	networkID := readInstalledNetwork(t, dataPath)

	// Operator-installed workflow + sources config next to the binary's state
	// file, mirroring newWorkflowFixture but for the external store.
	c, req, observed := storeSourceFixture(t, source.URL)
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var private [32]byte
	copy(private[:], key.Bytes())
	secret := registrarContractDigest(57)
	sum := sha256.Sum256([]byte(secret))
	req.Launch.DevicePublicKey = base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
	req.Launch.CredentialDigest = base64.RawURLEncoding.EncodeToString(sum[:])
	req.Mapping.NetworkID = networkID
	c.Sources[0].Allowed = []contract.SourceMapping{req.Mapping}
	rawSources, _ := json.Marshal(c)
	if err := os.WriteFile(dataPath+".registrar-sources-v1.json", rawSources, 0600); err != nil {
		t.Fatal(err)
	}
	m := req.Mapping
	p := observed.Provenance
	policy := registrarWorkflowConfig{Version: 1, Mode: "development", Revision: "installed-fixture-r1", SourceID: "fixture", Policy: config.LocalConfigV2{Version: 2, Revision: m.MappingRevision, SourceOrigin: source.URL, PrincipalAuthority: p.PrincipalAuthority, PrincipalNamespace: p.PrincipalNamespace, IssuerLabel: m.Issuer, RegistrarOrigin: m.RegistrarOrigin, Audience: m.Audience, ServiceID: c.Sources[0].ServiceID, Bindings: []config.LocalBindingV2{{WorkspaceID: m.WorkspaceID, NetworkID: m.NetworkID, PrincipalIDs: []string{p.PrincipalID}}}}, ChallengeMS: 10000, MaxLeaseMS: 15000, MaxObservationAgeMS: 20000, ClockUncertaintyMS: 1, MaxLivePerPrincipal: 4, MaxProofAttempts: 4, MaxLive: 4, MaxAttempts: 8, MaxRecords: 8, MaxStateBytes: 1024 * 1024}
	rawPolicy, _ := json.Marshal(policy)
	if err := os.WriteFile(dataPath+".registrar-workflow-v1.json", rawPolicy, 0600); err != nil {
		t.Fatal(err)
	}
	observed.Deadline = time.Now().Add(25 * time.Second).UTC().Format("2006-01-02T15:04:05.000Z")
	observed.Launch = req.Launch
	observed.Mapping = req.Mapping
	observed.DescriptorDigest, _ = contract.ServiceReserveDescriptorDigest(req, policy.Policy.ServiceID)
	active.Store(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/mnet-enrollment-service-v1/reserve-evidence-v2" || r.Header.Get("Authorization") != "Bearer fixture-key."+base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{19}, 32)) {
			w.WriteHeader(403)
			return
		}
		var got contract.SourceReserveRequest
		if json.NewDecoder(r.Body).Decode(&got) != nil || got != req {
			w.WriteHeader(400)
			return
		}
		out := observed
		out.CheckedAt = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(out)
	}))

	post := func(path, scheme, auth string, body any) (*http.Response, []byte) {
		rawBody, _ := json.Marshal(body)
		request, _ := http.NewRequest(http.MethodPost, url+path, bytes.NewReader(rawBody))
		if scheme != "" {
			request.Header.Set("Authorization", scheme+auth)
		}
		request.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		buf.ReadFrom(resp.Body)
		return resp, buf.Bytes()
	}

	// Begin through the installed binary.
	resp, raw := post(registrar.WorkflowPrefix+"begin", registrar.WorkflowScheme, secret, contract.WorkflowBeginWire{Version: 1, Request: req})
	if resp.StatusCode != http.StatusOK {
		t.Fatal("installed begin answered", resp.StatusCode, string(raw))
	}
	challenge, err := contract.DecodeChallengeWire(raw)
	if err != nil {
		t.Fatal(err)
	}
	n, err := proof.Respond(private, challenge, challenge.Binding, time.Now(), time.Duration(policy.ChallengeMS)*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	response, err := n.Response(time.Now())
	if err != nil {
		t.Fatal(err)
	}

	// Wrong proof refused; right proof enrolls.
	wrong := response
	wrong[0] ^= 1
	submit := func(mac [32]byte) (*http.Response, []byte) {
		return post(registrar.WorkflowPrefix+"submit", registrar.WorkflowScheme, secret, contract.WorkflowSubmitWire{Version: 1, AttemptID: challenge.Binding.AttemptID, ChallengeID: challenge.ID, ResponseMAC: base64.RawURLEncoding.EncodeToString(mac[:])})
	}
	resp, _ = submit(wrong)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatal("installed wrong proof answered", resp.StatusCode)
	}
	resp, raw = submit(response)
	if resp.StatusCode != http.StatusOK {
		t.Fatal("installed submit answered", resp.StatusCode)
	}
	receipt, err := contract.DecodeWorkflowReceiptWire(raw, challenge)
	if err != nil {
		t.Fatal(err)
	}
	confirmation, _ := base64.RawURLEncoding.Strict().DecodeString(receipt.ConfirmationMAC)
	var confirm [32]byte
	copy(confirm[:], confirmation)
	if n.Confirm(confirm, time.Now()) != nil {
		t.Fatal("installed confirmation does not verify")
	}

	// History and node map through the installed binary.
	resp, raw = post(registrar.HistoryPath, registrar.HistoryScheme, secret, contract.HistoryRequestWire{Version: 1, Challenge: challenge})
	if resp.StatusCode != http.StatusOK {
		t.Fatal("installed history answered", resp.StatusCode)
	}
	hist, err := contract.DecodeHistoryReceiptWire(raw, challenge)
	if err != nil || hist.Receipt != receipt.Receipt {
		t.Fatal("installed history disagrees")
	}
	nodeBody := nativeNodeRequest{Version: 1, Receipt: receipt.Receipt, ReceiptDigest: receipt.ReceiptDigest}
	resp, raw = post("/api/mnet-node-experimental-v1/map", nativeNodeCredentialScheme, secret, nodeBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatal("installed map answered", resp.StatusCode)
	}

	// The committed record exists in the binary's own state file.
	stateRaw, err := os.ReadFile(dataPath)
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Registrar struct {
			Records map[string]struct {
				Phase  string `json:"phase"`
				NodeID string `json:"node_id"`
			} `json:"records"`
		} `json:"registrar_state"`
	}
	if json.Unmarshal(stateRaw, &state) != nil || len(state.Registrar.Records) != 1 {
		t.Fatal("installed state missing the committed registrar record")
	}
	for _, r := range state.Registrar.Records {
		if r.Phase != "active" || r.NodeID != receipt.Receipt.NodeID {
			t.Fatal("installed record mismatch")
		}
	}

	// Operator revocation through the installed binary's admin API, then the
	// native credential is denied and the record stays revoked on disk.
	// Admin calls use a SEPARATE client: the native ingress refuses any request
	// carrying a Cookie header by design, so the native client must stay
	// cookie-free.
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	admin := &http.Client{Transport: client.Transport, Jar: jar}
	loginBody, _ := json.Marshal(map[string]string{"password": "fixture-admin"})
	loginReq, _ := http.NewRequest(http.MethodPost, url+"/admin/api/login", bytes.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginResp, err := admin.Do(loginReq)
	if err != nil || loginResp.StatusCode != http.StatusOK {
		t.Fatal("installed admin login failed", err)
	}
	loginResp.Body.Close()
	expireBody, _ := json.Marshal(map[string]string{"node_id": receipt.Receipt.NodeID})
	expireReq, _ := http.NewRequest(http.MethodPost, url+"/admin/api/nodes/expire", bytes.NewReader(expireBody))
	expireReq.Header.Set("Content-Type", "application/json")
	expireResp, err := admin.Do(expireReq)
	if err != nil {
		t.Fatal(err)
	}
	expireResp.Body.Close()
	if expireResp.StatusCode != http.StatusOK {
		t.Fatal("installed expire answered", expireResp.StatusCode)
	}
	resp, _ = post("/api/mnet-node-experimental-v1/map", nativeNodeCredentialScheme, secret, nodeBody)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatal("installed map after revocation answered", resp.StatusCode)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		stateRaw, _ := os.ReadFile(dataPath)
		var revoked struct {
			Registrar struct {
				Records map[string]struct {
					Phase string `json:"phase"`
				} `json:"records"`
			} `json:"registrar_state"`
		}
		if json.Unmarshal(stateRaw, &revoked) == nil && len(revoked.Registrar.Records) == 1 {
			ok := true
			for _, r := range revoked.Registrar.Records {
				ok = ok && r.Phase == "revoked"
			}
			if ok {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("revocation not durable in installed state")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
