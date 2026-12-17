package mobile

import "errors"

// Coming back to a session without asking again. A viewer that disappears
// without saying goodbye, because its app went to the background or its
// network was lost, may return to the same session for a while with a ticket
// the host gave it. See docs/session-layer.md.

// errSessionEnded is every refusal to come back. The app offers to ask again.
var errSessionEnded = errors.New("The session ended.")

// ResumeTicket is what ResumeSession needs to come back to this session, or
// "" when the host cannot do that. Each one works once: read it again after
// coming back. Keep it in memory only, and never log or show it.
func (v *SessionViewer) ResumeTicket() string { return "" }

// Away tells the host that the app goes to the background: it sends no
// pictures until Back. The connection is kept for as long as it lasts.
func (v *SessionViewer) Away() {}

// Back ends Away when the connection still lives. An error means it does not:
// use ResumeSession with the ticket.
func (v *SessionViewer) Back() error { return errSessionEnded }

// ResumeSession comes back to the session ticket belongs to. It never raises
// a question at the host: it works, or the session has ended.
func (n *Node) ResumeSession(peerIP, ticket string, cb ViewerCallbacks, control ControlCallbacks) (*SessionViewer, error) {
	attempt, err := n.NewSessionConnect()
	if err != nil {
		return nil, err
	}
	return attempt.ResumeSession(peerIP, ticket, cb, control)
}

// ResumeSession is Node.ResumeSession in a process without the engine.
func (v *MeshViewer) ResumeSession(peerIP, ticket string, cb ViewerCallbacks, control ControlCallbacks) (*SessionViewer, error) {
	return v.node.ResumeSession(peerIP, ticket, cb, control)
}

// ResumeSession is Node.ResumeSession for one attempt that can be cancelled.
func (a *SessionConnect) ResumeSession(peerIP, ticket string, cb ViewerCallbacks, control ControlCallbacks) (*SessionViewer, error) {
	a.Cancel()
	return nil, errSessionEnded
}
