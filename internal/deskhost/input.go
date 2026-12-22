package deskhost

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"fintex.au/mnet/internal/session"
)

var errTooManyHeld = errors.New("deskhost: too many keys and buttons held down")

// releaser is an injector that lets go of what it holds itself.
type releaser interface{ ReleaseAll() error }

// hands is the computer's injector, shared by the sessions that follow each
// other. It knows whose input may be held down, and goes on letting go until
// the system takes it. Nothing is pressed while a release is owed, so a
// release never lets go of what a later session holds.
type hands struct {
	inj session.Injector
	now func() time.Duration

	mu    sync.Mutex
	owner *input                        // whose input may be held
	dirty bool                          // something may be held
	owed  bool                          // it should have been let go already
	held  map[string]session.InputEvent // for an injector that is no releaser
}

func (h *hands) letGoLocked() error {
	if h.owner != nil {
		h.owner.hold.on, h.owner.hold.taps = false, false
	}
	if !h.dirty {
		h.owed = false
		return nil
	}
	h.owed = true
	if r, ok := h.inj.(releaser); ok {
		if err := r.ReleaseAll(); err != nil {
			return err
		}
	} else {
		var errs []error
		for k, ev := range h.held {
			ev.Action = "up"
			if err := h.inj.Inject(ev); err != nil {
				errs = append(errs, err)
				continue
			}
			delete(h.held, k)
		}
		if len(errs) > 0 {
			return errors.Join(errs...)
		}
	}
	h.dirty, h.owed = false, false
	return nil
}

// retry tries owed releases again until quit closes, and lets go for a finger
// that has gone silent.
func (h *hands) retry(quit <-chan struct{}) {
	tick := time.NewTicker(releaseAgain)
	defer tick.Stop()
	for {
		select {
		case <-quit:
			return
		case <-tick.C:
		}
		h.mu.Lock()
		if h.owed || h.owner != nil && h.owner.silent(h.now()) {
			_ = h.letGoLocked() // refused: again at the next tick
		}
		h.mu.Unlock()
	}
}

// last lets go once more, before the injector is closed.
func (h *hands) last() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.letGoLocked()
}

// input is a session's view of the injector. Every event is checked again
// under the lock that release takes, so nothing is pressed after a release
// that control's end brought.
type input struct {
	hands *hands
	gate  *session.HostControl
	may   func() bool
	shut  atomic.Bool

	hold  hold          // under hands.mu, as is
	heard time.Duration // when the viewer last sent anything that counts
}

// silent reports whether the viewer holds a button with a finger and has said
// nothing for too long.
func (i *input) silent(now time.Duration) bool {
	return i.hold.on && i.hold.live && now-i.heard >= touchSilence
}

func (i *input) Inject(ev session.InputEvent) error {
	h := i.hands
	h.mu.Lock()
	defer h.mu.Unlock()
	if i.shut.Load() || !i.gate.InputAllowed(ev) || !i.may() {
		return nil // dropped, never kept for later
	}
	if h.owed || h.owner != i {
		if err := h.letGoLocked(); err != nil {
			return err
		}
		h.owner = i
	}
	now := h.now()
	i.heard = now
	in, what := i.hold.read(ev, now)
	switch what {
	case drop:
		return nil
	case letGo:
		return h.letGoLocked()
	}
	err := h.injectLocked(in)
	switch {
	case err == nil:
		i.hold.done(ev, in, now)
	case in.Action == "up":
		h.owed = true // it may be down still, and the viewer will not lift it again
	}
	return err
}

func (h *hands) injectLocked(ev session.InputEvent) error {
	if _, ok := h.inj.(releaser); ok {
		h.dirty = true
		return h.inj.Inject(ev)
	}
	k := ev.Kind + "\x00" + ev.Button + "\x00" + ev.Text + "\x00" + ev.Key
	switch ev.Action {
	case "down":
		if _, held := h.held[k]; !held && len(h.held) >= maxHeld {
			return errTooManyHeld
		}
		if h.held == nil {
			h.held = map[string]session.InputEvent{}
		}
		h.held[k], h.dirty = ev, true
	case "up":
		err := h.inj.Inject(ev)
		if err == nil {
			delete(h.held, k)
		}
		return err
	}
	return h.inj.Inject(ev)
}

// release lets go of everything this session's viewer holds down.
func (i *input) release() {
	h := i.hands
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.owner == i {
		_ = h.letGoLocked() // refused: retry goes on
	}
}

// end lets go of everything, and lets nothing more through. The injector
// itself stays open for the next session.
func (i *input) end() {
	i.shut.Store(true)
	i.release()
}

// Close is how the session layer ends input.
func (i *input) Close() error {
	i.end()
	return nil
}
