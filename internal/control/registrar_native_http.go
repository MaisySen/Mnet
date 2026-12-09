package control

// Inner purpose handlers for the native registrar transport. Mounted behind
// the finite development ingress (registrar_ingress.go), which enforces TLS,
// POST-only, exact header grammar, body bounds and finite budget; these
// handlers strict-decode the purpose wire and run the owning Store operations.
// Without operator-installed workflow configuration the Store operations
// refuse and every path answers 404: the surface is off unless the operator
// opts in. Refusals never distinguish absent config from bad proof.

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	contract "fintex.au/mnet/internal/enrollmentcontract"
	registrar "fintex.au/mnet/internal/enrollmentregistrar"
)

// Unlocked accessor for the purpose handlers; begin/submit/history retake the
// Store lock themselves. The returned owner is used for local config only.
func (s *Store) registrarWorkflowOwner() (*registrarEnrollmentOwner, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.registrarWorkflowLocked()
}

// Server-side credential reference lookup by receipt digest. The reference is
// built exclusively from the owning record, never from wire fields; the full
// equality check still runs inside authorizeRegistrarCredential.
func (s *Store) registrarCredentialReferenceForDigest(digest string) (registrarCredentialReference, error) {
	var empty registrarCredentialReference
	if !registrarDigest(digest) {
		return empty, ErrUnauthorized
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.healthLocked(); err != nil {
		return empty, err
	}
	if s.data.Registrar == nil || s.data.Registrar.Version != 2 {
		return empty, ErrUnauthorized
	}
	for _, r := range s.data.Registrar.Records {
		if r == nil || r.ReceiptEncodingVersion != 2 || r.Consumption == nil || r.ReceiptDigest != digest {
			continue
		}
		return registrarCredentialReference{NodeID: r.NodeID, NetworkID: r.NetworkID, DevicePublicKey: r.DevicePublicKey, Scope: r.Scope, ReceiptID: r.ReceiptID, ReceiptDigest: r.ReceiptDigest, DescriptorDigest: r.DescriptorDigest, TranscriptDigest: r.Consumption.TranscriptDigest}, nil
	}
	return empty, ErrUnauthorized
}

func writeNativeRefusal(w http.ResponseWriter, status int) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, "{}\n")
}

