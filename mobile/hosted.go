package mobile

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/session"
	"fintex.au/mnet/internal/sharing"
)

// SharingCallbacks tells the app about Always allow.
type SharingCallbacks interface {
	// OnUnattended: a session begins without anyone having been asked. The
	// app shows that the screen is being viewed, with Stop. json:
	// {"session","viewer","viewer_device","level","until_ms"}, where until_ms
	// is 0 for no end. It is called before the first picture is taken.
	OnUnattended(json string)
	// OnSharingChanged: grants, Always allow or its pause changed. Read
	// Sharing.View again.
	OnSharingChanged()
	// OnViewerAway: the viewer is gone without saying goodbye, or its app is
	// in the background. It may come back until until_ms without being asked
	// about. Show who is away, with Stop. json:
	// {"session","viewer","viewer_device","until_ms"}
	OnViewerAway(json string)
	// OnViewerBack: it came back. json:
	// {"session","viewer","viewer_device","level"}
	OnViewerBack(json string)
	// OnViewerGone: a viewer that was away will not come back: its time ran
	// out or the session was ended. json: {"session"}
	OnViewerGone(json string)
}

// StartSharing begins accepting sessions on the node's mesh address. A viewer
// the owner always allows is let in without asking; everyone else as with
// StartSessionHostWithControl, which never does that.
func (n *Node) StartSharing(cb HostCallbacks, control ControlCallbacks, sharing SharingCallbacks) error {
	if sharing == nil {
		return errors.New("sharing callbacks required")
	}
	return n.listenForSessions(cb, control, sharing)
}

// PauseAlways stops Always allow until it is turned back on
// (Sharing.ResumeAlways), and ends a session that began by it. It counts at
// once, offline too.
func (n *Node) PauseAlways() error {
	if h := n.hostedSession(); h != nil && h.unattended {
		h.byHost.Store(true)
	}
	return n.sharing().Pause()
}

// EndActiveSession is Stop: it ends the running session, and one still being
// answered, and the device goes on waiting for the next. With pause it also
// pauses Always allow, first, so that the viewer cannot come straight back.
func (n *Node) EndActiveSession(pause bool) {
	if h := n.hostedSession(); h != nil {
		h.byHost.Store(true)
	}
	if pause {
		_ = n.PauseAlways()
	}
	sessMu.Lock()
	r := hosting
	if r == nil || r.owner != n || r.stopped {
		sessMu.Unlock()
		return
	}
	pending, access := r.pending, r.controlAccess
	sessMu.Unlock()
	if access != nil {
		access.end()
	}
	if pending != nil {
		pending.Close()
	}
}

func (n *Node) sharing() *sharing.Host {
	if n == nil || n.d == nil {
		return nil
	}
	return n.d.Sharing()
}

func (n *Node) hostedSession() *hostedSession {
	sessMu.Lock()
	defer sessMu.Unlock()
	if r := hosting; r != nil && r.owner == n {
		return r.session
	}
	return nil
}

// hostedSession is one admitted session: who it is for, why it was let in,
// and what is reported about it.
type hostedSession struct {
	id         string
	peer       daemon.SessionPeer
	unattended bool
	level      access.Level // what it may do at the start
	untilMS    int64
	store      *sharing.Host
	byHost     atomic.Bool // ended at this device
	control    sync.Once   // reported that it controlled
	ended      sync.Once
}

func newHostedSession(peer daemon.SessionPeer, store *sharing.Host) *hostedSession {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return &hostedSession{id: "ses_" + hex.EncodeToString(b[:]), peer: peer, store: store, level: access.View}
}

func sharingPeer(p daemon.SessionPeer) sharing.Peer {
	return sharing.Peer{Device: access.Device{ID: p.DeviceID, OwnerID: p.OwnerID}, Key: p.PublicKey, OwnerName: p.OwnerName, DeviceName: p.DeviceName}
}

// may is what the viewer may do now, given the peer as it is now.
func (h *hostedSession) may(now daemon.SessionPeer) access.Level {
	level := now.Theirs()
	if h.unattended {
		held, _ := h.store.Holds(sharingPeer(now))
		level = min(level, held.Level)
	}
	return level
}

func (h *hostedSession) start() {
	if h.peer.Workspace {
		h.store.SessionStarted(h.id, h.peer.PublicKey, h.level, h.unattended)
	}
	if h.level >= access.Control {
		h.control.Do(func() {}) // said with the start
	}
}

// controls notes that the viewer was allowed to control.
func (h *hostedSession) controls() {
	h.control.Do(func() {
		if h.peer.Workspace {
			h.store.SessionLevel(h.id, access.Control)
		}
	})
}

// finish reports the end once. allowed says whether the viewer still had
// access then.
func (h *hostedSession) finish(m *session.Mux, allowed bool) {
	h.ended.Do(func() {
		by := "lost"
		switch {
		case h.byHost.Load():
			by = "host"
		case !allowed:
			by = "permission"
		case m.PeerEnded():
			by = "viewer"
		}
		if h.peer.Workspace {
			h.store.SessionEnded(h.id, by)
		}
	})
}

func (h *hostedSession) notice() string {
	viewer, device := h.peer.OwnerName, h.peer.DeviceName
	if device == "" {
		device = h.peer.Name
	}
	b, _ := json.Marshal(struct {
		Session      string `json:"session"`
		Viewer       string `json:"viewer"`
		ViewerDevice string `json:"viewer_device"`
		Level        string `json:"level"`
		UntilMS      int64  `json:"until_ms"`
	}{h.id, viewer, device, h.level.String(), h.untilMS})
	return string(b)
}

// peerWithKey is the peer that holds key, as it is now.
func peerWithKey(peers []daemon.SessionPeer, key string) daemon.SessionPeer {
	for _, p := range peers {
		if p.PublicKey == key {
			return p
		}
	}
	return daemon.SessionPeer{Workspace: true} // nobody: no access
}

// watchSharing tells the app about changes while the host runs, one call for
// any number of changes in between.
func (r *sessionHostRun) watchSharing(cb SharingCallbacks) {
	changed := make(chan struct{}, 1)
	stop := r.owner.sharing().OnChange(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	go func() {
		defer stop()
		for {
			select {
			case <-r.done:
				return
			case <-changed:
				cb.OnSharingChanged()
			}
		}
	}()
}
