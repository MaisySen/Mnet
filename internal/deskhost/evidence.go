package deskhost

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"fintex.au/mnet/internal/daemon"
)

// ErrNoAnswer is what an error of Options.Peers wraps when it says nothing
// about the viewer: the daemon did not answer this time.
var ErrNoAnswer = errors.New("deskhost: the daemon did not answer")

var errNoEvidence = fmt.Errorf("%w in time", ErrNoAnswer)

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

// evidence returns an answer of Peers no older than staleAfter, or
// errNoEvidence, or the end of ctx. With fresh, the answer was asked for
// after this call began: it then waits for the call under way first, and
// takes up to twice staleAfter, a whole one for its own call.
func (s *server) evidence(ctx context.Context, fresh bool) (evidence, error) {
	src := &s.source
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
		if err := s.await(ctx, l); err != nil {
			return evidence{}, err
		}
		if l.ev.n > after {
			return l.ev, l.ev.err
		}
	}
}

// await waits for l until it is staleAfter old, counted from its own start,
// however late the caller came to it. An answer that came later than that is
// not one.
func (s *server) await(ctx context.Context, l *lookup) error {
	left := func() time.Duration { return staleAfter - time.Duration(s.since()-l.ev.at) }
	limit := time.NewTimer(max(left(), 0))
	defer limit.Stop()
	select {
	case <-l.done:
		if left() < 0 {
			return errNoEvidence
		}
		return nil
	case <-limit.C:
		return errNoEvidence
	case <-ctx.Done():
		return ctx.Err()
	}
}

// missed reports whether err leaves the good evidence that was asked for at
// good, by since, standing: nobody answered, and that evidence still counts.
func (s *server) missed(err error, good int64) bool {
	return errors.Is(err, ErrNoAnswer) && s.since()-good <= int64(staleAfter)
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
