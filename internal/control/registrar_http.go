package control

// Registrar enrollment HTTP routes. Off unless the operator-installed
// development workflow configuration exists and validates (absent or invalid
// config answers 404, the same off-by-default philosophy as the Multies
// bridge flag). Native clients only: cookies and Origin are refused, matching
// the bridge token/check routes. Bodies are bounded far below readJSON's
// default; the workflow re-validates shape, descriptor and policy itself.
// Secrets (the per-attempt bootstrap credential) travel only in a header and
// are never audited, logged or returned.

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"

	contract "fintex.au/mnet/internal/enrollmentcontract"
)

const registrarMaxBodyBytes = 16384

var errRegistrarRouteUnavailable = errors.New("registrar enrollment unavailable")

type registrarSubmitWire struct {
	AttemptID   string `json:"attempt_id"`
	ChallengeID string `json:"challenge_id"`
	ResponseMAC string `json:"response_mac"`
}

type registrarSubmitReply struct {
	Receipt       contract.ReceiptV2 `json:"receipt"`
	ReceiptDigest string             `json:"receipt_digest"`
	Confirmation  string             `json:"confirmation"`
}

// registrarRouteRefused reports whether this request may use registrar routes
// at all: POST only, native only.
func registrarRouteRefused(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST only")
		return true
	}
	if r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" {
		writeErr(w, http.StatusForbidden, "registrar enrollment is unavailable")
		return true
	}
	return false
}

func readRegistrarBody(w http.ResponseWriter, r *http.Request, v any) bool {
	defer r.Body.Close()
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, registrarMaxBodyBytes))
	if err := d.Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request")
		return false
	}
	if d.More() {
		writeErr(w, http.StatusBadRequest, "invalid request")
		return false
	}
	return true
}

func (s *Server) handleRegistrarEnrollmentBegin(w http.ResponseWriter, r *http.Request) {
	if registrarRouteRefused(w, r) {
		return
	}
	var req contract.SourceReserveRequest
	if !readRegistrarBody(w, r, &req) {
		return
	}
	secret := r.Header.Get("X-Registrar-Bootstrap")
	challenge, err := s.store.beginRegistrarEnrollment(r.Context(), req, secret)
	if err != nil {
		s.audit(r, "registrar-enroll-begin", req.Launch.AttemptID, "refused", false)
		writeErr(w, http.StatusNotFound, errRegistrarRouteUnavailable.Error())
		return
	}
	s.audit(r, "registrar-enroll-begin", req.Launch.AttemptID, "challenge", true)
	writeJSON(w, http.StatusOK, struct {
		Challenge contract.Challenge `json:"challenge"`
	}{Challenge: challenge})
}

func (s *Server) handleRegistrarEnrollmentSubmit(w http.ResponseWriter, r *http.Request) {
	if registrarRouteRefused(w, r) {
		return
	}
	var req registrarSubmitWire
	if !readRegistrarBody(w, r, &req) {
		return
	}
	mac, err := base64.RawURLEncoding.Strict().DecodeString(req.ResponseMAC)
	if err != nil || len(mac) != 32 {
		writeErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	var response [32]byte
	if subtle.ConstantTimeCompare(mac, response[:]) == 1 {
		// An all-zero MAC is never a valid proof response.
		writeErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	copy(response[:], mac)
	secret := r.Header.Get("X-Registrar-Bootstrap")
	result, err := s.store.submitRegistrarEnrollment(r.Context(), req.AttemptID, req.ChallengeID, secret, response)
	if err != nil {
		s.audit(r, "registrar-enroll-submit", req.AttemptID, "refused", false)
		writeErr(w, http.StatusNotFound, errRegistrarRouteUnavailable.Error())
		return
	}
	s.audit(r, "registrar-enroll-submit", req.AttemptID, "enrolled", true)
	writeJSON(w, http.StatusOK, registrarSubmitReply{
		Receipt:       result.History.Receipt,
		ReceiptDigest: result.History.Digest,
		Confirmation:  base64.RawURLEncoding.EncodeToString(result.Confirmation[:]),
	})
}
