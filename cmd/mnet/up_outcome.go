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
	upRetrying // the server was not reached and the daemon keeps trying
)

// exitStillTrying is EX_TEMPFAIL: nothing was refused, the answer is not in yet.
const exitStillTrying = 75

// upExitStatus is how `mnet up` ends. Only a device that is connected, or
// that has its approval link, is a success; a script can tell "still
// trying" from both that and a failure.
func upExitStatus(verdict upVerdict) int {
	switch verdict {
	case upConnected, upNeedsApproval:
		return 0
	case upFailed:
		return 1
	default:
		return exitStillTrying
	}
}

// upWatch follows one `mnet up` request through the daemon's status. The
// daemon only acknowledges the request and works on it afterwards, and its
// status carries no request number, so the watch compares each sample with
// the status taken before the request to tell this attempt's result from
// what was already there.
type upWatch struct {
	before     daemon.Status // sampled before the request was sent
	network    string        // network the request named; empty when it reuses saved settings
	server     string        // server the request named; empty when it reuses saved settings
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
	if st.StartRetry != nil {
		// The daemon could not reach the server and tries again by itself.
		// A retry that was already pending before the request is replaced
		// by this request's own start a moment after the acknowledgement.
		earlier := w.before.StartRetry
		if earlier == nil || w.progressed || st.StartRetry.Attempt != earlier.Attempt || sinceAck >= staleErrorGrace {
			return upRetrying, w.stillTrying(st)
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
		return upFailed, fmt.Sprintf("this device is already connected to network %q and did not join %q; run `mnet leave` first to move this device to the other network", last.Network, w.network)
	}
	return upPending, "Still connecting. Check `mnet status` in a moment."
}

// stillTrying words a start the daemon keeps retrying. It names the server
// by the part of its address a person recognises.
func (w *upWatch) stillTrying(st *daemon.Status) string {
	host := "the server"
	for _, server := range []string{w.server, st.Server, w.before.Server} {
		if server != "" {
			host = serverHost(server)
			break
		}
	}
	return "Can't reach " + host + " yet. Mnet keeps trying; `mnet status` shows progress and `mnet down` stops it."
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
	line := fmt.Sprintf("Connected to %s as %s (%s)", st.Network, st.NodeName, st.IPv4)
	if st.NodeName == "" {
		line = fmt.Sprintf("Connected to %s (%s)", st.Network, st.IPv4)
	}
	if st.Warning != "" {
		line += "\nWarning: " + st.Warning
	}
	return line
}

// upWatchTime bounds how long `mnet up` follows its request before it
// leaves the rest to `mnet status`.
const upWatchTime = 8 * time.Second