// Exact response grammar the native clients accept: one Content-Type
// application/json, one Cache-Control no-store, bounded explicit length.
func writeNativeWire(w http.ResponseWriter, v any) {
	raw, err := json.Marshal(v)
	if err != nil || len(raw) > contract.ProofWireMaxBytes {
		writeNativeRefusal(w, http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func nativeSecret(w http.ResponseWriter, r *http.Request, scheme string) (string, bool) {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, scheme) {
		writeNativeRefusal(w, http.StatusForbidden)
		return "", false
	}
	secret := strings.TrimPrefix(auth, scheme)
	if !registrarCredentialSecret(secret) {
		writeNativeRefusal(w, http.StatusForbidden)
		return "", false
	}
	return secret, true
}

func readNativeBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, contract.ProofWireMaxBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > contract.ProofWireMaxBytes {
		writeNativeRefusal(w, http.StatusBadRequest)
		return nil, false
	}
	return raw, true
}

func (s *Server) handleNativeWorkflowBegin(w http.ResponseWriter, r *http.Request) {
	secret, ok := nativeSecret(w, r, registrar.WorkflowScheme)
	if !ok {
		return
	}
	raw, ok := readNativeBody(w, r)
	if !ok {
		return
	}
	o, err := s.store.registrarWorkflowOwner()
	if err != nil {
		writeNativeRefusal(w, http.StatusNotFound)
		return
	}
	req, err := contract.DecodeWorkflowBeginWire(raw, o.config.Policy.ServiceID)
	if err != nil {
		writeNativeRefusal(w, http.StatusBadRequest)
		return
	}
	c, err := s.store.beginRegistrarEnrollment(r.Context(), req.Request, secret)
	if err != nil {
		writeNativeRefusal(w, http.StatusNotFound)
		return
	}
	writeNativeWire(w, contract.ChallengeWire{Version: 4, Challenge: c})
}

func (s *Server) handleNativeWorkflowSubmit(w http.ResponseWriter, r *http.Request) {
	secret, ok := nativeSecret(w, r, registrar.WorkflowScheme)
	if !ok {
		return
	}
	raw, ok := readNativeBody(w, r)
	if !ok {
		return
	}
	req, err := contract.DecodeWorkflowSubmitWire(raw)
	if err != nil {
		writeNativeRefusal(w, http.StatusBadRequest)
		return
	}
	mac, _ := base64.RawURLEncoding.Strict().DecodeString(req.ResponseMAC)
	var response [32]byte
	copy(response[:], mac)
	result, err := s.store.submitRegistrarEnrollment(r.Context(), req.AttemptID, req.ChallengeID, secret, response)
	if err != nil {
		writeNativeRefusal(w, http.StatusNotFound)
		return
	}
	writeNativeWire(w, contract.WorkflowReceiptWire{Version: 1, Receipt: result.History.Receipt, ReceiptDigest: result.History.Digest, ConfirmationMAC: base64.RawURLEncoding.EncodeToString(result.Confirmation[:])})
}

func (s *Server) handleNativeHistoryReceipt(w http.ResponseWriter, r *http.Request) {
	secret, ok := nativeSecret(w, r, registrar.HistoryScheme)
	if !ok {
		return
	}
	raw, ok := readNativeBody(w, r)
	if !ok {
		return
	}
	req, err := contract.DecodeHistoryRequestWire(raw)
	if err != nil {
		writeNativeRefusal(w, http.StatusBadRequest)
		return
	}
	h, err := s.store.registrarHistoricalReceipt(req.Challenge, secret)
	if err != nil {
		writeNativeRefusal(w, http.StatusNotFound)
		return
	}
	writeNativeWire(w, contract.HistoryReceiptWire{Version: 1, Receipt: h.Receipt, ReceiptDigest: h.Digest})
}

// Wire shapes mirror internal/controlclient/registrar.go exactly; the server
// strict-decodes into its own copy and builds authority from owned records.
type nativeNodeRequest struct {
	Version       int                `json:"version"`
	Receipt       contract.ReceiptV2 `json:"receipt"`
	ReceiptDigest string             `json:"receipt_digest"`
	Endpoints     []string           `json:"endpoints"`
}
type nativeMapResponse struct {
	Version       int    `json:"version"`
	ReceiptDigest string `json:"receipt_digest"`
	Map           any    `json:"map"`
}
type nativeEndpointsResponse struct {
	Version       int    `json:"version"`
	ReceiptDigest string `json:"receipt_digest"`
	Updated       bool   `json:"updated"`
}

func decodeNativeNodeRequest(w http.ResponseWriter, r *http.Request) (nativeNodeRequest, bool) {
	var req nativeNodeRequest
	raw, ok := readNativeBody(w, r)
	if !ok {
		return req, false
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil || req.Version != 1 || !registrarDigest(req.ReceiptDigest) {
		writeNativeRefusal(w, http.StatusBadRequest)
		return req, false
	}
	return req, true
}

const nativeNodeCredentialScheme = "Mnet-Node-Credential-V1 "

func (s *Server) nativeNodeAuth(w http.ResponseWriter, r *http.Request) (nativeNodeRequest, registrarCredentialReference, string, bool) {
	var req nativeNodeRequest
	var ref registrarCredentialReference
	secret, ok := nativeSecret(w, r, nativeNodeCredentialScheme)
	if !ok {
		return req, ref, "", false
	}
	req, ok = decodeNativeNodeRequest(w, r)
	if !ok {
		return req, ref, "", false
	}
	ref, err := s.store.registrarCredentialReferenceForDigest(req.ReceiptDigest)
	if err != nil {
		writeNativeRefusal(w, http.StatusForbidden)
		return req, ref, "", false
	}
	return req, ref, secret, true
}

func (s *Server) handleNativeNodeMap(w http.ResponseWriter, r *http.Request) {
	req, ref, secret, ok := s.nativeNodeAuth(w, r)
	if !ok {
		return
	}
	m, err := s.store.registrarCredentialMap(ref, secret)
	if err != nil {
		writeNativeRefusal(w, http.StatusForbidden)
		return
	}
	writeNativeWire(w, nativeMapResponse{Version: 1, ReceiptDigest: req.ReceiptDigest, Map: m})
}

func (s *Server) handleNativeNodeEndpoints(w http.ResponseWriter, r *http.Request) {
	req, ref, secret, ok := s.nativeNodeAuth(w, r)
	if !ok {
		return
	}
	if err := s.store.setRegistrarCredentialEndpoints(ref, secret, req.Endpoints); err != nil {
		writeNativeRefusal(w, http.StatusForbidden)
		return
	}
	writeNativeWire(w, nativeEndpointsResponse{Version: 1, ReceiptDigest: req.ReceiptDigest, Updated: true})
}

// registrarNativeLimits are the finite budget for the development ingress.
// State size tracks the largest policy ceiling the Store accepts; the ingress
// re-bounds against the actual file on every request.
var registrarNativeLimits = registrarIngressLimits{MaxRequests: 4096, MaxConcurrent: 4, MaxBodyBytes: contract.ProofWireMaxBytes, MaxStateBytes: 16 << 20, MaxEntries: 4096, Timeout: 10 * time.Second}

// registrarNativeHandler lazily installs the one-per-Store-lifecycle ingress
// over the purpose mux. Nil means unavailable; callers answer 404.
func (s *Server) registrarNativeHandler() http.Handler {
	s.registrarNativeOnce.Do(func() {
		inner := http.NewServeMux()
		inner.HandleFunc(registrar.WorkflowPrefix+"begin", s.handleNativeWorkflowBegin)
		inner.HandleFunc(registrar.WorkflowPrefix+"submit", s.handleNativeWorkflowSubmit)
		inner.HandleFunc(registrar.HistoryPath, s.handleNativeHistoryReceipt)
		inner.HandleFunc("/api/mnet-node-experimental-v1/map", s.handleNativeNodeMap)
		inner.HandleFunc("/api/mnet-node-experimental-v1/endpoints", s.handleNativeNodeEndpoints)
		g, err := s.store.newRegistrarDevelopmentIngress(registrarNativeLimits, inner)
		if err != nil {
			return
		}
		s.registrarNative = g
		if s.hub != nil {
			// Bounded native relay on the same finite ingress budget.
			if relayHandler, err := s.store.newRegistrarDevelopmentRelayIngress(g, s.hub, 256); err == nil {
				s.registrarNativeRelay = relayHandler
			}
		}
	})
	return s.registrarNative
}

func (s *Server) serveRegistrarNative(w http.ResponseWriter, r *http.Request) {
	if h := s.registrarNativeHandler(); h != nil {
		h.ServeHTTP(w, r)
		return
	}
	writeNativeRefusal(w, http.StatusNotFound)
}

func (s *Server) serveRegistrarNativeRelay(w http.ResponseWriter, r *http.Request) {
	if s.registrarNativeHandler() != nil && s.registrarNativeRelay != nil {
		s.registrarNativeRelay.ServeHTTP(w, r)
		return
	}
	writeNativeRefusal(w, http.StatusNotFound)
}
