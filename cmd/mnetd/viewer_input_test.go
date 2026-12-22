package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/fingers"
	"fintex.au/mnet/internal/session"
)

const fixtureKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

// inputLog writes down what an injector is told, a line for each call, and
// lets go of what it holds when it is asked to or closed, as the X11 one does.
type inputLog struct {
	mu     sync.Mutex
	lines  []string
	down   map[string]bool
	refuse map[string]bool // the actions that fail, "let go" among them
	soft   bool            // they fail without having done anything
	tries  int             // how often letting go failed
	closed bool
	syncs  int
}

func (l *inputLog) Inject(ev session.InputEvent) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.refuse[ev.Action] && l.soft {
		return inputRefused("refused")
	}
	if l.refuse[ev.Action] {
		return errors.New("refused")
	}
	what := ev.Button + ev.Key
	switch ev.Action {
	case "down":
		if l.down == nil {
			l.down = map[string]bool{}
		}
		if ev.Kind == "pointer" { // a key goes down and up at once
			l.down[what] = true
		}
	case "up":
		delete(l.down, what)
	}
	line := strings.Join(strings.Fields(ev.Kind+" "+ev.Action+" "+ev.Button+" "+ev.Key), " ")
	if ev.Kind == "pointer" {
		line += fmt.Sprintf(" %d,%d", ev.X, ev.Y)
	}
	if ev.Text != "" {
		line += fmt.Sprintf(" %q", ev.Text)
	}
	if ev.DX != 0 || ev.DY != 0 {
		line += fmt.Sprintf(" by %d,%d", ev.DX, ev.DY)
	}
	if ev.Fine {
		line += " fine"
	}
	if ev.Mods != 0 {
		line += " with " + ev.Mods.String()
	}
	if ev.ID != 0 || ev.FW != 0 || ev.FH != 0 {
		line += fmt.Sprintf(" finger %d on %dx%d", ev.ID, ev.FW, ev.FH)
	}
	l.lines = append(l.lines, line)
	return nil
}

func (l *inputLog) letGo() {
	if len(l.down) > 0 {
		l.lines, l.down = append(l.lines, "let go"), nil
	}
}

func (l *inputLog) ReleaseAll() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.refuse["let go"] {
		l.tries++
		return errors.New("refused")
	}
	l.letGo()
	return nil
}

func (l *inputLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	l.letGo()
	return nil
}

func (l *inputLog) got() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.lines)
}

func (l *inputLog) fail(actions ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refuse = map[string]bool{}
	for _, a := range actions {
		l.refuse[a] = true
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	eventuallyIn(t, 5*time.Second, what, ok)
}

// beforeSilence is too soon for the rule about silent viewers to have let go.
const beforeSilence = fingers.Silence * 3 / 4

func eventuallyIn(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(d); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("still waiting for %s", what)
		}
	}
}

// arrived waits until what was sent has reached the injector, by a text sent
// after it.
func (l *inputLog) arrived(t *testing.T, v *session.Viewer) {
	t.Helper()
	l.mu.Lock()
	l.syncs++
	text := fmt.Sprintf("sync %d", l.syncs)
	l.mu.Unlock()
	if err := v.SendInput(session.InputEvent{Kind: "key", Text: text}); err != nil {
		t.Fatal(err)
	}
	end := fmt.Sprintf("key %q", text)
	eventually(t, "the events", func() bool { return slices.Contains(l.got(), end) })
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = slices.DeleteFunc(l.lines, func(s string) bool { return s == end })
}

// take is what was injected for all that was sent. It forgets it.
func (l *inputLog) take(t *testing.T, v *session.Viewer) []string {
	t.Helper()
	l.arrived(t, v)
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.lines
	l.lines = nil
	return out
}

// finger is one event exactly as TouchForwarder.java and TouchForwarder.swift
// write it, against a picture of 1920 by 1080.
func finger(action string, id, x, y int) string { return fingerOn(action, id, x, y, 1920, 1080) }

func fingerOn(action string, id, x, y, fw, fh int) string {
	return fmt.Sprintf(`{"kind":"pointer","id":%d,"x":%d,"y":%d,"button":"left","action":"%s","fw":%d,"fh":%d}`, id, x, y, action, fw, fh)
}

func rightButton(event string) string { return strings.Replace(event, `"left"`, `"right"`, 1) }

// passes is a time that goes by between two events of a stream.
func passes(d time.Duration) string { return "+" + d.String() }

func bothFingers(x0, y0, x1, y1 int) []string {
	return []string{finger("move", 0, x0, y0), finger("move", 1, x1, y1)}
}

func stream(parts ...any) []string {
	var out []string
	for _, p := range parts {
		switch p := p.(type) {
		case string:
			out = append(out, p)
		case []string:
			out = append(out, p...)
		}
	}
	return out
}

func inputEvent(t *testing.T, event string) session.InputEvent {
	t.Helper()
	var ev session.InputEvent
	if err := json.Unmarshal([]byte(event), &ev); err != nil {
		t.Fatalf("%s: %v", event, err)
	}
	return ev
}

// hdFixtureScreen is a screen of an everyday size, or of the size size says.
type hdFixtureScreen struct {
	listenerFixtureScreen
	size *atomic.Uint64
}

func (s hdFixtureScreen) Geometry() (int, int) {
	if s.size != nil {
		n := s.size.Load()
		return int(n >> 32), int(uint32(n))
	}
	return 1920, 1080
}

// inputRig is a host with a viewer, and what it injects.
type inputRig struct {
	t   *testing.T
	v   *session.Viewer
	vc  *session.ViewerControl // nil for a viewer that knows no control
	log *inputLog

	peers  *atomic.Pointer[[]daemon.SessionPeer] // headless
	ui     *fixtureAttendedUI                    // attended
	active localPromptCall                       // attended
	kill   atomic.Value                          // attended, on a real X server: a func() error that kills the input process
	stop   func()                                // the host stops
	served <-chan struct{}                       // headless: the host's loop has returned
}

// send sends events as a viewer does, with the times of the test's own clock.
func (r *inputRig) send(events ...string) {
	r.t.Helper()
	for _, e := range events {
		if wait, isTime := strings.CutPrefix(e, "+"); isTime {
			d, err := time.ParseDuration(wait)
			if err != nil {
				r.t.Fatal(err)
			}
			r.log.arrived(r.t, r.v)
			bootclock.Skip(d)
			continue
		}
		ev := inputEvent(r.t, e)
		if r.vc != nil {
			if err := r.vc.BindInput(&ev); err != nil {
				r.t.Fatalf("%s: %v", e, err)
			}
		}
		ev.Clock = session.ViewerTime(1 + bootclock.Running().Milliseconds())
		if err := r.v.Mux.SendJSON(session.StreamInput, session.PriInteractive, ev); err != nil {
			r.t.Fatalf("%s: %v", e, err)
		}
	}
}

// allowAgain answers the next question about control. The window with End is
// there again too.
func (r *inputRig) allowAgain() {
	r.t.Helper()
	for asked := false; !asked; {
		select {
		case c := <-r.ui.calls:
			if asked = c.prompt.Kind == "control"; asked {
				time.Sleep(100 * time.Millisecond) // a person's; a stale question goes sooner
				if asked = c.ctx.Err() == nil; asked {
					c.answer <- "allow"
				}
			}
		case <-r.v.Mux.Closed():
			r.t.Fatal("viewing ended with control")
		case <-time.After(5 * time.Second):
			r.t.Fatal("control is not asked about again")
		}
	}
	waitAttended(r.t, r.vc, "allowed")
}

