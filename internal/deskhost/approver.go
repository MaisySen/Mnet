package deskhost

import "time"

// Approver is the person at this computer: it asks them whether a viewer
// may see the screen and, separately, control it, and tells them what the
// host is doing.
//
// AskView asks whether peer may see the screen, and AskControl whether peer
// may use the mouse and keyboard as well, all of them, with nothing held
// back. Each returns true only for an explicit yes, and false for a no, a
// dialog that was closed or could not be shown, and once timeout has
// passed; by then it must have returned.
//
// The host stops waiting at timeout too, and as soon as the question is
// moot: the viewer went away or withdrew its request, its access ended, or
// the host is stopping. It then decides no at once, without waiting for the
// call, and ignores whatever the call returns later; Tell says so, and an
// Approver may close its dialog then. The host has at most one question
// open at a time, counting one that is moot but still on the screen.
//
// Tell reports the host's state, one of the State values below. Calls come
// one at a time and in order, never the same state twice in a row. Tell
// must not block: the screen waits for it.
type Approver interface {
	AskView(peer string, timeout time.Duration) bool
	AskControl(peer string, timeout time.Duration) bool
	Tell(state string)
}

// The states an Approver is told of.
const (
	// StateAskingView: a viewer asks to see the screen, and AskView is open.
	StateAskingView = "asking-view"
	// StateViewing: the viewer sees the screen and cannot control it, also
	// after a control request was declined or control was taken away.
	StateViewing = "viewing"
	// StateAskingControl: the viewer asks for control, and AskControl is
	// open. The viewer goes on seeing the screen meanwhile.
	StateAskingControl = "asking-control"
	// StateControlling: the viewer sees the screen and controls the mouse
	// and keyboard.
	StateControlling = "controlling"
	// StateSecureDesktop: a UAC prompt, the lock screen or another desktop
	// this program cannot see is in front. The session goes on but sends no
	// new picture, so the viewer keeps the last one, and its input is
	// dropped, not kept for later.
	StateSecureDesktop = "secure-desktop"
	// StateSharing: pictures go again after the secure desktop. The
	// state the session is in then is told right after it.
	StateSharing = "sharing"
	// StateEnded: the session is over, or the question about a viewer ended
	// without one.
	StateEnded = "ended"
)
