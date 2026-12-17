package control

// The routes about device permissions: Multies saying what changed, and a
// device asking about or changing what it shares. A device's request goes to
// Multies, which decides; this server only adds who is asking.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/multies"
	"fintex.au/mnet/internal/netmap"
)

const (
	// sharingPerMinute and sharingBurst cap one device's requests.
	sharingPerMinute = 60
	sharingBurst     = 10
	// deviceCallsPerMinute and deviceCallBurst cap the calls of all devices
	// together to Multies' service/device. They are apart from every other
	// budget, so no device can starve the minute check. fairBudget divides
	// them between workspaces and people.
	deviceCallsPerMinute = 240
	deviceCallBurst      = 60
	// maxSharingBody bounds one notice from Multies: the same as an answer
	// about as many enrollments.
	maxSharingBody = 8 << 20
)

// Sentences a device's app may show.
const (
	sharingUnreachable = "Can't reach Multies right now. Try again."
	// For a Multies from before permissions: it has no such route, and
	// answers 404 for nothing else. The app knows this sentence, and the
	// status, from a control server without the route.
	sharingNotYet     = "Not available yet. Try again later."
	sharingBusy       = "Too many changes at once. Try again in a minute."
	sharingRefused    = "Multies did not accept this change."
	sharingDenied     = "This device is not allowed to do that."
	sharingUnreadable = "This request could not be read. Update Mnet and try again."
)

// noteCaps records what the calling device says it can do with.
func (s *Server) noteCaps(node *netmap.Node, r *http.Request) {
	if node.EnrollmentID == "" {
		return
	}
	s.store.SetCaps(node.ID, r.Header.Get(netmap.CapsHeader), func() bool { return s.capsLim.allow(node.ID) })
}

// handleMultiesSharing takes the sharing of devices that just changed. An
// entry that is not well formed, older than the one held or about a device
// this server does not know is passed over; the minute check is the backstop.
func (s *Server) handleMultiesSharing(w http.ResponseWriter, r *http.Request) {
	if !s.serviceGate(w, r, http.MethodPost) {
		return
	}
	raw, ok := readBody(w, r, maxSharingBody)
	var body struct {
		Enrollments []struct {
			ID      string          `json:"id" mnet:"required"`
			Sharing json.RawMessage `json:"sharing"`
		} `json:"enrollments" mnet:"required"`
	}
	if !ok || multies.DecodeAnswer(raw, &body) != nil || body.Enrollments == nil || len(body.Enrollments) > maxRevokedIDs {
		writeErr(w, http.StatusBadRequest, "Send enrollments, a list of at most 1000 objects with id and sharing.")
		return
	}
	updates := map[string]*multies.Sharing{}
	for _, e := range body.Enrollments {
		if sh, ok := multies.ParseSharing(e.Sharing); ok && serviceIDPattern.MatchString(e.ID) {
			if held := updates[e.ID]; held == nil || sh.Rev >= held.Rev {
				updates[e.ID] = sh
			}
		}
	}
	applied := s.store.ApplySharing(updates)
	for id := range updates {
		s.multies.views.forget(id)
	}
	if err := s.store.SaveSharing(); err != nil {
		log.Printf("multies sharing: in force but not saved; the next check round tries again: %v", err)
	}
	writeJSON(w, http.StatusOK, map[string]int{"applied": applied})
}

// deviceOp turns a device's request into the one Multies takes, with the
// fields of its op only. ok is false for a request that cannot be right.
func (s *Server) deviceOp(node *netmap.Node, in netmap.SharingOp) (map[string]any, bool) {
	out := map[string]any{"enrollmentId": node.EnrollmentID, "op": in.Op}
	ids := func(list []string) ([]string, bool) {
		if len(list) > 200 {
			return nil, false
		}
		for _, id := range list {
			if !access.ValidID(id) {
				return nil, false
			}
		}
		return append([]string{}, list...), true
	}
	viewLevel := in.Level == "view" || in.Level == "control"
	switch in.Op {
	case "get":
	case "grant":
		level := in.Level
		if level == "none" {
			level = "see" // the shape of the target is what is checked
		}
		if !access.ValidGrant(access.Grant{Kind: in.Kind, ID: in.TargetID, Level: level}) {
			return nil, false
		}
		out["kind"], out["targetId"], out["level"] = in.Kind, in.TargetID, in.Level
	case "rename":
		name := multies.CleanLabel(in.DeviceName, multies.MaxDeviceName)
		if name == "" {
			return nil, false
		}
		out["deviceName"] = name
	case "always":
		if in.Always == nil || in.Paused == nil || in.StopSeen == nil || *in.StopSeen < 0 || len(*in.Always) > access.MaxGrants {
			return nil, false
		}
		list := []map[string]any{}
		for _, a := range *in.Always {
			if (a.Kind != access.KindDevice && a.Kind != access.KindPerson) || !access.ValidID(a.TargetID) || (a.Level != "view" && a.Level != "control") || a.Until != nil && *a.Until <= 0 {
				return nil, false
			}
			list = append(list, map[string]any{"kind": a.Kind, "targetId": a.TargetID, "level": a.Level, "until": a.Until})
		}
		out["always"], out["paused"], out["stopSeen"] = list, *in.Paused, *in.StopSeen
	case "session_start":
		viewer := s.store.enrollmentOfKey(node.ID, in.ViewerPubKey)
		if !access.ValidID(in.SessionID) || viewer == "" || !viewLevel || in.Unattended == nil {
			return nil, false
		}
		out["sessionId"], out["viewerEnrollmentId"], out["level"], out["unattended"] = in.SessionID, viewer, in.Level, *in.Unattended
	case "session_level":
		if !access.ValidID(in.SessionID) || !viewLevel {
			return nil, false
		}
		out["sessionId"], out["level"] = in.SessionID, in.Level
	case "session_end":
		switch in.EndedBy {
		case "viewer", "host", "lost", "permission":
		default:
			return nil, false
		}
		if !access.ValidID(in.SessionID) {
			return nil, false
		}
		out["sessionId"], out["endedBy"] = in.SessionID, in.EndedBy
	case "seen":
		sessions, ok1 := ids(in.Sessions)
		joins, ok2 := ids(in.Joins)
		if !ok1 || !ok2 {
			return nil, false
		}
		out["sessions"], out["joins"] = sessions, joins
	case "remove":
		if !access.ValidID(in.EnrollmentID) || in.EnrollmentID == node.EnrollmentID {
			return nil, false
		}
		out["enrollmentId2"] = in.EnrollmentID
	default:
		return nil, false
	}
	return out, true
}