func (r *inputRig) ended() bool {
	select {
	case <-r.v.Mux.Closed():
		return true
	default:
		return false
	}
}

// headlessRig is a host that lets the viewer in and in control without
// asking. hello is what the viewer says; with a ViewerControl it hears of
// control, as phones and the browser viewer do.
func headlessRig(t *testing.T, hello session.Hello, listens bool, screen session.Capturer) *inputRig {
	t.Helper()
	return headlessRigWith(t, hello, listens, screen, func(l *inputLog) session.Injector { return l })
}

func headlessRigWith(t *testing.T, hello session.Hello, listens bool, screen session.Capturer, injector func(*inputLog) session.Injector) *inputRig {
	t.Helper()
	r := &inputRig{t: t, log: &inputLog{}, peers: &atomic.Pointer[[]daemon.SessionPeer]{}}
	r.allow(access.Control)
	host, addr, served := serveListenerFixture(t, 3*time.Second, nil, func(h *sessionHost) {
		h.peers = func() []daemon.SessionPeer { return *r.peers.Load() }
		h.trusted = func(*daemon.Doubt, bool, time.Duration) bool { return true }
		h.injector = func() (session.Injector, error) { return injector(r.log), nil }
		plain := h.capturer
		h.capturer = func(ctx context.Context, dir string) (session.Capturer, error) {
			if screen != nil {
				return screen, nil
			}
			c, err := plain(ctx, dir)
			return hdFixtureScreen{listenerFixtureScreen: c.(listenerFixtureScreen)}, err
		}
	})
	r.stop, r.served = host.owner.Close, served
	conn := dialListenerFixture(t, addr, "127.0.0.1")
	m, _, err := session.DialHello(conn, "viewer", nil, hello)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	if listens {
		r.vc = session.NewViewerControl(nil)
	}
	r.v = session.ConnectViewerWithOptions(m, session.ViewerOptions{Control: r.vc})
	return r
}

// controlledHeadless is a headless host and a viewer it gave control.
func controlledHeadless(t *testing.T) *inputRig {
	t.Helper()
	r := headlessRig(t, session.Hello{ControlV1: true}, true, nil)
	waitAttended(t, r.vc, "allowed")
	return r
}

// controlledAttended is an attended host whose person allowed control, of the
// pointer alone or whole.
func controlledAttended(t *testing.T, pointer bool) *inputRig {
	t.Helper()
	return controlledAttendedWith(t, pointer, func(l *inputLog) session.Injector { return l })
}

func controlledAttendedWith(t *testing.T, pointer bool, injector func(*inputLog) session.Injector) *inputRig {
	t.Helper()
	client, server := attendedPair(t, true)
	ctx, stop := context.WithCancel(context.Background())
	r := &inputRig{t: t, log: &inputLog{}, vc: session.NewViewerControl(nil), ui: &fixtureAttendedUI{make(chan localPromptCall, 8)}, stop: stop}
	r.v = session.ConnectViewerWithOptions(client, session.ViewerOptions{Control: r.vc})
	_, done := serveAttendedSession(ctx, server, "peer", true, r.ui, hdFixtureScreen{}, func() (session.Injector, error) { return injector(r.log), nil }, func() bool { return true }, nil)
	t.Cleanup(func() { client.Close(); stop(); <-done })
	r.active = takePrompt(t, r.ui, "active")
	if got := waitAttended(t, r.vc, "available").Inputs; len(got) != 0 {
		t.Fatalf("before anything is allowed the viewer hears of %q", got)
	}
	ask, scope := r.vc.Request, ""
	if pointer {
		ask, scope = r.vc.RequestPointer, session.ControlScopePointer
	}
	if err := ask(); err != nil {
		t.Fatal(err)
	}
	question := takePrompt(t, r.ui, "control")
	if question.prompt.Scope != scope {
		t.Fatalf("the person is asked about scope %q, want %q", question.prompt.Scope, scope)
	}
	question.answer <- "allow"
	waitAttended(t, r.vc, "allowed")
	return r
}

// eachHost runs a test against both hosts with control allowed.
func eachHost(t *testing.T, test func(t *testing.T, open func(*testing.T) *inputRig)) {
	t.Run("attended", func(t *testing.T) {
		test(t, func(t *testing.T) *inputRig { return controlledAttended(t, false) })
	})
	t.Run("headless", func(t *testing.T) { test(t, controlledHeadless) })
}

// landed is how long a finger that has moved waits for a second one.
const landed = "+80ms"

