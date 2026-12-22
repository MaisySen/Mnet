package main

import (
	"errors"
	"sync"
	"time"

	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/fingers"
	"fintex.au/mnet/internal/session"
)

// liveInjector is an injector that a viewer's fingers, mouse and keyboard can
// work: it holds a button through a drag, with the modifiers of its press,
// turns the wheel both ways, knows every key and shortcut that session.CheckKey
// lets through, and lets go of all it holds when asked, where the mouse is. It
// holds no key: each "down" of one is a whole press.
type liveInjector interface {
	session.Injector
	ReleaseAll() error
}

// liveInputs is what a viewer hears that a host with a liveInjector takes.
var liveInputs = []string{session.ControlInputTouch, session.ControlInputText, session.ControlInputKeys}

// authorizedInjector is an injector that asks live again while it works, and
// stops when it says no.
type authorizedInjector interface {
	InjectAuthorized(ev session.InputEvent, live func() bool) error
}

// injectWhile is inj's Inject, for as long as live says so.
func injectWhile(inj session.Injector, live func() bool) func(session.InputEvent) error {
	if checked, ok := inj.(authorizedInjector); ok {
		return func(ev session.InputEvent) error { return checked.InjectAuthorized(ev, live) }
	}
	return inj.Inject
}

// inputRefused is an injector's word that it did not do what an event asks,
// as this computer cannot, or not now, and that it holds nothing for it. The
// grant goes on. The first characters of a text, or notches of a scroll, may
// have been done, when someone at the computer came between.
type inputRefused string

func (r inputRefused) Error() string { return string(r) }

// Is makes it a session.ErrInputRefused, which is what the session's own checks
// of an event say.
func (r inputRefused) Is(target error) bool { return target == session.ErrInputRefused }

// shownSize is the size of the picture that a session's viewer sees, which
// its events are in: that of the video while there is one.
func shownSize(cap session.Capturer) func() (int, int) {
	video, _ := cap.(interface{ VideoSize() (int, int) })
	return func() (int, int) {
		if video != nil {
			if w, h := video.VideoSize(); w > 0 {
				return w, h
			}
		}
		return cap.Geometry()
	}
}

// hand is what one viewer's events do with this computer's mouse and
// keyboard under one grant: its fingers read as a mouse, and what that holds
// down. Its owner lets one call in at a time.
type hand struct {
	size    func() (int, int) // of the picture shown
	release func() error      // lets go of everything

	w, h    int
	fingers fingers.Reader
	typing  time.Duration    // spent on texts, while what the viewer says waits
	keys    session.HeldKeys // by the viewer; on the computer none is down
	dirty   bool             // something may be held
	owed    bool             // it should have been let go already
}

func newHand(size func() (int, int), release func() error) *hand {
	return &hand{size: size, release: release}
}

// use injects what ev, which has passed the gate, does. allowed is asked
// again before each thing it does.
//
// The time in a hand is that of its viewer, which stands still while a text is
// typed: what the viewer says then waits, and is no silence.
func (h *hand) use(ev session.InputEvent, now time.Duration, allowed func() bool, inject func(session.InputEvent) error) error {
	now -= h.typing
	w, high := h.size()
	resized := w != h.w || high != h.h // what is held was pressed on another picture
	if resized || h.owed || h.fingers.Silent(now) {
		if err := h.letGo(); err != nil {
			return err
		}
	}
	if resized {
		h.w, h.h, h.fingers = w, high, fingers.New(w, high, false)
	}
	h.keys.Silent(now) // forgets those that are; there is nothing to lift for them
	if err := h.keys.Note(ev, now); err != nil {
		return err
	}
	todo, letGo := h.fingers.Take(ev, now)
	if letGo {
		return h.letGo()
	}
	for n, in := range todo {
		if n > 0 && !allowed() {
			return h.letGo() // control ended between the two
		}
		if err := h.do(in, inject); err != nil {
			// A flick comes whole, and what is left of it is dropped.
			if n > 0 && todo[len(todo)-1].Action == "up" {
				h.owed = true
			}
			return err
		}
	}
	h.keys.Done(ev)
	return nil
}

