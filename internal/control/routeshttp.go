package control

import (
	"encoding/json"
	"errors"
	"net/http"
)

// handleAdminNodeRoutes approves one route a device advertises, or stops
// sharing it: POST {node_id, route, approve}. All three are required. Until
// the owner approves a route no other device is told about it.
func (s *Server) handleAdminNodeRoutes(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	var body struct {
		NodeID  string
		Route   string
		Approve bool
	}
	err := decodeStrictObject(json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)), map[string]any{
		"node_id": &body.NodeID, "route": &body.Route, "approve": &body.Approve,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid request. Send node_id, route and approve (true or false) only.")
		return
	}
	if err := s.store.SetRouteApproval(body.NodeID, body.Route, body.Approve); err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, ErrNotFound) {
			code = http.StatusNotFound
		}
		writeStoreErr(w, "approve route", err, code)
		return
	}
	event := "route_stop"
	if body.Approve {
		event = "route_approve"
	}
	s.audit(r, event, "admin", body.NodeID+" "+body.Route, true)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
