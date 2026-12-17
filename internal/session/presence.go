package session

import (
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// Presence is a small channel on which a viewer says that it is here, that
// its app goes to the background, that it is back, and goodbye. The host
// opens it, and only for a viewer whose hello offers ResumeV1. Without a
// goodbye a session whose connection ends may be come back to.

const presenceKind = "mnet-presence-v1"

// What is said on the presence channel.
const (
	PresenceHere = "here" // viewer: it has its ticket. Host: the answer to back.
	PresenceAway = "away" // viewer: send no pictures for now
	PresenceBack = "back" // viewer: go on
	PresenceBye  = "bye"  // viewer: the person ended the session
)

type presenceMessage struct {
	Kind  string `json:"kind"`
	State string `json:"state,omitempty"`
}

func isPresenceStream(s Stream) bool {
	var m presenceMessage
	return json.Unmarshal(s.OpenJSON, &m) == nil && m.Kind == presenceKind
}

// ServePresence opens the channel on the host's side and calls on for each
// thing the viewer says, one at a time, until the session ends. on returns
// whether to answer PresenceHere.
func ServePresence(m *Mux, on func(state string) (answer bool)) error {
	s, err := m.open(PriInteractive, presenceMessage{Kind: presenceKind}, false)
	if err != nil {
		return err
	}
	go func() {
		defer s.release()
		for {
			f, err := s.Recv(0)
			if err != nil {
				return
			}
			var msg presenceMessage
			if json.Unmarshal(f.Payload, &msg) != nil || msg.Kind != presenceKind {
				continue
			}
			if on(msg.State) && m.controlJSON(s.ID, presenceMessage{Kind: presenceKind, State: PresenceHere}) != nil {
				return
			}
		}
	}()
	return nil
}

// ViewerPresence is the viewer's side of the channel.
type ViewerPresence struct {
	mu       sync.Mutex
	mux      *Mux
	stream   uint32
	attached chan struct{}
	answers  chan struct{}
}

func NewViewerPresence() *ViewerPresence {
	return &ViewerPresence{attached: make(chan struct{}), answers: make(chan struct{}, 1)}
}

func (p *ViewerPresence) handle(s Stream) {
	defer s.release()
	p.mu.Lock()
	if p.mux != nil {
		p.mu.Unlock()
		return // one channel is all there is
	}
	p.mux, p.stream = s.Mux, s.ID
	p.mu.Unlock()
	_ = p.send(PresenceHere)
	close(p.attached)
	for {
		f, err := s.Recv(0)
		if err != nil {
			return
		}
		var msg presenceMessage
		if json.Unmarshal(f.Payload, &msg) == nil && msg.Kind == presenceKind && msg.State == PresenceHere {
			select {
			case p.answers <- struct{}{}:
			default:
			}
		}
	}
}

func (p *ViewerPresence) send(state string) error {
	p.mu.Lock()
	m, id := p.mux, p.stream
	p.mu.Unlock()
	if m == nil {
		return errors.New("presence unavailable")
	}
	return m.controlJSON(id, presenceMessage{Kind: presenceKind, State: state})
}

// Say tells the host state, waiting up to limit for the channel to be there.
func (p *ViewerPresence) Say(m *Mux, state string, limit time.Duration) error {
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case <-p.attached:
		return p.send(state)
	case <-m.Closed():
	case <-t.C:
	}
	return errors.New("presence unavailable")
}

// Ask says state and waits up to limit for the host's answer, which proves
// that the connection still carries both ways.
func (p *ViewerPresence) Ask(m *Mux, state string, limit time.Duration) error {
	select {
	case <-p.answers: // of an earlier question
	default:
	}
	if err := p.Say(m, state, limit); err != nil {
		return err
	}
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case <-p.answers:
		return nil
	case <-m.Closed():
	case <-t.C:
	}
	return errors.New("no answer")
}
