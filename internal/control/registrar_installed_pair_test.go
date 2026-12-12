package control

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	config "fintex.au/mnet/internal/enrollmentconfig"
	contract "fintex.au/mnet/internal/enrollmentcontract"
	registrar "fintex.au/mnet/internal/enrollmentregistrar"
)

// TestInstalledControlAndSetupFixture runs both installed binaries. Only the
// source service and approval decision are simulated; its outputs carry no
// authority outside this test. All traffic stays on loopback.
func TestInstalledControlAndSetupFixture(t *testing.T) {
	setup := os.Getenv("MNET_DEVELOPMENT_SETUP_BINARY")
	if setup == "" || os.Getenv("MNET_CONTROL_BINARY") == "" {
		t.Skip("both installed binary paths are required")
	}
	var handler atomic.Pointer[http.HandlerFunc]
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := handler.Load()
		if h == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		(*h).ServeHTTP(w, r)
	}))
	t.Cleanup(source.Close)
	sourcePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: source.Certificate().Raw})
	certFile := filepath.Join(t.TempDir(), "loopback-roots.pem")
	if err := os.WriteFile(certFile, sourcePEM, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", certFile)
	t.Setenv("SSL_CERT_DIR", t.TempDir())

	controlState := filepath.Join(t.TempDir(), "control.json")
	controlURL, client, stop := installedControl(t, controlState)
	defer stop()
	health, err := client.Get(controlURL + "/healthz")
	if err != nil {
		t.Fatal("fixture control did not answer its TLS health probe")
	}
	health.Body.Close()
	if health.StatusCode != http.StatusOK || health.TLS == nil || len(health.TLS.PeerCertificates) != 1 {
		t.Fatal("fixture control did not present its expected TLS certificate")
	}
	controlPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: health.TLS.PeerCertificates[0].Raw})
	if err := os.WriteFile(certFile, append(sourcePEM, controlPEM...), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, example, reserve := storeSourceFixture(t, source.URL)
	mapping := example.Mapping
	mapping.NetworkID = readInstalledNetwork(t, controlState)
	mapping.RegistrarOrigin = controlURL
	cfg.Sources[0].RegistrarOrigin = controlURL
	cfg.Sources[0].Allowed = []contract.SourceMapping{mapping}
	prov := reserve.Provenance
	policy := config.LocalConfigV2{
		Version: 2, Revision: mapping.MappingRevision, SourceOrigin: source.URL,
		PrincipalAuthority: prov.PrincipalAuthority, PrincipalNamespace: prov.PrincipalNamespace,
		IssuerLabel: mapping.Issuer, RegistrarOrigin: controlURL, Audience: mapping.Audience,
		ServiceID: reserve.ServiceID,
		Bindings:  []config.LocalBindingV2{{WorkspaceID: mapping.WorkspaceID, NetworkID: mapping.NetworkID, PrincipalIDs: []string{prov.PrincipalID}}},
	}
	limits := registrar.WorkflowLimits{Timeout: 3 * time.Second, MaxChallengeLifetime: 10 * time.Second, MaxReserveLifetime: time.Minute, Timing: contract.FixtureTiming{MaxObservationAgeMS: 20000, MaxLeaseMS: 15000, ClockUncertaintyMS: 1}}
	workflow := registrarWorkflowConfig{Version: 1, Mode: "development", Revision: "installed-pair-fixture-r1", SourceID: "fixture", Policy: policy, ChallengeMS: 10000, MaxLeaseMS: 15000, MaxObservationAgeMS: 20000, ClockUncertaintyMS: 1, MaxLivePerPrincipal: 4, MaxProofAttempts: 4, MaxLive: 4, MaxAttempts: 8, MaxRecords: 8, MaxStateBytes: 1024 * 1024}
	writeJSON := func(path string, value interface{}) {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeJSON(controlState+".registrar-sources-v1.json", cfg)
	writeJSON(controlState+".registrar-workflow-v1.json", workflow)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "DISPOSABLE-MNET-SETUP"), []byte("mnet-disposable-enrollment-v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	writeJSON(filepath.Join(root, "enrollment-policy-v2.json"), policy)
	writeJSON(filepath.Join(root, "workflow-limits.json"), limits)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, setup, "--disposable-root", root)
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	defer func() {
		if !waited {
			cancel()
			_ = cmd.Wait()
		}
	}()
	dec := json.NewDecoder(output)
	var first struct {
		Stage  string                `json:"stage"`
		Launch contract.SourceLaunch `json:"launch"`
	}
	if err := dec.Decode(&first); err != nil || first.Stage != "waiting-for-browser" || first.Launch.AttemptID == "" {
		t.Fatal("installed setup did not emit a fixture launch")
	}
	launch := first.Launch
	code := registrarContractDigest(89)
	var exchanges, reserves atomic.Int32
	send := func(w http.ResponseWriter, value interface{}) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(value)
	}
	date := func(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000Z") }
	serve := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/api/mnet-enrollment-v1/exchange-v2":
			var in struct {
				contract.SourceLaunch
				Code     string `json:"code"`
				Verifier string `json:"verifier"`
			}
			if exchanges.Add(1) != 1 || d.Decode(&in) != nil || in.SourceLaunch != launch || in.Code != code {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			sum := sha256.Sum256([]byte(in.Verifier))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != launch.Challenge {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			send(w, contract.SourceExchange{ResponseVersion: 2, Provenance: prov, Launch: launch, Ticket: example.Ticket, ID: example.HandoffID, ExpiresAt: date(time.Now().Add(30 * time.Second)), Mapping: mapping, Purpose: "mnet-enrollment"})
		case "/api/mnet-enrollment-service-v1/reserve-evidence-v2":
			var in contract.SourceReserveRequest
			if reserves.Add(1) != 1 || exchanges.Load() != 1 || r.Header.Get("Authorization") != "Bearer "+cfg.Sources[0].KeyID+"."+cfg.Sources[0].Secret || d.Decode(&in) != nil || in.Launch != launch || in.Ticket != example.Ticket || in.HandoffID != example.HandoffID || in.Mapping != mapping {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			digest, err := contract.ServiceReserveDescriptorDigest(in, reserve.ServiceID)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			out := reserve
			out.Launch, out.Mapping, out.ReserveID, out.DescriptorDigest = launch, mapping, in.ReserveID, digest
			now := time.Now()
			out.CheckedAt, out.Deadline = date(now), date(now.Add(25*time.Second))
			send(w, out)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	handler.Store(&serve)

	callback, err := url.Parse(launch.RedirectURI)
	if err != nil || callback.Scheme != "http" || callback.Hostname() != "127.0.0.1" || callback.Port() == "" || callback.User != nil || callback.Path != "/mnet/enrollment/callback" {
		t.Fatal("setup did not provide a loopback fixture callback")
	}
	callback.RawQuery = url.Values{"state": {launch.State}, "attemptId": {launch.AttemptID}, "code": {code}}.Encode()
	callbackClient := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := callbackClient.Get(callback.String())
	if err != nil {
		t.Fatal("fixture callback failed") // URL contains private inputs.
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatal("fixture callback returned", resp.StatusCode)
	}

	var result struct {
		Stage  string `json:"stage"`
		Result struct {
			Receipt                                                                  contract.WorkflowReceiptWire
			NativeOwnedKeyConfirmed, NativeProofStateUnchanged, NativeStateFinalized bool
		} `json:"result"`
	}
	if err := dec.Decode(&result); err != nil || result.Stage != "checking-device-proof" {
		t.Fatal("setup did not reach proof check")
	}
	if err := dec.Decode(&result); err != nil {
		t.Fatalf("setup did not emit completed enrollment (exchange requests: %d; reserve requests: %d)", exchanges.Load(), reserves.Load())
	}
	err = cmd.Wait()
	waited = true
	if err != nil || diagnostics.Len() != 0 || result.Stage != "joined-not-connected" || !result.Result.NativeOwnedKeyConfirmed || !result.Result.NativeProofStateUnchanged || !result.Result.NativeStateFinalized || exchanges.Load() != 1 || reserves.Load() != 1 {
		t.Fatal("installed setup did not finish with exactly one confirmed fixture enrollment")
	}
	receipt := result.Result.Receipt
	if receipt.Receipt.NodeID == "" || receipt.Receipt.NetworkID != mapping.NetworkID || receipt.Receipt.AttemptID != launch.AttemptID || receipt.ReceiptDigest == "" {
		t.Fatal("receipt did not bind the same setup attempt and network")
	}
	native, err := os.ReadFile(filepath.Join(root, "native", "state.json"))
	if err != nil {
		t.Fatal("setup native state not saved")
	}
	var saved struct {
		Native    string `json:"native_enrollment_v1"`
		NodeToken string `json:"node_token"`
	}
	if json.Unmarshal(native, &saved) != nil || saved.Native == "" || saved.NodeToken != "" || !strings.Contains(saved.Native, receipt.ReceiptDigest) {
		t.Fatal("setup persisted no matching native credential or used a legacy token")
	}
}