// The streams are those of the phones' viewers, the browser viewer and the
// older viewers. What each gesture is, is internal/fingers' and tested whole
// in internal/deskhost; here it must reach this host's injector, once, with
// the wheel in whole notches.
func TestViewersFingersAsMouseAndKeyboard(t *testing.T) {
	two := stream(finger("down", 0, 900, 600), finger("down", 1, 1100, 600))
	lift := func(x0, y0, x1, y1 int) []string {
		return stream(finger("up", 0, x0, y0), finger("up", 1, x1, y1))
	}
	rows := []struct {
		name         string
		events, want []string
	}{
		{"tap", stream(finger("down", 0, 960, 540), passes(80*time.Millisecond), finger("up", 0, 960, 540)), stream("pointer click left 960,540")},
		{"double tap, not quite on one spot", stream(finger("down", 0, 960, 540), finger("up", 0, 960, 541), passes(100*time.Millisecond), finger("down", 0, 970, 548), finger("up", 0, 970, 548)),
			stream("pointer click left 960,540", "pointer click left 960,540")},
		{"long press", stream(finger("down", 0, 960, 540), passes(500*time.Millisecond), finger("up", 0, 962, 541)), stream("pointer click right 960,540")},
		{"drag", stream(finger("down", 0, 100, 100), finger("move", 0, 110, 100), finger("move", 0, 150, 120), finger("move", 0, 300, 400), finger("up", 0, 105, 104)),
			stream("pointer down left 100,100", "pointer move left 150,120", "pointer move left 300,400", "pointer up left 105,104")},
		{"long press, then a drag", stream(finger("down", 0, 100, 100), passes(time.Second), finger("move", 0, 100, 100), finger("move", 0, 140, 100), finger("up", 0, 300, 100)),
			stream("pointer down left 100,100", "pointer move left 140,100", "pointer up left 300,100")},
		{"flick, its moves dropped on the way", stream(finger("down", 0, 100, 100), finger("up", 0, 900, 100)), stream("pointer down left 100,100", "pointer up left 900,100")},
		{"the second finger lands while the first moves", stream(finger("down", 0, 900, 600), finger("move", 0, 900, 550), finger("down", 1, 1100, 550), bothFingers(900, 460, 1100, 460), lift(900, 460, 1100, 460)),
			stream("pointer move 1000,550", "pointer scroll 1000,550 by 0,1")},
		{"tap cancelled", stream(finger("down", 0, 100, 100), finger("cancel", 0, 100, 100), finger("up", 0, 100, 100)), nil},
		{"drag cancelled", stream(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100), finger("cancel", 0, 300, 100), finger("move", 0, 400, 100)),
			stream("pointer down left 100,100", "pointer move left 300,100", "let go")},
		{"two fingers up", stream(two, bothFingers(900, 510, 1100, 510), bothFingers(900, 330, 1100, 330), lift(900, 330, 1100, 330)),
			stream("pointer move 1000,600", "pointer scroll 1000,600 by 0,1", "pointer scroll 1000,600 by 0,2")},
		{"two fingers down", stream(two, bothFingers(900, 690, 1100, 690), lift(900, 690, 1100, 690)), stream("pointer move 1000,600", "pointer scroll 1000,600 by 0,-1")},
		{"two fingers left", stream(two, bothFingers(810, 600, 1010, 600), lift(810, 600, 1010, 600)), stream("pointer move 1000,600", "pointer scroll 1000,600 by 1,0")},
		{"two fingers right", stream(two, bothFingers(990, 600, 1190, 600), lift(990, 600, 1190, 600)), stream("pointer move 1000,600", "pointer scroll 1000,600 by -1,0")},
		{"two fingers tap", stream(two, lift(900, 600, 1100, 600)), nil},
		{"pinch", stream(two, bothFingers(850, 600, 1150, 600), bothFingers(700, 600, 1300, 600), lift(700, 600, 1300, 600)), nil},
		{"made against another picture", stream(fingerOn("down", 0, 100, 100, 1080, 1920), fingerOn("move", 0, 200, 100, 1080, 1920), fingerOn("up", 0, 200, 100, 1080, 1920)), nil},
		{"drag that ends on another picture", stream(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100), fingerOn("up", 0, 900, 900, 1080, 1920)),
			stream("pointer down left 100,100", "pointer move left 300,100", "let go")},
		{"typing", stream(`{"kind":"key","text":"héllo 😀"}`, `{"key":"enter","kind":"key"}`, `{"kind":"key","key":"backspace"}`, `{"kind":"key","text":"a\nb"}`),
			stream(`key "héllo 😀"`, "key enter", "key backspace", `key "a\nb"`)},
		{"a key held", stream(`{"kind":"key","action":"down","key":"backspace"}`, `{"kind":"key","action":"up","key":"backspace"}`), stream("key down backspace", "key up backspace")},
		{"a phone's own buttons", stream(`{"kind":"nav","key":"back"}`, `{"kind":"nav","key":"home"}`), nil},
		{"older phone", stream(`{"kind":"pointer","x":30,"y":40,"button":"left","action":"click"}`, `{"kind":"pointer","action":"scroll","dy":1}`), stream("pointer click left 30,40", "pointer scroll 0,0 by 0,1")},
		{"older desktop viewer", stream(`{"kind":"pointer","action":"move","x":5,"y":6}`, `{"kind":"pointer","action":"down","button":"left","x":5,"y":6}`, passes(3*time.Second), `{"kind":"pointer","action":"up","button":"left","x":7,"y":7}`),
			stream("pointer move 5,6", "pointer down left 5,6", "pointer up left 7,7")},
		// The last rows: a viewer that moves with no button held has a mouse.
		{"browser viewer's mouse", stream(`{"kind":"pointer","action":"move","x":100,"y":100,"fw":1920,"fh":1080}`, finger("down", 0, 101, 100), finger("move", 0, 103, 100), finger("up", 0, 104, 100)),
			stream("pointer move 100,100", "pointer down left 101,100", "pointer move left 103,100", "pointer up left 104,100")},
		{"its right button and wheel", stream(rightButton(finger("down", 0, 50, 50)), rightButton(finger("up", 0, 52, 50)), `{"kind":"pointer","action":"scroll","x":1,"y":2,"dx":1,"dy":-3,"fw":1920,"fh":1080}`),
			stream("pointer down right 50,50", "pointer up right 52,50", "pointer scroll 1,2 by 1,-3")},
		{"modifiers with the mouse", stream(`{"kind":"pointer","action":"down","button":"left","x":9,"y":9,"mods":["ctrl","shift"],"fw":1920,"fh":1080}`, finger("up", 0, 9, 9), `{"kind":"pointer","action":"scroll","x":1,"y":2,"dy":1,"mods":["ctrl"],"fw":1920,"fh":1080}`),
			stream("pointer down left 9,9 with ctrl+shift", "pointer up left 9,9", "pointer scroll 1,2 by 0,1 with ctrl")},
		{"keys and shortcuts", stream(`{"kind":"key","key":"f5"}`, `{"kind":"key","key":"c","mods":["ctrl"]}`, `{"kind":"key","key":"meta"}`),
			stream("key f5", "key c with ctrl", "key meta")},
		// The host does not say why it takes a release of nothing for nothing.
		{"a key that repeats, and one that is not held", stream(`{"kind":"key","key":"left","action":"down"}`, `{"kind":"key","key":"left","action":"down"}`, `{"kind":"key","key":"right","action":"up"}`, `{"kind":"key","key":"left","action":"up"}`, `{"kind":"key","key":"left","action":"up"}`),
			stream("key down left", "key down left", "key up left")},
		{"a key that fell silent", stream(`{"kind":"key","key":"left","action":"down"}`, passes(session.KeySilence), `{"kind":"key","key":"left","action":"up"}`), stream("key down left")},
	}
	eachHost(t, func(t *testing.T, open func(*testing.T) *inputRig) {
		r := open(t)
		if got := r.vc.Snapshot().Inputs; !slices.Equal(got, []string{"touch", "text", "keys"}) {
			t.Errorf("the viewer hears of %q", got)
		}
		for _, c := range rows {
			bootclock.Skip(time.Second) // two rows are never a double tap
			r.send(c.events...)
			if got := r.log.take(t, r.v); !slices.Equal(got, c.want) {
				t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
			}
		}
	})
}

// A grant of the pointer alone: whole clicks, moves and single notches, as
// they come, and nothing else.
func TestPointerGrantTakesNoFingers(t *testing.T) {
	r := controlledAttended(t, true)
	if got := r.vc.Snapshot().Inputs; len(got) != 0 {
		t.Fatalf("the viewer hears of %q", got)
	}
	grant := r.vc.Snapshot()
	raw := func(event string) {
		ev := inputEvent(t, event)
		ev.ControlSession, ev.ControlRequest = grant.Session, grant.Request
		if err := r.v.Mux.SendJSON(session.StreamInput, session.PriInteractive, ev); err != nil {
			t.Fatal(err)
		}
	}
	raw(finger("down", 0, 100, 100))
	raw(finger("up", 0, 100, 100))
	raw(finger("click", 0, 100, 100))
	raw(`{"kind":"pointer","action":"down","button":"left","x":1,"y":1}`)
	raw(`{"kind":"key","text":"a"}`)
	raw(`{"kind":"key","key":"enter"}`)
	raw(`{"kind":"pointer","action":"scroll","dy":2}`)
	raw(`{"kind":"pointer","action":"move","x":3,"y":4}`)
	raw(`{"kind":"pointer","action":"scroll","dy":-1}`)
	raw(`{"kind":"pointer","action":"click","button":"right","x":5,"y":6}`)
	want := []string{"pointer move 3,4", "pointer scroll 0,0 by 0,-1", "pointer click right 5,6"}
	eventually(t, "the click", func() bool { return len(r.log.got()) >= len(want) })
	if got := r.log.got(); !slices.Equal(got, want) {
		t.Fatalf("injected %q, want %q", got, want)
	}
}

