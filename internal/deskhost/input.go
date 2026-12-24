package deskhost

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"fintex.au/mnet/internal/fingers"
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
		h.owner.fingers.Forget()
		h.owner.keys.Forget()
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
			ev.Action, ev.Mods = "up", 0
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

// liftSilentLocked lets go of the keys whose viewer has said nothing of them
// for too long, and of nothing else.
func (h *hands) liftSilentLocked() {
	if h.owner == nil {
		return
	}
	for _, up := range h.owner.keys.Silent(h.now()) {
		if h.injectLocked(up) != nil {
			h.owed = true
		}
	}
}

// retry tries owed releases again until quit closes, and lets go for a finger
// or a key that has gone silent.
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
		if h.owed || h.owner != nil && h.owner.fingers.Silent(h.now()) {
			_ = h.letGoLocked() // refused: again at the next tick
		}
		h.liftSilentLocked()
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

	fingers fingers.Reader   // under hands.mu
	keys    session.HeldKeys // likewise
}

// allows reports whether ev may do anything now.
func (i *input) allows(ev session.InputEvent) bool {
	return !i.shut.Load() && i.gate.InputAllowed(ev) && i.may()
}

func (i *input) Inject(ev session.InputEvent) error {
	h := i.hands
	h.mu.Lock()
	defer h.mu.Unlock()
	if !i.allows(ev) {
		return nil // dropped, never kept for later
	}
	now := h.now()
	if h.owed || h.owner != i || i.fingers.Silent(now) {
		if err := h.letGoLocked(); err != nil {
			return err
		}
		h.owner = i
	}
	if err := i.keys.Note(ev, now); err != nil {
		return err
	}
	todo, letGo := i.fingers.Take(ev, now)
	if letGo {
		return h.letGoLocked()
	}
	if err := i.applyLocked(ev, todo); err != nil || len(todo) == 0 {
		return err // a key that it would have lifted is down still
	}
	i.keys.Done(ev)
	return nil
}

// applyLocked injects what one event makes the mouse and the keyboard do.
func (i *input) applyLocked(ev session.InputEvent, todo []session.InputEvent) error {
	h := i.hands
	for n, in := range todo {
		if n > 0 && !i.allows(ev) {
			return h.letGoLocked() // control ended between the two
		}
		if err := h.injectLocked(in); err != nil {
			if errors.Is(err, session.ErrInputRefused) {
				return err // before anything was pressed
			}
			if in.Mods != 0 {
				h.owed = true // a modifier may be down, whatever was to go with it
			}
			switch in.Action {
			case "down":
				if in.Kind == "pointer" {
					i.fingers.Forget() // nothing is down
				}
			case "up", "click", "": // typed text and shortcuts have no action
				h.owed = true // it may be down still, and the viewer will not lift it again
			default:
				// A flick comes whole, and what is left of it is dropped.
				if todo[len(todo)-1].Action == "up" {
					h.owed = true
				}
			}
			return err
		}
	}
	return nil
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
