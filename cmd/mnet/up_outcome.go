package main

import (
	"fmt"
	"strings"
	"time"

	"fintex.au/mnet/internal/daemon"
)

// refusedKeyText is the control plane's sentence for a key it will not
// take: wrong, already used, or expired.
const refusedKeyText = "invalid or expired auth key"

// staleErrorGrace is how long an error identical to the one shown before
// the request may still belong to the earlier attempt.
const staleErrorGrace = 2 * time.Second

type upVerdict int

const (
	upPending upVerdict = iota
	upConnected
	upNeedsApproval
	upFailed
)

// upWatch follows one `mnet up` request through the daemon's status. The
// daemon only acknowledges the request and works on it afterwards, and its
// status carries no request number, so the watch compares each sample with
// the status taken before the request to tell this attempt's result from
// what was already there.
type upWatch struct {
	before     daemon.Status // sampled before the request was sent
	network    string        // network the request named; empty when it reuses saved settings
	fromInvite bool
	progressed bool // a sample since the request differed from before
}

// observe reads one status sample taken the given time after the request
// was acknowledged. Anything but upPending ends the watch.
func (w *upWatch) observe(st *daemon.Status, sinceAck time.Duration) (upVerdict, string) {
	if st.LastError != "" && st.StartRetry == nil {
		late := st.Status == "down" && sinceAck >= staleErrorGrace
		if st.LastError != w.before.LastError || w.progressed || late {
			return upFailed, w.failure(st.LastError)
		}
	}
	if st.LastError != w.before.LastError || st.Status != w.before.Status {
		w.progressed = true
	}
	switch st.Status {
	case "up":
		if w.elsewhere(st) {
			// The refusal follows the acknowledgement; wait for it.
			return upPending, ""
		}
		if st.IPv4 != "" {
			return upConnected, connectedLine(st)
		}
	case "waiting-approval":
		if st.ApprovalURL != "" {
			return upNeedsApproval, "One more step: approve this device here:\n" + st.ApprovalURL
		}
	case "key-expired":
		return upFailed, "this device's approval has expired; check `mnet status` and approve it again"
	}
	return upPending, ""
}

// giveUp words the end of a watch that decided nothing.
func (w *upWatch) giveUp(last *daemon.Status) (upVerdict, string) {
	if last.Status == "up" && w.elsewhere(last) {
		if last.LastError != "" {
			return upFailed, w.failure(last.LastError)
		}
		return upFailed, fmt.Sprintf("this device is already connected to network %q and did not join %q; use a separate state directory to join it as a new device", last.Network, w.network)
	}
	return upPending, "Still connecting. Check `mnet status` in a moment."
}

// elsewhere reports a device that is in a network other than the one this
// request asked for.
func (w *upWatch) elsewhere(st *daemon.Status) bool {
	return w.network != "" && st.Network != "" && st.Network != w.network
}

func (w *upWatch) failure(reason string) string {
	if strings.Contains(reason, refusedKeyText) {
		if w.fromInvite {
			return "this invite has already been used or has expired; ask for a new invite link"
		}
		return "the auth key was refused: it is wrong, already used or expired; create a new one and try again"
	}
	reason = strings.TrimPrefix(reason, "up: ")
	if strings.HasPrefix(reason, "this device is already enrolled") {
		return reason
	}
	return "could not connect: " + reason
}

func connectedLine(st *daemon.Status) string {
	if st.NodeName == "" {
		return fmt.Sprintf("Connected to %s (%s)", st.Network, st.IPv4)
	}
	return fmt.Sprintf("Connected to %s as %s (%s)", st.Network, st.NodeName, st.IPv4)
}

// upWatchTime bounds how long `mnet up` follows its request before it
// leaves the rest to `mnet status`.
const upWatchTime = 8 * time.Second