// What a host takes is said of the grant there is, and of no other.
func TestAttendedInputsBelongToTheWholeGrant(t *testing.T) {
	r := controlledAttended(t, false)
	r.active.answer <- "pause"
	var resume localPromptCall
	for range 2 {
		if c := <-r.ui.calls; c.prompt.Kind == "active" {
			r.active = c
		} else {
			resume = c
		}
	}
	eventually(t, "a pause without inputs", func() bool { s := r.vc.Snapshot(); return s.State == "paused" && len(s.Inputs) == 0 })
	resume.answer <- "allow"
	if got := waitAttended(t, r.vc, "allowed").Inputs; !slices.Equal(got, []string{"touch", "text", "keys"}) {
		t.Fatalf("resumed with %q", got)
	}
	r.active.answer <- "revoke"
	r.active = takePrompt(t, r.ui, "active")
	eventually(t, "a revocation without inputs", func() bool { s := r.vc.Snapshot(); return s.State == "revoked" && len(s.Inputs) == 0 })
	if err := r.vc.RequestPointer(); err != nil {
		t.Fatal(err)
	}
	takePrompt(t, r.ui, "control").answer <- "allow"
	if got := waitAttended(t, r.vc, "allowed").Inputs; len(got) != 0 {
		t.Fatalf("the pointer alone was allowed, and the viewer hears of %q", got)
	}
}

// Viewers that never ask for control keep the input they have on a headless
// host: those that do not know control, and one that says it does but leaves
// the channel alone. Their events reach the injector as they are.
func TestHeadlessViewersThatNeverAsk(t *testing.T) {
	for _, c := range []struct {
		name  string
		hello session.Hello
	}{
		{"knows no control", session.Hello{}},
		{"leaves the channel alone", session.Hello{ControlV1: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := headlessRig(t, c.hello, false, nil)
			r.send(`{"kind":"pointer","action":"move","x":5,"y":6}`, `{"kind":"pointer","action":"down","button":"left","x":5,"y":6}`, `{"kind":"pointer","action":"move","x":7,"y":8}`,
				`{"kind":"pointer","action":"up","button":"left","x":7,"y":8}`, `{"kind":"pointer","action":"click","x":1,"y":2}`, `{"kind":"pointer","action":"scroll","dy":-1}`, `{"kind":"key","text":"a"}`, finger("down", 1, 9, 9))
			want := []string{"pointer move 5,6", "pointer down left 5,6", "pointer move 7,8", "pointer up left 7,8", "pointer click 1,2", "pointer scroll 0,0 by 0,-1", `key "a"`, "pointer down left 9,9 finger 1 on 1920x1080"}
			if got := r.log.take(t, r.v); !slices.Equal(got, want) {
				t.Fatalf("injected %q\nwant %q", got, want)
			}
			// What it holds goes with it.
			r.v.Mux.Close()
			eventually(t, "the end", func() bool { return slices.Equal(r.log.got(), []string{"let go"}) })
		})
	}
	// A viewer whose hello does not know control is offered none.
	r := headlessRig(t, session.Hello{}, true, nil)
	eventually(t, "a screen", func() bool { return r.v.Geometry() != nil })
	if st := r.vc.Snapshot(); st.State != "unavailable" {
		t.Fatalf("offered %+v", st)
	}
	// Today's desktop viewers want a person at the host, and still get none.
	conn := dialListenerFixture(t, r.v.Mux.PeerAddr(), "127.0.0.1")
	if m, err := session.DialAttendedView(conn, "viewer", nil); err == nil {
		m.Close()
		t.Fatal("a headless host passed for an attended one")
	}
}

// oldControl answers the control channel as Mnet 0.10 and 0.11 did: they do
// not know that a request may be allowed without asking, and make none by
// themselves.
type oldControl struct {
	mu    sync.Mutex
	s     session.Stream
	id    string
	state string
}

func (o *oldControl) handle(s session.Stream) {
	var open struct{ Kind, Session string }
	if json.Unmarshal(s.OpenJSON, &open) != nil || open.Kind != "mnet-control-v1" {
		return
	}
	o.mu.Lock()
	o.s, o.id = s, open.Session
	o.mu.Unlock()
	go func() {
		for {
			f, err := s.Recv(0)
			if err != nil {
				return
			}
			var m struct{ State string }
			_ = json.Unmarshal(f.Payload, &m)
			o.mu.Lock()
			o.state = m.State
			o.mu.Unlock()
		}
	}()
}

func (o *oldControl) is(state string) func() bool {
	return func() bool { o.mu.Lock(); defer o.mu.Unlock(); return o.state == state }
}

// The viewer hears that it has control before the host's own code does. Its
// first press may come in between, and must not be let go with what it held
// from before.
func TestFirstPressBeforeTheHostHearsOfTheGrant(t *testing.T) {
	client, server := attendedPair(t, true)
	log, heard := &inputLog{}, make(chan session.ControlStatus, 1)
	g := &grantedInput{inj: log, may: func() bool { return true }}
	g.hand = newHand(hdFixtureScreen{}.Geometry, log.ReleaseAll)
	g.gate = session.NewGrantedHostControl(func(s session.ControlStatus) { heard <- s }, g.may)
	g.gate.SetInputs(liveInputs)
	vc := session.NewViewerControl(nil)
	client.OnStream(vc.Handle)
	inject := func(ev session.InputEvent) {
		if err := g.Inject(ev); err != nil {
			t.Fatal(err)
		}
	}
	inject(inputEvent(t, `{"kind":"pointer","x":10,"y":10,"button":"left","action":"down"}`))
	g.gate.Start(server) // the viewer asks as soon as it can
	waitAttended(t, vc, "allowed")
	press := inputEvent(t, `{"kind":"key","key":"enter","action":"down"}`)
	if err := vc.BindInput(&press); err != nil {
		t.Fatal(err)
	}
	inject(press)
	g.changed(<-heard)
	if got := log.got(); !slices.Equal(got, []string{"pointer down left 10,10", "let go", "key down enter"}) {
		t.Fatalf("injected %q", got)
	}
}