func (h *hand) do(ev session.InputEvent, inject func(session.InputEvent) error) error {
	began := bootclock.Running()
	err := inject(ev)
	if ev.Text != "" {
		h.typing += bootclock.Running() - began
	}
	if err != nil && ev.Action == "down" && ev.Kind == "pointer" {
		h.fingers.Forget() // nothing is down
	}
	if errors.Is(err, session.ErrInputRefused) {
		return err
	}
	if err != nil {
		// Something may be down now, and the viewer will not lift it.
		h.dirty, h.owed = true, true
		return err
	}
	if ev.Action == "down" && ev.Kind == "pointer" {
		h.dirty = true
	}
	return nil
}

func (h *hand) letGo() error {
	h.fingers.Forget()
	h.keys.Forget()
	if h.dirty {
		h.owed = true
		if err := h.release(); err != nil {
			return err
		}
	}
	h.dirty, h.owed = false, false
	return nil
}

// tick lets go for a viewer gone silent, and of what is owed.
func (h *hand) tick(now time.Duration) error {
	if h.owed || h.fingers.Silent(now-h.typing) {
		return h.letGo()
	}
	return nil
}

// handTick is how often held input is looked after.
const handTick = time.Second / 8

// grantedInput is the input of a headless session whose viewer may control:
// nobody is asked, so a request for control is allowed at once, for as long
// as the viewer may. What it does under that grant goes through the gate and
// reads as fingers. A viewer that never asks, as those from before control
// was asked for, keeps the input it always had.
type grantedInput struct {
	inj  liveInjector
	gate *session.HostControl
	may  func() bool
	quit chan struct{}
	done chan struct{}
	once sync.Once
	err  error

	mu      sync.Mutex
	hand    *hand
	unbound bool // something may be held from before the viewer asked
}

// grantControl offers m's viewer control through inj. The session closes the
// input it returns, and inj with it.
func grantControl(m *session.Mux, inj liveInjector, size func() (int, int), may func() bool) *grantedInput {
	g := &grantedInput{inj: inj, may: may, quit: make(chan struct{}), done: make(chan struct{}), hand: newHand(size, inj.ReleaseAll)}
	g.gate = session.NewGrantedHostControl(g.changed, may)
	g.gate.SetInputs(liveInputs)
	g.gate.Start(m)
	go g.watch()
	return g
}

// changed hears of a request and of its end.
func (g *grantedInput) changed(s session.ControlStatus) {
	switch s.State {
	case "pending": // after control was taken away; the viewer's access decides
		_ = g.gate.Decide(s.Session, s.Request, g.may())
	case "allowed": // its input counts under the grant now, that from before no more
		g.mu.Lock()
		if g.unbound {
			g.letGoUnbound()
		}
		g.mu.Unlock()
	case "declined":
		g.release()
	}
}

func (g *grantedInput) allows(ev session.InputEvent) bool { return g.gate.InputAllowed(ev) && g.may() }

func (g *grantedInput) Inject(ev session.InputEvent) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ev.ControlSession == "" && ev.ControlRequest == "" && g.gate.Snapshot().Request == "" {
		g.unbound = true
		return g.inj.Inject(ev)
	}
	if !g.allows(ev) {
		return nil
	}
	if g.unbound {
		g.letGoUnbound()
	}
	allowed := func() bool { return g.allows(ev) }
	return g.hand.use(ev, bootclock.Running(), allowed, injectWhile(g.inj, allowed))
}

// letGoUnbound lets go, once, of what the viewer held before it asked.
func (g *grantedInput) letGoUnbound() {
	g.unbound, g.hand.dirty = false, true
	_ = g.hand.letGo() // refused: watch goes on
}

func (g *grantedInput) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	_ = g.hand.letGo() // refused: watch goes on
}

// watch ends control when the viewer may no longer have it, and sees to it
// that nothing stays held, until the input is closed, which is as soon as the
// viewer goes.
func (g *grantedInput) watch() {
	defer close(g.done)
	tick := time.NewTicker(handTick)
	defer tick.Stop()
	for {
		select {
		case <-g.quit:
			return
		case <-tick.C:
		}
		if s := g.gate.Snapshot(); s.State == "allowed" && !g.may() {
			_ = g.gate.Revoke(s.Session, s.Request)
			g.release()
		}
		g.mu.Lock()
		_ = g.hand.tick(bootclock.Running())
		g.mu.Unlock()
	}
}

// Close lets go of everything and closes the injector, which ends a long text
// that is being typed.
func (g *grantedInput) Close() error {
	g.once.Do(func() {
		g.gate.End()
		if c, ok := g.inj.(interface{ Close() error }); ok {
			g.err = c.Close()
		}
		close(g.quit)
		<-g.done
	})
	return g.err
}
