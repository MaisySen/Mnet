package mobile

import (
	"context"
	"errors"
	"net"
	"net/url"
	"regexp"

	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/daemon"
)

// Failure codes say why Prepare, Start or StartFlow last failed. The phone
// apps choose their wording and next step from the code. The error text is
// for support only: it is engine wording and may change.
const (
	FailureNone              = ""
	FailureServerUnreachable = "server-unreachable"
	FailureTimeout           = "timeout"
	FailureDeviceRefused     = "device-refused"
	FailureKeyRejected       = "key-rejected"
	FailureNetworkNotFound   = "network-not-found"
	FailureApprovalDenied    = "approval-denied"
	FailureServerBusy        = "server-busy"
	FailureServerError       = "server-error"
	FailureRequestRejected   = "request-rejected"
	FailureCanceled          = "canceled"
	// FailureDeviceRemoved: a phone that joined through Multies is no longer
	// known to the control server (removed, or the server lost its state).
	// It does not rejoin by itself; the app offers Join again.
	FailureDeviceRemoved = "device-removed"
	// FailurePaused: a phone that joined through Multies is refused for now
	// while its workspace cannot be checked. Not removed: the app waits and
	// starts again.
	FailurePaused = "paused"
	FailureOther  = "other"
)

// The engine returns these two without a typed value. failure_test.go runs
// the real engine against each of them, so a rewording fails there first.
var controlStatusText = regexp.MustCompile(`control: http ([0-9]{3})$`)

const approvalDeniedText = "approval request was denied or removed on the control plane; start again to submit a new request"

// failureCode classifies an engine error. keyed says an enrollment key was
// supplied, which is what the server refuses with "forbidden" on a first join.
func failureCode(err error, keyed bool) string {
	if err == nil {
		return FailureNone
	}
	var address *url.Error
	var network net.Error
	switch {
	case errors.Is(err, daemon.ErrRemoved):
		return FailureDeviceRemoved
	case errors.Is(err, daemon.ErrPaused):
		return FailurePaused
	case errors.Is(err, context.Canceled):
		return FailureCanceled
	case errors.Is(err, context.DeadlineExceeded):
		return FailureTimeout
	case errors.Is(err, controlclient.ErrUnauthorized):
		return FailureDeviceRefused
	case errors.Is(err, controlclient.ErrForbidden):
		if keyed {
			return FailureKeyRejected
		}
		return FailureDeviceRefused
	case errors.As(err, &address), errors.As(err, &network):
		return FailureServerUnreachable
	case err.Error() == approvalDeniedText:
		return FailureApprovalDenied
	}
	if status := controlStatusText.FindStringSubmatch(err.Error()); status != nil {
		switch {
		case status[1] == "404":
			return FailureNetworkNotFound
		case status[1] == "429":
			return FailureServerBusy
		case status[1][0] == '5':
			return FailureServerError
		case status[1][0] == '4':
			return FailureRequestRejected
		}
	}
	return FailureOther
}

func (n *Node) recordFailure(err error, keyed bool) {
	code := failureCode(err, keyed)
	n.diagMu.Lock()
	n.failure = code
	n.diagMu.Unlock()
}

// LastFailureCode returns the Failure code of the most recent Prepare, Start
// or StartFlow on this node, or an empty string after a success. Never blocks.
func (n *Node) LastFailureCode() string {
	n.diagMu.Lock()
	defer n.diagMu.Unlock()
	return n.failure
}