func TestHeadlessOlderViewerAsksItself(t *testing.T) {
	r := headlessRig(t, session.Hello{ControlV1: true}, false, nil)
	// The rig's viewer leaves the channel alone; this one of 0.11 does not.
	r.v.Mux.Close()
	conn := dialListenerFixture(t, r.v.Mux.PeerAddr(), "127.0.0.1")
	m, _, err := session.DialHello(conn, "viewer", nil, session.Hello{ControlV1: true})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	old := &oldControl{}
	m.OnStream(old.handle)
	eventually(t, "the offer", old.is("available"))
	send := func(ev session.InputEvent) {
		if err := m.SendJSON(session.StreamInput, session.PriInteractive, ev); err != nil {
			t.Fatal(err)
		}
	}
	send(inputEvent(t, `{"kind":"pointer","x":10,"y":10,"button":"left","action":"down"}`))
	eventually(t, "the press from before it asked", func() bool { return len(r.log.got()) == 1 })
	const request = "00112233445566778899aabbccddeeff"
	if err := m.SendJSON(old.s.ID, session.PriInteractive, map[string]string{"kind": "mnet-control-v1", "session": old.id, "request": request, "state": "request"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "control", old.is("allowed"))
	// Also when it does nothing more: what it held before is let go.
	eventually(t, "the release", func() bool { return len(r.log.got()) == 2 })
	tap := inputEvent(t, `{"kind":"pointer","x":30,"y":40,"button":"left","action":"click"}`)
	// It has asked: from here on only what it does under the grant counts.
	send(session.InputEvent{Kind: "key", Text: "unbound"})
	tap.ControlSession, tap.ControlRequest = old.id, request
	send(tap)
	eventually(t, "the tap", func() bool { return len(r.log.got()) > 2 })
	if got := r.log.got(); !slices.Equal(got, []string{"pointer down left 10,10", "let go", "pointer click left 30,40"}) {
		t.Fatalf("injected %q", got)
	}
}

func (r *inputRig) allow(level access.Level) {
	r.peers.Store(&[]daemon.SessionPeer{{Name: "viewer", IPv4: "127.0.0.1", PublicKey: fixtureKey, Workspace: true, TheirAccess: level.String()}})
}

// Control that is taken away ends at once and the viewer hears of it; the
// picture goes on. It can come back, as nobody at the host said no.
func TestHeadlessControlEndsWithItsAccess(t *testing.T) {
	r := controlledHeadless(t)
	r.send(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100))
	eventually(t, "the drag", func() bool { return len(r.log.got()) == 2 })
	grant := r.vc.Snapshot()
	r.allow(access.View)
	eventuallyIn(t, beforeSilence, "the release", func() bool { return len(r.log.got()) == 3 })
	waitAttended(t, r.vc, "revoked")
	late := inputEvent(t, `{"kind":"key","text":"late"}`)
	late.ControlSession, late.ControlRequest = grant.Session, grant.Request
	_ = r.v.Mux.SendJSON(session.StreamInput, session.PriInteractive, late)
	_ = r.v.Mux.SendJSON(session.StreamInput, session.PriInteractive, session.InputEvent{Kind: "key", Text: "unbound"})
	if err := r.vc.Request(); err != nil {
		t.Fatal(err)
	}
	waitAttended(t, r.vc, "declined")
	r.allow(access.Control)
	if err := r.vc.Request(); err != nil {
		t.Fatal(err)
	}
	if got := waitAttended(t, r.vc, "allowed").Inputs; !slices.Equal(got, []string{"touch", "text", "keys"}) {
		t.Fatalf("back with %q", got)
	}
	r.log.arrived(t, r.v)
	if got, want := r.log.got(), stream("pointer down left 100,100", "pointer move left 300,100", "let go"); !slices.Equal(got, want) {
		t.Fatalf("injected %q, want %q", got, want)
	}
	if r.ended() {
		t.Fatal("viewing ended with control")
	}
	r.peers.Store(&[]daemon.SessionPeer{})
	eventually(t, "the end of a viewer that is no peer", r.ended)
}

// A viewer that may only view is offered no control.
func TestHeadlessOffersControlToThoseWhoMay(t *testing.T) {
	r := &inputRig{t: t}
	_, addr := startListenerFixtureWith(t, 3*time.Second, nil, func(h *sessionHost) {
		h.peers = func() []daemon.SessionPeer {
			return []daemon.SessionPeer{{Name: "viewer", IPv4: "127.0.0.1", PublicKey: fixtureKey, Workspace: true, TheirAccess: access.View.String()}}
		}
		h.trusted = func(*daemon.Doubt, bool, time.Duration) bool { return true }
		h.injector = func() (session.Injector, error) { return &inputLog{}, nil }
	})
	m, _, err := session.DialHello(dialListenerFixture(t, addr, "127.0.0.1"), "viewer", nil, session.Hello{ControlV1: true})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	r.vc = session.NewViewerControl(nil)
	r.v = session.ConnectViewerWithOptions(m, session.ViewerOptions{Control: r.vc})
	eventually(t, "a screen", func() bool { return r.v.Geometry() != nil })
	time.Sleep(50 * time.Millisecond)
	if st := r.vc.Snapshot(); st.State != "unavailable" {
		t.Fatalf("offered %+v", st)
	}
}

// Whatever ends a drag, the button is let go, once.
func TestHeldInputIsLetGo(t *testing.T) {
	eachHost(t, func(t *testing.T, open func(*testing.T) *inputRig) {
		ends := []struct {
			name  string
			only  string // the host it can happen on
			end   func(*inputRig)
			state string // of control afterwards, "" when the session is over
		}{
			{"silence", "", func(*inputRig) { bootclock.Skip(fingers.Silence) }, "allowed"},
			{"the viewer gives control back", "", func(r *inputRig) { _ = r.vc.Withdraw() }, "declined"},
			{"the viewer goes", "", func(r *inputRig) { r.v.Mux.Close() }, ""},
			{"the host stops", "", func(r *inputRig) { r.stop() }, ""},
			{"access is withdrawn", "headless", func(r *inputRig) { r.peers.Store(&[]daemon.SessionPeer{}) }, ""},
			{"control is paused", "attended", func(r *inputRig) { r.active.answer <- "pause" }, "paused"},
			{"control is revoked", "attended", func(r *inputRig) { r.active.answer <- "revoke" }, "revoked"},
		}
		for _, held := range []struct {
			name   string
			events []string
			want   []string
		}{
			{"a drag", stream(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100)), stream("pointer down left 100,100", "pointer move left 300,100", "let go")},
			{"a press with Ctrl, of a viewer that says no size", stream(`{"kind":"pointer","action":"down","button":"left","x":100,"y":100,"mods":["ctrl"]}`), stream("pointer down left 100,100 with ctrl", "let go")},
		} {
			for _, c := range ends {
				if c.only != "" && !strings.HasSuffix(t.Name(), c.only) {
					continue
				}
				t.Run(held.name+", "+c.name, func(t *testing.T) {
					r := open(t)
					r.send(held.events...)
					eventually(t, "the press", func() bool { return len(r.log.got()) == len(held.want)-1 })
					c.end(r)
					eventuallyIn(t, beforeSilence, "the release", func() bool { return len(r.log.got()) >= len(held.want) })
					if got := r.log.got(); !slices.Equal(got, held.want) {
						t.Fatalf("injected %q, want %q", got, held.want)
					}
					if c.state == "" {
						eventually(t, "the end", r.ended)
						return
					}
					waitAttended(t, r.vc, c.state)
					if c.state != "allowed" {
						return
					}
					// What the finger still does is nothing, until it lands again.
					r.log.take(t, r.v)
					r.send(finger("move", 0, 400, 100), finger("up", 0, 400, 100), finger("down", 0, 50, 50), finger("up", 0, 50, 50))
					if got := r.log.take(t, r.v); !slices.Equal(got, stream("pointer click left 50,50")) {
						t.Fatalf("afterwards %q", got)
					}
				})
			}
		}
	})
}

// A finger that waits and is forgotten never clicks.
func TestSilentFingerNeverClicks(t *testing.T) {
	eachHost(t, func(t *testing.T, open func(*testing.T) *inputRig) {
		r := open(t)
		r.send(finger("down", 0, 100, 100), passes(fingers.Silence), finger("up", 0, 100, 100))
		r.send(finger("down", 0, 100, 100), finger("move", 0, 300, 100), passes(fingers.Silence), finger("up", 0, 300, 100))
		if got := r.log.take(t, r.v); len(got) != 0 {
			t.Fatalf("injected %q", got)
		}
	})
}

// A release that the system refuses is owed, and tried until it works, with
// nothing pressed meanwhile.
func TestRefusedReleaseIsOwed(t *testing.T) {
	for name, end := range map[string]func(*inputRig){
		"up": func(r *inputRig) {
			r.log.fail("up", "let go")
			r.send(finger("up", 0, 300, 100), finger("down", 0, 50, 50), finger("up", 0, 50, 50))
		},
		"silence": func(r *inputRig) {
			r.log.fail("let go")
			bootclock.Skip(fingers.Silence)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := controlledHeadless(t)
			r.send(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100))
			eventually(t, "the drag", func() bool { return len(r.log.got()) == 2 })
			end(r)
			eventually(t, "more than one try", func() bool { r.log.mu.Lock(); defer r.log.mu.Unlock(); return r.log.tries > 3 })
			want := stream("pointer down left 100,100", "pointer move left 300,100")
			if got := r.log.got(); !slices.Equal(got, want) {
				t.Fatalf("injected %q while a release is owed", got)
			}
			r.log.fail()
			eventually(t, "the release", func() bool { return slices.Equal(r.log.got(), append(want, "let go")) })
			r.log.take(t, r.v)
			r.send(finger("down", 0, 50, 50), finger("up", 0, 50, 50))
			if got := r.log.take(t, r.v); !slices.Equal(got, stream("pointer click left 50,50")) {
				t.Fatalf("afterwards %q", got)
			}
		})
	}
}