// handleSharing is GET and POST /api/sharing: the calling device's own view
// and its own changes. The device is named by its credential alone.
func (s *Server) handleSharing(w http.ResponseWriter, r *http.Request) {
	if s.multies == nil {
		notFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		writeErr(w, http.StatusMethodNotAllowed, "GET or POST only")
		return
	}
	// The headers only: a credential in an address is kept by server logs.
	if r.Header.Get("X-Node-ID") == "" || r.Header.Get("X-Node-Token") == "" {
		writeErr(w, http.StatusUnauthorized, "unknown node or token")
		return
	}
	node, ok := s.nodeAuth(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unknown node or token")
		return
	}
	if node.EnrollmentID == "" || !node.Approved {
		notFound(w, r)
		return
	}
	limited := func() {
		s.metrics.bump(&s.metrics.RateLimited)
		w.Header().Set("Retry-After", "5") // every budget here refills within seconds
		writeErr(w, http.StatusTooManyRequests, sharingBusy)
	}
	if !s.sharingLim.allow(node.ID) {
		limited()
		return
	}
	in := netmap.SharingOp{Op: "get"}
	if r.Method == http.MethodPost {
		raw, ok := readBody(w, r, 64<<10)
		in = netmap.SharingOp{}
		if !ok || multies.DecodeStrict(raw, &in) != nil {
			writeErr(w, http.StatusBadRequest, sharingUnreadable)
			return
		}
	}
	op, ok := s.deviceOp(node, in)
	if !ok {
		writeErr(w, http.StatusBadRequest, sharingUnreadable)
		return
	}
	reads, now := in.Op == "get", s.multies.now()
	if reads {
		if view := s.multies.views.get(node.EnrollmentID, now); view != nil {
			s.writeView(w, node, view)
			return
		}
	}
	if !s.multies.deviceCalls.allow(node.NetworkID, node.OwnerID, now) {
		limited()
		return
	}
	asked := s.multies.views.begin()
	ctx, cancel := context.WithTimeout(r.Context(), multiesEnrollTimeout)
	view, err := s.multies.service.Device(ctx, op)
	cancel()
	switch {
	case !reads:
		// Also when it failed: Multies may have made the change. A change of
		// one device shows in what others see, so all of the workspace's go.
		s.multies.views.forgetWorkspace(node.NetworkID)
	case err == nil:
		s.multies.views.put(node.EnrollmentID, node.NetworkID, view, asked, now)
	}
	if err != nil {
		var refused *multies.Refused
		if !errors.As(err, &refused) {
			log.Printf("sharing: %v", err)
			var unreachable *multies.Unreachable
			if errors.As(err, &unreachable) && unreachable.Status == http.StatusNotFound {
				writeErr(w, http.StatusNotFound, sharingNotYet)
				return
			}
			w.Header().Set("Retry-After", "5")
			writeErr(w, http.StatusServiceUnavailable, sharingUnreachable)
			return
		}
		switch refused.Status {
		case http.StatusForbidden:
			writeErr(w, http.StatusForbidden, sharingDenied)
		default:
			writeErr(w, http.StatusBadRequest, sharingRefused)
		}
		return
	}
	s.writeView(w, node, view)
}

// writeView answers with a view, which it leaves as it is: others may be
// answered with the same one.
func (s *Server) writeView(w http.ResponseWriter, node *netmap.Node, held *netmap.DeviceView) {
	view := *held
	// Multies leaves the history out while this device still waits to be
	// seen by an older one of its owner. The keys are left out with it.
	if view.History != nil {
		keys := s.store.ownKeys(node.ID)
		view.Devices = slices.Clone(view.Devices)
		for i := range view.Devices {
			view.Devices[i].PubKey = keys[view.Devices[i].ID]
		}
	}
	writeJSON(w, http.StatusOK, &view)
}
