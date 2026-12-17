package mobile

import (
	"encoding/json"
	"sync"
	"time"

	"fintex.au/mnet/internal/daemon"
)

// Viewing from a process that does not run the engine. On iOS the engine
// lives in the packet tunnel extension, which the system ends when it uses
// too much memory, so pictures are received and drawn in the app instead. The
// app's own connections to mesh addresses go through the tunnel like any
// other app's, and the extension tells it who is on the network:
//
//	extension: node.ViewerMap()  ->  app: viewer.Update(json)
//
// The same checks apply as on a device that does both: the far end must be an
// approved device of the current map, matched by its mesh address, for as
// long as the session lasts. A map that stops being refreshed counts as no
// map, so losing the extension ends the session instead of freezing its access.

// meshViewFresh is how long one Update is trusted.
const meshViewFresh = 6 * time.Second

// viewerMap is what one process tells the other. It holds no credential.
type viewerMap struct {
	Up    bool                 `json:"up"`
	Self  daemon.SessionPeer   `json:"self"`
	Peers []daemon.SessionPeer `json:"peers"`
}

type meshView struct {
	mu   sync.Mutex
	now  func() time.Time
	at   time.Time
	last viewerMap
}

func (m *meshView) current() (viewerMap, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	age := m.now().Sub(m.at)
	if m.at.IsZero() || age < 0 || age > meshViewFresh || !m.last.Up {
		return viewerMap{}, false
	}
	return m.last, true
}

// sessionSelf is this device as sessions name it, and whether the mesh is up.
func (n *Node) sessionSelf() (daemon.SessionPeer, bool) {
	if n.meshView != nil {
		m, ok := n.meshView.current()
		return m.Self, ok
	}
	st := n.d.Status()
	return daemon.SessionPeer{Name: st.NodeName, IPv4: st.IPv4, PublicKey: st.PublicKey}, st.Status == "up"
}

func (n *Node) sessionPeers() []daemon.SessionPeer {
	if n.meshView != nil {
		m, _ := n.meshView.current()
		return m.Peers
	}
	return n.d.SessionPeers()
}

// ViewerMap is the network as a MeshViewer in another process needs it, as
// JSON: this device and the approved devices. It never blocks on the network.
func (n *Node) ViewerMap() string {
	self, up := n.sessionSelf()
	b, err := json.Marshal(viewerMap{Up: up, Self: self, Peers: n.sessionPeers()})
	if err != nil {
		return `{"up":false}`
	}
	return string(b)
}

// MeshViewer views other devices' screens in a process without the engine.
type MeshViewer struct{ node *Node }

// NewMeshViewer makes a viewer that knows no network until Update.
func NewMeshViewer() *MeshViewer {
	return &MeshViewer{node: &Node{meshView: &meshView{now: time.Now}}}
}

// Update gives the viewer the engine's latest ViewerMap. Call it about every
// second while viewing. Text that is not a ViewerMap counts as no network.
func (v *MeshViewer) Update(viewerMapJSON string) {
	var m viewerMap
	if json.Unmarshal([]byte(viewerMapJSON), &m) != nil {
		m = viewerMap{}
	}
	view := v.node.meshView
	view.mu.Lock()
	view.last, view.at = m, view.now()
	view.mu.Unlock()
}

// NewSessionConnect starts one attempt to view a device (SessionConnect).
func (v *MeshViewer) NewSessionConnect() (*SessionConnect, error) {
	return v.node.NewSessionConnect()
}

// ConnectSessionVerified views a device in one call (see
// Node.ConnectSessionVerified).
func (v *MeshViewer) ConnectSessionVerified(peerIP string, userVerified bool, cb ViewerCallbacks, control ControlCallbacks) (*SessionViewer, error) {
	return v.node.ConnectSessionVerified(peerIP, userVerified, cb, control)
}

// Close ends every attempt and session. The viewer cannot be used again.
func (v *MeshViewer) Close() { v.node.stopViewers(true) }