// slowRelease is an injector whose end takes its time, as an X server or a
// tool can.
type slowRelease struct {
	*inputLog
	until chan struct{}
}

func (s slowRelease) Close() error { <-s.until; return s.inputLog.Close() }

// The process ends when the host's loop has returned, and what is still down
// then stays down: the loop waits until each viewer's input is let go, also
// that of a viewer that never asked for control.
func TestHostStopWaitsForHeldInput(t *testing.T) {
	for name, hello := range map[string]session.Hello{"with a grant": {ControlV1: true}, "without": {}} {
		t.Run(name, func(t *testing.T) {
			until := make(chan struct{})
			release := sync.OnceFunc(func() { close(until) })
			r := headlessRigWith(t, hello, hello.ControlV1, nil, func(l *inputLog) session.Injector { return slowRelease{l, until} })
			t.Cleanup(release)
			if hello.ControlV1 {
				waitAttended(t, r.vc, "allowed")
			}
			r.send(finger("down", 0, 100, 100))
			r.send(landed, finger("move", 0, 300, 100))
			eventually(t, "the drag", func() bool { return len(r.log.got()) == 2 })
			r.stop()
			select {
			case <-r.served:
				t.Fatal("the host is gone and its button still down")
			case <-time.After(200 * time.Millisecond):
			}
			release()
			eventually(t, "the end of the host", func() bool {
				select {
				case <-r.served:
					return true
				default:
					return false
				}
			})
			if got := r.log.got(); got[len(got)-1] != "let go" {
				t.Fatalf("injected %q", got)
			}
		})
	}
}

// A capture that never ends holds up neither the release nor, for long, the
// end of the process.
func TestHostStopDoesNotWaitForeverForCapture(t *testing.T) {
	until := make(chan struct{})
	r := headlessRig(t, session.Hello{}, false, slowToClose{until: until})
	t.Cleanup(func() { close(until) })
	r.send(`{"kind":"pointer","action":"down","button":"left","x":5,"y":6}`)
	eventually(t, "the press", func() bool { return len(r.log.got()) == 1 })
	r.stop()
	eventuallyIn(t, time.Second, "the release", func() bool { return len(r.log.got()) == 2 })
	select {
	case <-r.served:
	case <-time.After(headlessStopLimit + 3*time.Second):
		t.Fatal("the host waits for ever")
	}
}

// slowTyper takes a text until typed says so, or for as long as it may.
type slowTyper struct {
	*inputLog
	typed chan struct{}
}

func (s slowTyper) InjectAuthorized(ev session.InputEvent, live func() bool) error {
	if ev.Text != "a long text" {
		return s.inputLog.Inject(ev)
	}
	_ = s.inputLog.Inject(session.InputEvent{Kind: "key", Text: "begun"})
	for end := time.Now().Add(20 * time.Second); live(); time.Sleep(time.Millisecond) {
		select {
		case <-s.typed:
			return nil
		default:
		}
		if time.Now().After(end) {
			return nil
		}
	}
	return errAttendedInputRetired
}

// A text can take seconds to type. The end of control does not wait for it,
// and neither does the release of what the viewer holds. That viewing goes on
// is the input process's doing: see TestX11AttendedControlEndsInTheMiddle.
func TestEndOfControlInterruptsAText(t *testing.T) {
	for _, c := range []struct {
		name     string
		attended bool
		end      func(*inputRig)
		state    string
	}{
		{"pause", true, func(r *inputRig) { r.active.answer <- "pause" }, "paused"},
		{"revoke", true, func(r *inputRig) { r.active.answer <- "revoke" }, "revoked"},
		{"withdrawn, attended", true, func(r *inputRig) { _ = r.vc.Withdraw() }, "declined"},
		{"withdrawn, headless", false, func(r *inputRig) { _ = r.vc.Withdraw() }, "declined"},
		{"access lowered", false, func(r *inputRig) { r.allow(access.View) }, "revoked"},
	} {
		t.Run(c.name, func(t *testing.T) {
			slow := func(l *inputLog) session.Injector { return slowTyper{l, nil} }
			var r *inputRig
			if c.attended {
				r = controlledAttendedWith(t, false, slow)
			} else {
				r = headlessRigWith(t, session.Hello{ControlV1: true}, true, nil, slow)
				waitAttended(t, r.vc, "allowed")
			}
			r.send(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100), `{"kind":"key","text":"a long text"}`)
			begun := stream("pointer down left 100,100", "pointer move left 300,100", `key "begun"`)
			eventually(t, "the text", func() bool { return slices.Equal(r.log.got(), begun) })
			c.end(r)
			eventuallyIn(t, beforeSilence, "the release", func() bool { return slices.Equal(r.log.got(), append(begun, "let go")) })
			waitAttended(t, r.vc, c.state)
		})
	}
}

// What a viewer says while its text is typed waits behind the text. That time
// is not silence, and the finger it still holds goes on after it.
func TestTypingIsNotTheViewersSilence(t *testing.T) {
	for _, attended := range []bool{false, true} {
		t.Run(map[bool]string{false: "headless", true: "attended"}[attended], func(t *testing.T) {
			typed := make(chan struct{})
			slow := func(l *inputLog) session.Injector { return slowTyper{l, typed} }
			var r *inputRig
			if attended {
				r = controlledAttendedWith(t, false, slow)
			} else {
				r = headlessRigWith(t, session.Hello{ControlV1: true}, true, nil, slow)
				waitAttended(t, r.vc, "allowed")
			}
			r.send(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100))
			want := stream("pointer down left 100,100", "pointer move left 300,100")
			for range 2 {
				r.send(`{"kind":"key","text":"a long text"}`)
				want = append(want, `key "begun"`)
				eventually(t, "the text", func() bool { return slices.Equal(r.log.got(), want) })
				bootclock.Skip(fingers.Silence + time.Second)
				typed <- struct{}{}
				time.Sleep(3 * handTick)
			}
			r.send(finger("move", 0, 400, 100))
			want = append(want, "pointer move left 400,100")
			eventually(t, "the rest of the drag", func() bool { return len(r.log.got()) == len(want) })
			bootclock.Skip(fingers.Silence)
			want = append(want, "let go") // now it is silent
			eventually(t, "the release", func() bool { return len(r.log.got()) == len(want) })
			if got := r.log.got(); !slices.Equal(got, want) {
				t.Fatalf("injected %q, want %q", got, want)
			}
		})
	}
}

