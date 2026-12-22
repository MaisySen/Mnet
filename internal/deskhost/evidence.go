package deskhost

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"

	"fintex.au/mnet/internal/daemon"
)

var errNoEvidence = errors.New("deskhost: no session evidence in time")

// evidence is one answer of Options.Peers.
type evidence struct {
	n     uint64 // counts the calls
	at    int64  // server.since() when it was asked for, not when it came
	peers []daemon.SessionPeer
	// silent is how old the control server's last answer was.
	silent time.Duration
	err    error
}

type lookup struct {
	done chan struct{}
	ev   evidence // once done is closed
}

// evidenceSource makes the calls to Peers, never two at once, on a goroutine
// of their own: a call that hangs holds up no one for longer than
// staleAfter, and at most that one goroutine is left behind.
type evidenceSource struct {
	mu      sync.Mutex
	calls   uint64
	running *lookup
}

// evidence returns an answer of Peers, or errNoEvidence after staleAfter, or
// the end of ctx. With fresh, the answer was asked for after this call began.
func (s *server) evidence(ctx context.Context, fresh bool) (evidence, error) {
	src := &s.source
	limit := time.NewTimer(staleAfter)
	defer limit.Stop()
	after := uint64(0)
	src.mu.Lock()
	if fresh {
		after = src.calls
	}
	src.mu.Unlock()
	for {
		src.mu.Lock()
		l := src.running
		if l == nil {
			src.calls++
			l = &lookup{done: make(chan struct{}), ev: evidence{n: src.calls, at: s.since()}}
			src.running = l
			go s.look(l)
		}
		src.mu.Unlock()
		select {
		case <-l.done:
			if l.ev.n > after {
				return l.ev, l.ev.err
			}
		case <-limit.C:
			return evidence{}, errNoEvidence
		case <-ctx.Done():
			return evidence{}, ctx.Err()
		}
	}
}

func (s *server) look(l *lookup) {
	l.ev.peers, l.ev.err = s.opts.Peers()
	l.ev.silent = math.MaxInt64
	if l.ev.err == nil && s.opts.ConfirmedFor != nil {
		if d := s.opts.ConfirmedFor(); d >= 0 {
			l.ev.silent = d
		}
	}
	s.source.mu.Lock()
	s.source.running = nil
	s.source.mu.Unlock()
	close(l.done)
}