// Input can take a moment to end. A viewer that asks again in that moment gets
// its question, and an answer given in that moment counts.
func TestAskingAgainWhileInputEnds(t *testing.T) {
	for _, action := range []string{"pause", "revoke"} {
		t.Run(action, func(t *testing.T) {
			until := make(chan struct{})
			release := sync.OnceFunc(func() { close(until) })
			r := controlledAttendedWith(t, false, func(l *inputLog) session.Injector { return slowRelease{l, until} })
			t.Cleanup(release)
			r.active.answer <- action
			waitAttended(t, r.vc, action+"d")
			if action == "pause" {
				if err := r.vc.Withdraw(); err != nil {
					t.Fatal(err)
				}
				waitAttended(t, r.vc, "declined")
			}
			if err := r.vc.Request(); err != nil {
				t.Fatal(err)
			}
			time.AfterFunc(500*time.Millisecond, release) // after the answer
			r.allowAgain()
		})
	}
}

// slowToClose is a screen whose capture takes its time to end.
type slowToClose struct {
	hdFixtureScreen
	until chan struct{}
}

func (s slowToClose) Close() error { <-s.until; return nil }

// What a viewer held does not wait for the end of the capture, and neither
// does the end of its input.
func TestViewerThatGoesHoldsNothingWhileCaptureEnds(t *testing.T) {
	until := make(chan struct{})
	r := headlessRig(t, session.Hello{ControlV1: true}, true, slowToClose{until: until})
	t.Cleanup(func() { close(until) }) // before the host's, which waits for it
	waitAttended(t, r.vc, "allowed")
	r.send(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100))
	eventually(t, "the drag", func() bool { return len(r.log.got()) == 2 })
	r.v.Mux.Close()
	eventuallyIn(t, beforeSilence, "the release", func() bool { return slices.Equal(r.log.got()[2:], []string{"let go"}) })
	closed := func() bool { r.log.mu.Lock(); defer r.log.mu.Unlock(); return r.log.closed }
	eventually(t, "the end of the injector", closed)
}

// A press that the computer refused holds nothing, so the finger that made it
// drags nothing and lifts nothing.
func TestRefusedPressIsForgotten(t *testing.T) {
	r := controlledHeadless(t)
	r.log.soft = true
	r.log.fail("down")
	r.send(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100), finger("move", 0, 400, 100), finger("up", 0, 400, 100))
	r.send(finger("down", 0, 50, 50), finger("up", 0, 50, 50))
	if got := r.log.take(t, r.v); !slices.Equal(got, stream("pointer click left 50,50")) {
		t.Fatalf("injected %q", got)
	}
}

// A refused key, or a refused move of a finger that is still down, is no
// reason to drop what it drags.
func TestRefusedEventLeavesTheDrag(t *testing.T) {
	eachHost(t, func(t *testing.T, open func(*testing.T) *inputRig) {
		r := open(t)
		r.log.soft = true
		r.log.fail("move")
		r.send(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100))
		r.log.arrived(t, r.v)
		r.log.fail("down", "up")
		r.send(`{"kind":"key","action":"down","key":"enter"}`, `{"kind":"key","action":"up","key":"enter"}`)
		r.log.arrived(t, r.v)
		r.log.fail()
		r.send(finger("move", 0, 400, 100), finger("up", 0, 400, 100))
		if got, want := r.log.take(t, r.v), stream("pointer down left 100,100", "pointer move left 400,100", "pointer up left 400,100"); !slices.Equal(got, want) {
			t.Fatalf("injected %q, want %q", got, want)
		}
	})
}

// A flick comes whole: its press, its moves and its release at once. When one
// of its moves is refused the rest is dropped, and its button is let go.
func TestRefusedMoveOfAFlickHoldsNothing(t *testing.T) {
	eachHost(t, func(t *testing.T, open func(*testing.T) *inputRig) {
		for _, soft := range []bool{true, false} {
			r := open(t)
			r.log.soft = soft
			r.log.fail("move")
			r.send(finger("down", 0, 100, 100), finger("move", 0, 300, 100), finger("up", 0, 400, 100))
			want := stream("pointer down left 100,100", "let go")
			eventuallyIn(t, beforeSilence, "the release", func() bool { return slices.Equal(r.log.got(), want) })
			if !soft && r.ui != nil {
				eventually(t, "the end", r.ended) // the injector failed
				continue
			}
			r.log.take(t, r.v)
			r.send(finger("down", 0, 50, 50), finger("up", 0, 50, 50))
			if got := r.log.take(t, r.v); !slices.Equal(got, stream("pointer click left 50,50")) {
				t.Fatalf("afterwards %q", got)
			}
		}
	})
}

// On an attended host a refused release ends the grant's own injector, whose
// end lets go.
func TestAttendedRefusedReleaseEndsTheInjector(t *testing.T) {
	for name, end := range map[string]func(*inputRig){
		"up": func(r *inputRig) {
			r.log.fail("up")
			r.send(finger("up", 0, 300, 100))
		},
		"silence": func(r *inputRig) {
			r.log.fail("let go")
			bootclock.Skip(fingers.Silence)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := controlledAttended(t, false)
			r.send(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100))
			eventually(t, "the drag", func() bool { return len(r.log.got()) == 2 })
			end(r)
			eventually(t, "the end", r.ended)
			eventually(t, "the release", func() bool { return slices.Equal(r.log.got()[2:], []string{"let go"}) })
		})
	}
}

// Events say which picture they were made on. After the screen changes size,
// one made on the old picture presses nothing, and what it held is let go.
func TestScreenThatChangesSizeTakesNoOldEvents(t *testing.T) {
	size := func(w, h int) uint64 { return uint64(w)<<32 | uint64(h) }
	now := &atomic.Uint64{}
	now.Store(size(1920, 1080))
	r := headlessRig(t, session.Hello{ControlV1: true}, true, hdFixtureScreen{size: now})
	waitAttended(t, r.vc, "allowed")
	r.send(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100))
	eventually(t, "the drag", func() bool { return len(r.log.got()) == 2 })
	now.Store(size(1080, 1920))
	r.send(finger("move", 0, 400, 100), finger("up", 0, 400, 100), finger("down", 0, 50, 50), finger("up", 0, 50, 50), fingerOn("down", 0, 60, 60, 1080, 1920), fingerOn("up", 0, 60, 60, 1080, 1920))
	if got, want := r.log.take(t, r.v), stream("pointer down left 100,100", "pointer move left 300,100", "let go", "pointer click left 60,60"); !slices.Equal(got, want) {
		t.Fatalf("injected %q, want %q", got, want)
	}
}

// A press made on another picture than the one shown is dropped. So must its
// release be: an attended host's input process takes one without its press for
// the end of the grant.
func TestAttendedDropsTheReleaseOfADroppedPress(t *testing.T) {
	old := func(action string, x int) string { return fingerOn(action, 0, x, 100, 1280, 720) }
	for _, c := range []struct {
		name   string
		events []string
		want   []string
	}{
		{"the pair", stream(old("down", 100), old("up", 100)), nil},
		{"with a drag", stream(old("down", 100), landed, old("move", 300), old("up", 300)), nil},
		{"released on the new picture", stream(old("down", 100), finger("up", 0, 100, 100)), nil},
		{"its release never came", stream(old("down", 100), finger("down", 0, 200, 100), finger("up", 0, 200, 100)), stream("pointer click left 200,100")},
		{"another button", stream(old("down", 100), rightButton(finger("down", 1, 200, 100)), rightButton(finger("up", 1, 200, 100)), finger("up", 0, 100, 100)), stream("pointer down right 200,100", "pointer up right 200,100")},
		// The button that is really held must be let go.
		{"held already", stream(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100), old("down", 50), finger("up", 0, 300, 100)), stream("pointer down left 100,100", "pointer move left 300,100", "pointer up left 300,100")},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := controlledAttended(t, false)
			r.send(c.events...)
			if got := r.log.take(t, r.v); !slices.Equal(got, c.want) {
				t.Errorf("injected %q, want %q", got, c.want)
			}
			r.send(finger("down", 0, 50, 50), finger("up", 0, 50, 50))
			// A mouse, as after a right button, is not read as a tap.
			if got := r.log.take(t, r.v); len(got) == 0 || !strings.HasSuffix(got[len(got)-1], " left 50,50") {
				t.Errorf("the next tap became %q", got)
			}
			if state := r.vc.Snapshot().State; state != "allowed" || r.ended() {
				t.Errorf("control is %s", state)
			}
		})
	}
}

// While video runs, the picture a viewer sees is the video, and its size is
// not that of the pictures.
func TestFingersAreMeasuredOnTheVideo(t *testing.T) {
	r := headlessRig(t, session.Hello{ControlV1: true, Codecs: []string{"h264"}}, true, sizedVideo{newRateFixtureVideo(t)})
	waitAttended(t, r.vc, "allowed")
	r.send(fingerOn("down", 0, 10, 10, 16, 16), fingerOn("up", 0, 10, 10, 16, 16), fingerOn("down", 0, 40, 20, 48, 27), fingerOn("up", 0, 40, 20, 48, 27))
	if got := r.log.take(t, r.v); !slices.Equal(got, stream("pointer click left 40,20")) {
		t.Fatalf("injected %q", got)
	}
}

// Every event needs control at its own moment: when it ends between a press
// and the move that belongs to it, the press is let go and nothing follows.
type endsAfterPress struct {
	*inputLog
	end func()
}

func (e endsAfterPress) Inject(ev session.InputEvent) error {
	err := e.inputLog.Inject(ev)
	if ev.Action == "down" {
		e.end()
	}
	return err
}

func TestControlIsAskedForEachPart(t *testing.T) {
	for name, events := range map[string][]string{
		"drag":  stream(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100)),
		"flick": stream(finger("down", 0, 100, 100), finger("move", 0, 300, 100), finger("move", 0, 400, 100), finger("up", 0, 400, 100)),
	} {
		for _, attended := range []bool{false, true} {
			t.Run(name+map[bool]string{false: ", headless", true: ", attended"}[attended], func(t *testing.T) {
				client, server := attendedPair(t, true)
				r := &inputRig{t: t, log: &inputLog{}, vc: session.NewViewerControl(nil)}
				r.v = session.ConnectViewerWithOptions(client, session.ViewerOptions{Control: r.vc})
				var may atomic.Bool
				may.Store(true)
				inj := endsAfterPress{r.log, func() { may.Store(false) }}
				if attended {
					ui := &fixtureAttendedUI{make(chan localPromptCall, 8)}
					_, done := serveAttendedSession(context.Background(), server, "peer", true, ui, hdFixtureScreen{}, func() (session.Injector, error) { return inj, nil }, may.Load, nil)
					defer func() { client.Close(); <-done }()
					takePrompt(t, ui, "active")
					waitAttended(t, r.vc, "available")
					if err := r.vc.Request(); err != nil {
						t.Fatal(err)
					}
					takePrompt(t, ui, "control").answer <- "allow"
				} else {
					in := grantControl(server, inj, func() (int, int) { return 1920, 1080 }, may.Load)
					host := session.ServeHost(server, hdFixtureScreen{}, in, 5)
					defer host.Stop()
				}
				waitAttended(t, r.vc, "allowed")
				r.send(events...)
				eventuallyIn(t, beforeSilence, "the release", func() bool { return len(r.log.got()) >= 2 })
				if got := r.log.got(); !slices.Equal(got, stream("pointer down left 100,100", "let go")) {
					t.Fatalf("injected %q", got)
				}
			})
		}
	}
}

// A person at the computer can hold the very button that a viewer presses.
// Under a whole grant that press does nothing and the grant goes on. A grant
// of the pointer alone ends, as it always has.
func TestPressBesideAHeldButton(t *testing.T) {
	r := controlledAttended(t, false)
	r.log.soft = true
	r.log.fail("click", "down", "up")
	r.send(finger("down", 0, 50, 50), finger("up", 0, 50, 50))
	r.send(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100), finger("up", 0, 300, 100))
	r.send(`{"kind":"pointer","action":"down","button":"left","x":5,"y":6}`, `{"kind":"pointer","action":"up","button":"left","x":5,"y":6}`)
	r.log.arrived(t, r.v)
	r.log.fail()
	r.send("+1s", finger("down", 0, 60, 60), finger("up", 0, 60, 60))
	if got := r.log.take(t, r.v); !slices.Equal(got, stream("pointer click left 60,60")) {
		t.Fatalf("injected %q", got)
	}

	r = controlledAttended(t, true)
	r.log.soft = true
	r.log.fail("click")
	r.send(`{"kind":"pointer","action":"click","button":"left","x":5,"y":6}`)
	eventually(t, "the end of a pointer grant", r.ended)
}

// refusingInput is an attended injector that says it did nothing for a text.
type refusingInput struct{ *inputLog }

func (i refusingInput) Inject(ev session.InputEvent) error {
	if strings.Contains(ev.Text, "😀") {
		return inputRefused("no such key")
	}
	return i.inputLog.Inject(ev)
}

// A character this keyboard has no key for is no reason to end the session.
func TestAttendedGrantOutlivesTextItCannotType(t *testing.T) {
	client, server := attendedPair(t, true)
	r := &inputRig{t: t, log: &inputLog{}, vc: session.NewViewerControl(nil), ui: &fixtureAttendedUI{make(chan localPromptCall, 8)}}
	r.v = session.ConnectViewerWithOptions(client, session.ViewerOptions{Control: r.vc})
	_, done := serveAttendedSession(context.Background(), server, "peer", true, r.ui, hdFixtureScreen{}, func() (session.Injector, error) { return refusingInput{r.log}, nil }, func() bool { return true }, nil)
	defer func() { client.Close(); <-done }()
	takePrompt(t, r.ui, "active")
	waitAttended(t, r.vc, "available")
	if err := r.vc.Request(); err != nil {
		t.Fatal(err)
	}
	takePrompt(t, r.ui, "control").answer <- "allow"
	waitAttended(t, r.vc, "allowed")
	r.send(`{"kind":"key","text":"a"}`, `{"kind":"key","text":"😀"}`, `{"kind":"key","text":"b"}`)
	if got := r.log.take(t, r.v); !slices.Equal(got, stream(`key "a"`, `key "b"`)) {
		t.Fatalf("injected %q", got)
	}
}

// Letting go is the end of the keys that the viewer held too: what it still
// says of one belongs to no press any more.
func TestKeysEndWithWhatWasHeld(t *testing.T) {
	var log inputLog
	h := newHand(hdFixtureScreen{}.Geometry, log.ReleaseAll)
	use := func(ev string) error {
		return h.use(inputEvent(t, ev), time.Second, func() bool { return true }, log.Inject)
	}
	if err := use(`{"kind":"key","key":"left","action":"down"}`); err != nil {
		t.Fatal(err)
	}
	if err := h.letGo(); err != nil {
		t.Fatal(err)
	}
	if err := use(`{"kind":"key","key":"left","action":"up"}`); !errors.Is(err, session.ErrInputRefused) {
		t.Errorf("the release of a key from before: %v", err)
	}
	if got := log.got(); !slices.Equal(got, []string{"key down left"}) {
		t.Errorf("the computer did %q", got)
	}
}
