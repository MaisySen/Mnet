package deskhost

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/fingers"
	"fintex.au/mnet/internal/session"
)

// hdCapturer is a screen of an everyday size.
type hdCapturer struct{ *fakeCapturer }

func (hdCapturer) Geometry() (int, int) { return 1920, 1080 }

// mouseLog writes down what an injector is told, a line for each call, and
// lets go of what it holds as winscreen's does.
type mouseLog struct {
	mu     sync.Mutex
	lines  []string
	down   map[string]bool
	refuse string // the action it fails, "key" for one typed whole, "key down"
	half   bool   // but its press goes through
	syncs  int
}

func (l *mouseLog) ScrollsFine() bool { return true }

func (l *mouseLog) Inject(ev session.InputEvent) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	action := ev.Action
	if ev.Kind == "key" {
		action = strings.TrimSpace("key " + ev.Action)
	}
	if ev.Key == "delete" && ev.Mods != 0 {
		return fmt.Errorf("%w: kept by the system", session.ErrInputRefused)
	}
	if l.refuse != "" && action == l.refuse {
		if l.half {
			l.down = map[string]bool{ev.Button: true}
		}
		return errors.New("refused")
	}
	switch ev.Action {
	case "down":
		if l.down == nil {
			l.down = map[string]bool{}
		}
		l.down[ev.Button+ev.Key] = true
	case "up":
		delete(l.down, ev.Button+ev.Key)
	}
	key := ev.Key
	if ev.Mods != 0 {
		key = strings.TrimSuffix(ev.Mods.String()+"+"+key, "+")
	}
	line := strings.Join(strings.Fields(ev.Kind+" "+ev.Action+" "+ev.Button+" "+key), " ")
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
	if ev.ID != 0 || ev.FW != 0 || ev.FH != 0 || ev.Clock != 0 {
		line += " (still a finger's)"
	}
	l.lines = append(l.lines, line)
	return nil
}

func (l *mouseLog) ReleaseAll() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.down) > 0 {
		l.lines, l.down = append(l.lines, "let go"), nil
	}
	return nil
}

func (l *mouseLog) got() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.lines)
}

// arrived waits until what was sent has reached the injector, by a key sent
// after it.
func (l *mouseLog) arrived(t *testing.T, vw *viewer) {
	t.Helper()
	l.mu.Lock()
	l.syncs++
	text := fmt.Sprintf("sync %d", l.syncs)
	l.mu.Unlock()
	if err := vw.v.SendInput(session.InputEvent{Kind: "key", Text: text}); err != nil {
		t.Fatal(err)
	}
	end := fmt.Sprintf("key %q", text)
	waitFor(t, "the events", func() bool { return slices.Contains(l.got(), end) })
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = slices.DeleteFunc(l.lines, func(s string) bool { return s == end })
}

// take is what was injected for all that was sent. It forgets it.
func (l *mouseLog) take(t *testing.T, vw *viewer) []string {
	t.Helper()
	l.arrived(t, vw)
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.lines
	l.lines = nil
	return out
}

// finger is one event exactly as TouchForwarder.java and TouchForwarder.swift
// write it, against a picture of 1920 by 1080.
func finger(action string, id, x, y int) string {
	return fingerOn(action, id, x, y, 1920, 1080)
}

func fingerOn(action string, id, x, y, fw, fh int) string {
	return fmt.Sprintf(`{"kind":"pointer","id":%d,"x":%d,"y":%d,"button":"left","action":"%s","fw":%d,"fh":%d}`, id, x, y, action, fw, fh)
}

// sendJSON sends events as the phones' engine does (SessionViewer.SendInputJSON),
// but for their time: a viewer's own clock knows nothing of the test's.
func sendJSON(t *testing.T, vw *viewer, events ...string) {
	t.Helper()
	for _, e := range events {
		var ev session.InputEvent
		if err := json.Unmarshal([]byte(e), &ev); err != nil {
			t.Fatalf("%s: %v", e, err)
		}
		if err := vw.ctl.BindInput(&ev); err != nil {
			t.Fatalf("%s: %v", e, err)
		}
		if vw.clock != nil {
			ev.Clock = session.ViewerTime(1 + vw.clock.now().Milliseconds())
		}
		sendRaw(t, vw, ev)
	}
}

// controlled is a host that a viewer controls, on a clock of the test's.
func controlled(t *testing.T, tweak func(*Options)) (*rig, *viewer, *mouseLog, *fakeClock) {
	t.Helper()
	leakCheck(t)
	ap, log, clock := newApprover(t), &mouseLog{}, newClock()
	clock.advance(time.Hour)
	opts := defaultOptions(newPeers(viewerPeer()), ap, nil, log)
	opts.Capturer = hdCapturer{&fakeCapturer{}}
	if tweak != nil {
		tweak(&opts)
	}
	cur := &atomic.Pointer[viewerSession]{}
	opts.Started = func(s Session) { cur.Store(s.(*viewerSession)) }
	r := startHost(t, opts, func(s *server) { s.now = clock.now })
	r.ap, r.session = ap, cur
	vw := r.admit(t, "viewer", "127.0.0.1")
	r.grantControl(t, vw)
	return r, vw, log, clock
}

// directInput is a session's input under a gate that allows control, for a
// test that gives it events itself.
type directInput struct {
	*input
	st session.ControlStatus
}

func allowedInput(t *testing.T, h *hands, may func() bool) directInput {
	t.Helper()
	r, _, _, _ := controlled(t, nil)
	gate := r.session.Load().gate
	return directInput{&input{hands: h, gate: gate, may: may, fingers: fingers.New(1920, 1080, true)}, gate.Snapshot()}
}

func (d directInput) send(t *testing.T, event string) {
	t.Helper()
	var ev session.InputEvent
	if err := json.Unmarshal([]byte(event), &ev); err != nil {
		t.Fatal(err)
	}
	ev.ControlSession, ev.ControlRequest = d.st.Session, d.st.Request
	if err := d.Inject(ev); err != nil {
		t.Fatal(err)
	}
}

func (d directInput) play(t *testing.T, clock *fakeClock, events []string) {
	t.Helper()
	for _, e := range events {
		if wait, isTime := strings.CutPrefix(e, "+"); isTime {
			pause, err := time.ParseDuration(wait)
			if err != nil {
				t.Fatal(err)
			}
			clock.advance(pause)
			continue
		}
		d.send(t, e)
	}
}

func TestComputerSaysWhatInputItTakes(t *testing.T) {
	_, vw, _, _ := controlled(t, nil)
	if got := vw.ctl.Snapshot().Inputs; !slices.Equal(got, []string{"touch", "text", "keys"}) {
		t.Fatalf("the viewer hears of %q", got)
	}
}

// after is a time that passes between two events of a row.
func after(d time.Duration) string { return "+" + d.String() }

// landed is how long a finger that has moved waits for a second one.
const landed = "+80ms"

// play sends a row's events, and lets its times pass once what came before
// has arrived.
func play(t *testing.T, vw *viewer, log *mouseLog, clock *fakeClock, events []string) {
	t.Helper()
	for _, e := range events {
		wait, isTime := strings.CutPrefix(e, "+")
		if !isTime {
			sendJSON(t, vw, e)
			continue
		}
		d, err := time.ParseDuration(wait)
		if err != nil {
			t.Fatal(err)
		}
		log.arrived(t, vw)
		clock.advance(d)
	}
}

// both is two fingers' moves of one moment, as the phones send them.
func both(x0, y0, x1, y1 int) []string {
	return []string{finger("move", 0, x0, y0), finger("move", 1, x1, y1)}
}

func row(parts ...any) []string {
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

// The streams are those the phones' viewers, the browser viewer and the older
// desktop viewers produce.
func TestViewersEventsAsMouseAndKeyboard(t *testing.T) {
	t.Run("with their times", func(t *testing.T) { viewersEvents(t, true) })
	t.Run("without, as up to 0.11", func(t *testing.T) { viewersEvents(t, false) })
}

func viewersEvents(t *testing.T, timed bool) {
	_, vw, log, clock := controlled(t, nil)
	if timed {
		vw.clock = clock
	}
	mouse := func(action, button string, x, y int) string {
		return fmt.Sprintf(`{"kind":"pointer","action":"%s","x":%d,"y":%d,"button":"%s"}`, action, x, y, button)
	}
	hover := func(x, y int) string {
		return fmt.Sprintf(`{"kind":"pointer","action":"move","x":%d,"y":%d,"fw":1920,"fh":1080}`, x, y)
	}
	type table []struct {
		name   string
		events []string
		want   []string
	}
	run := func(rows table) {
		t.Helper()
		for _, c := range rows {
			clock.advance(time.Second) // two rows are never a double tap
			play(t, vw, log, clock, c.events)
			if got := log.take(t, vw); !slices.Equal(got, c.want) {
				t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
			}
		}
	}
	two := row(finger("down", 0, 900, 600), finger("down", 1, 1100, 600))
	up2 := func(x0, y0, x1, y1 int) []string { return row(finger("up", 0, x0, y0), finger("up", 1, x1, y1)) }
	still := func(x, y int) []string { return row(after(time.Second), finger("move", 0, x, y)) }
	run(table{
		{"tap", row(finger("down", 0, 960, 540), after(80*time.Millisecond), finger("up", 0, 960, 540)), row("pointer click left 960,540")},
		{"tap of a finger that rolls a little", row(finger("down", 0, 960, 540), finger("move", 0, 966, 543), finger("up", 0, 968, 545)), row("pointer click left 960,540")},
		{"tap just short of a long press", row(finger("down", 0, 960, 540), after(499*time.Millisecond), finger("up", 0, 960, 540)), row("pointer click left 960,540")},
		{"double tap, not quite on one spot", row(finger("down", 0, 960, 540), finger("up", 0, 960, 541), after(200*time.Millisecond), finger("down", 0, 970, 548), after(200*time.Millisecond), finger("up", 0, 970, 548)),
			row("pointer click left 960,540", "pointer click left 960,540")},
		{"two slow taps", row(finger("down", 0, 960, 540), finger("up", 0, 960, 540), after(200*time.Millisecond), finger("down", 0, 965, 540), after(300*time.Millisecond), finger("up", 0, 965, 540)),
			row("pointer click left 960,540", "pointer click left 965,540")},
		{"taps on two spots", row(finger("down", 0, 960, 540), finger("up", 0, 960, 540), finger("down", 0, 990, 540), finger("up", 0, 990, 540)),
			row("pointer click left 960,540", "pointer click left 990,540")},
		{"tap, then a drag from the same spot", row(finger("down", 0, 960, 540), finger("up", 0, 960, 540), finger("down", 0, 965, 540), finger("move", 0, 1100, 540), finger("up", 0, 1100, 540)),
			row("pointer click left 960,540", "pointer down left 960,540", "pointer move left 1100,540", "pointer up left 1100,540")},
		{"long press", row(finger("down", 0, 960, 540), after(500*time.Millisecond), finger("up", 0, 962, 541)), row("pointer click right 960,540")},
		{"longer press", row(finger("down", 0, 960, 540), still(960, 540), still(960, 540), still(960, 540), finger("up", 0, 960, 540)), row("pointer click right 960,540")},
		{"tap, then a long press on it", row(finger("down", 0, 960, 540), finger("up", 0, 960, 540), finger("down", 0, 965, 540), after(600*time.Millisecond), finger("up", 0, 965, 540), finger("down", 0, 970, 540), finger("up", 0, 970, 540)),
			row("pointer click left 960,540", "pointer click right 965,540", "pointer click left 970,540")},
		{"long press, then a drag", row(finger("down", 0, 100, 100), still(100, 100), still(100, 100), finger("move", 0, 104, 100), finger("move", 0, 140, 100), finger("move", 0, 141, 100), finger("up", 0, 300, 100)),
			row("pointer down left 100,100", "pointer move left 140,100", "pointer move left 141,100", "pointer up left 300,100")},
		{"drag", row(finger("down", 0, 100, 100), finger("move", 0, 110, 100), finger("move", 0, 150, 120), finger("move", 0, 300, 400), finger("move", 0, 101, 101), finger("up", 0, 105, 104)),
			row("pointer down left 100,100", "pointer move left 150,120", "pointer move left 300,400", "pointer move left 101,101", "pointer up left 105,104")},
		{"flick, its moves dropped on the way", row(finger("down", 0, 100, 100), finger("up", 0, 900, 100)), row("pointer down left 100,100", "pointer up left 900,100")},
		{"flick there and back", row(finger("down", 0, 100, 100), finger("move", 0, 300, 100), finger("up", 0, 100, 100)),
			row("pointer down left 100,100", "pointer move left 300,100", "pointer up left 100,100")},
		{"flick cancelled", row(finger("down", 0, 100, 100), finger("move", 0, 300, 100), finger("cancel", 0, 300, 100)), nil},
		{"tap where a drag ended, and where it began", row(finger("down", 0, 100, 100), finger("up", 0, 900, 100), finger("down", 0, 905, 100), finger("up", 0, 905, 100), finger("down", 0, 105, 100), finger("up", 0, 105, 100)),
			row("pointer down left 100,100", "pointer up left 900,100", "pointer click left 905,100", "pointer click left 105,100")},
		{"drag held still", row(finger("down", 0, 100, 100), finger("move", 0, 200, 100), still(200, 100), still(200, 100), finger("up", 0, 200, 100)),
			row("pointer down left 100,100", "pointer move left 200,100", "pointer up left 200,100")},
		{"tap cancelled", row(finger("down", 0, 100, 100), finger("cancel", 0, 100, 100), finger("move", 0, 400, 100), finger("up", 0, 400, 100)), nil},
		{"long press cancelled", row(finger("down", 0, 100, 100), still(100, 100), finger("cancel", 0, 100, 100)), nil},
		{"drag cancelled", row(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100), finger("cancel", 0, 300, 100), finger("move", 0, 400, 100)),
			row("pointer down left 100,100", "pointer move left 300,100", "let go")},
		// Down 90 pixels is a notch on this picture: 12 in its height of 1080.
		{"two fingers up", row(two, both(900, 540, 1100, 540), both(900, 510, 1100, 510), up2(900, 510, 1100, 510)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by 0,80 fine", "pointer scroll 1000,600 by 0,40 fine")},
		{"two fingers down, and back", row(two, both(900, 690, 1100, 690), both(900, 600, 1100, 600), up2(900, 600, 1100, 600)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by 0,-120 fine", "pointer scroll 1000,600 by 0,120 fine")},
		{"two fingers left, drifting", row(two, both(810, 605, 1010, 605), both(765, 660, 965, 660), up2(765, 660, 965, 660)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by 120,0 fine", "pointer scroll 1000,600 by 60,0 fine")},
		{"two fingers right", row(two, both(990, 600, 1190, 600), up2(990, 600, 1190, 600)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by -120,0 fine")},
		{"two fingers slowly", row(two, both(900, 590, 1100, 590), both(900, 581, 1100, 581), both(900, 579, 1100, 579), both(900, 578, 1100, 578), up2(900, 577, 1100, 577)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by 0,28 fine", "pointer scroll 1000,600 by 0,1 fine", "pointer scroll 1000,600 by 0,1 fine")},
		{"one of two fingers", row(two, finger("move", 0, 900, 510), finger("move", 0, 900, 420), finger("up", 0, 900, 420), finger("up", 1, 1100, 600)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by 0,120 fine")},
		{"two fingers, their moves dropped on the way", row(two, finger("up", 0, 900, 420), finger("up", 1, 1100, 420)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by 0,120 fine")},
		{"two fingers tap", row(two, up2(900, 600, 1100, 600)), nil},
		{"two fingers, long", row(two, still(900, 600), finger("move", 1, 1100, 600), still(900, 600), finger("move", 1, 1100, 600), up2(900, 600, 1100, 600)), nil},
		{"pinch", row(two, both(850, 600, 1150, 600), both(700, 600, 1300, 600), both(900, 600, 1100, 600), finger("up", 1, 1100, 600), finger("up", 0, 900, 600)), nil},
		{"pinch about a middle that moves", row(two, both(800, 555, 1200, 555), both(700, 510, 1300, 510), up2(700, 510, 1300, 510)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by 0,60 fine", "pointer scroll 1000,600 by 0,60 fine")},
		// No two fingers land at once. The first may be on its way already.
		{"the second finger lands while the first moves", row(finger("down", 0, 900, 600), after(20*time.Millisecond), finger("move", 0, 900, 580), after(20*time.Millisecond), finger("move", 0, 900, 550), after(39*time.Millisecond), finger("down", 1, 1100, 550), both(900, 460, 1100, 460), up2(900, 460, 1100, 460)),
			row("pointer move 1000,550", "pointer scroll 1000,550 by 0,120 fine")},
		{"the second finger lands while the first moves, and both tap", row(finger("down", 0, 900, 600), finger("move", 0, 900, 550), finger("down", 1, 1100, 550), up2(900, 550, 1100, 550)), nil},
		{"the second finger lands late", row(finger("down", 0, 900, 600), still(900, 600), still(905, 600), finger("down", 1, 1095, 600), both(905, 510, 1095, 510), up2(905, 510, 1095, 510)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by 0,120 fine")},
		{"the first finger up first, the other goes on", row(two, both(900, 510, 1100, 510), finger("up", 0, 900, 510), finger("move", 1, 1100, 100), finger("move", 1, 1100, 50), after(time.Second), finger("up", 1, 1100, 50)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by 0,120 fine")},
		{"the second finger up first, the other goes on", row(two, both(900, 510, 1100, 510), finger("up", 1, 1100, 510), finger("move", 0, 300, 100), finger("move", 0, 300, 50), finger("up", 0, 300, 50)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by 0,120 fine")},
		{"one finger rests, the other swipes twice", row(two, both(900, 600, 1100, 420), finger("up", 1, 1100, 420), finger("down", 1, 1100, 600), both(900, 600, 1100, 420), up2(900, 600, 1100, 420)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by 0,120 fine", "pointer move 1000,600", "pointer scroll 1000,600 by 0,120 fine")},
		{"a third finger", row(two, finger("down", 2, 1500, 600), finger("move", 2, 1500, 100), both(900, 510, 1100, 510), finger("up", 2, 1500, 100), up2(900, 510, 1100, 510)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by 0,120 fine")},
		{"two fingers cancelled", row(two, both(900, 510, 1100, 510), finger("move", 0, 900, 300), finger("cancel", 0, 900, 300), finger("cancel", 1, 1100, 510)),
			row("pointer move 1000,600", "pointer scroll 1000,600 by 0,120 fine")},
		{"a tap after all that", row(finger("down", 0, 50, 60), finger("up", 0, 50, 60)), row("pointer click left 50,60")},
		{"a finger that lands after a drag began", row(finger("down", 0, 500, 500), landed, finger("move", 0, 450, 500), finger("down", 1, 900, 500), finger("move", 1, 900, 300), finger("up", 1, 900, 300), finger("move", 0, 400, 500), finger("up", 0, 400, 500)),
			row("pointer down left 500,500", "pointer move left 450,500", "pointer move left 400,500", "pointer up left 400,500")},
		{"it rests while the first taps again", row(finger("down", 0, 500, 500), landed, finger("move", 0, 450, 500), finger("down", 1, 900, 500), finger("up", 0, 450, 500), finger("down", 0, 100, 100), finger("move", 1, 901, 500), finger("up", 1, 901, 500), finger("up", 0, 100, 100)),
			row("pointer down left 500,500", "pointer move left 450,500", "pointer up left 450,500", "pointer click left 100,100")},
		{"finger down twice", row(finger("down", 0, 100, 100), finger("down", 0, 300, 100), finger("up", 0, 300, 100)),
			row("pointer down left 100,100", "pointer move left 300,100", "pointer up left 300,100")},
		{"made against another picture", row(fingerOn("down", 0, 100, 100, 1080, 1920), fingerOn("move", 0, 200, 100, 1080, 1920), fingerOn("up", 0, 200, 100, 1080, 1920)), nil},
		{"half a picture size", row(fingerOn("down", 0, 100, 100, 1920, 0), fingerOn("up", 0, 100, 100, 0, 1080)), nil},
		{"tap that ends on another picture", row(finger("down", 0, 100, 100), fingerOn("move", 0, 900, 900, 1080, 1920), fingerOn("up", 0, 100, 100, 1080, 1920)), nil},
		{"drag that ends on another picture", row(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100), fingerOn("move", 0, 900, 900, 1080, 1920), fingerOn("up", 0, 900, 900, 1080, 1920)),
			row("pointer down left 100,100", "pointer move left 300,100", "let go")},
		{"drag cancelled on another picture", row(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100), fingerOn("cancel", 0, 900, 900, 1080, 1920)),
			row("pointer down left 100,100", "pointer move left 300,100", "let go")},
		{"scroll that ends on another picture", row(two, fingerOn("move", 0, 1, 1, 1080, 1920), fingerOn("up", 0, 1, 1, 1080, 1920), fingerOn("up", 1, 1, 1, 1080, 1920), finger("down", 0, 10, 20), finger("up", 0, 10, 20)),
			row("pointer click left 10,20")},
		{"the other finger's up against another picture", row(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100), finger("down", 1, 500, 100), fingerOn("up", 1, 500, 100, 1080, 1920), finger("up", 0, 300, 100)),
			row("pointer down left 100,100", "pointer move left 300,100", "pointer up left 300,100")},
		{"typing", row(`{"kind":"key","text":"héllo 😀"}`, `{"key":"enter","kind":"key"}`, `{"kind":"key","key":"backspace"}`, `{"kind":"key","text":"a\nb"}`),
			row(`key "héllo 😀"`, "key enter", "key backspace", `key "a\nb"`)},
		{"a phone's own buttons", row(`{"kind":"nav","key":"back"}`, `{"kind":"nav","key":"home"}`, `{"kind":"nav","key":"recents"}`, `{"kind":"nav","key":"notifications"}`), nil},
		{"older phone", row(mouse("click", "left", 30, 40), `{"kind":"pointer","action":"scroll","dy":1}`), row("pointer click left 30,40", "pointer scroll 0,0 by 0,1")},
		{"older desktop viewer", row(`{"kind":"pointer","action":"move","x":5,"y":6}`, mouse("down", "left", 5, 6), mouse("move", "", 6, 6), mouse("down", "right", 6, 6), mouse("up", "right", 6, 6), mouse("move", "left", 6, 6), mouse("up", "left", 7, 7)),
			row("pointer move 5,6", "pointer down left 5,6", "pointer move 6,6", "pointer down right 6,6", "pointer up right 6,6", "pointer move left 6,6", "pointer up left 7,7")},
		{"it holds still, and scrolls", row(mouse("down", "left", 5, 6), after(time.Second), mouse("up", "left", 5, 6), `{"kind":"pointer","action":"scroll","dx":2,"dy":-3}`),
			row("pointer down left 5,6", "pointer up left 5,6", "pointer scroll 0,0 by 2,-3")},
		{"another finger while a button of a desktop viewer is down", row(mouse("down", "left", 5, 6), mouse("down", "right", 5, 6), mouse("up", "right", 5, 6), finger("down", 1, 500, 500), finger("up", 1, 500, 500), mouse("up", "left", 5, 6)),
			row("pointer down left 5,6", "pointer down right 5,6", "pointer up right 5,6", "pointer up left 5,6")},
	})
	// From here on the viewer has a mouse: it moves without a button.
	run(table{
		{"browser viewer's mouse", row(hover(100, 100), hover(101, 100), finger("down", 0, 101, 100), finger("move", 0, 103, 100), finger("move", 0, 103, 100), finger("up", 0, 104, 100)),
			row("pointer move 100,100", "pointer move 101,100", "pointer down left 101,100", "pointer move left 103,100", "pointer up left 104,100")},
		{"its button held still", row(finger("down", 0, 101, 100), still(101, 100), finger("up", 0, 101, 100)), row("pointer down left 101,100", "pointer up left 101,100")},
		{"its right button and wheel", row(right(finger("down", 0, 50, 50)), right(finger("up", 0, 52, 50)), `{"kind":"pointer","action":"scroll","x":1,"y":2,"dx":1,"dy":-3,"fw":1920,"fh":1080}`),
			row("pointer down right 50,50", "pointer up right 52,50", "pointer scroll 1,2 by 1,-3")},
		{"its double click", row(finger("down", 0, 60, 60), finger("up", 0, 60, 60), finger("down", 0, 62, 60), finger("up", 0, 62, 60)),
			row("pointer down left 60,60", "pointer up left 60,60", "pointer down left 62,60", "pointer up left 62,60")},
		{"its button cancelled", row(finger("down", 0, 60, 60), finger("cancel", 0, 60, 60)), row("pointer down left 60,60", "let go")},
	})
}

func right(event string) string { return strings.Replace(event, `"left"`, `"right"`, 1) }

// A slow link holds up a lift, or a landing. The viewer's own clock tells how
// long the finger was down, so a tap stays a tap and a long press one.
func TestSlowLinkMakesNoOtherClick(t *testing.T) {
	_, vw, log, clock := controlled(t, nil)
	send := func(action string) {
		t.Helper()
		if err := vw.v.SendInput(session.InputEvent{Kind: "pointer", Action: action, Button: "left", X: 960, Y: 540, FW: 1920, FH: 1080}); err != nil {
			t.Fatal(err)
		}
		log.arrived(t, vw)
	}
	send("down")
	clock.advance(1500 * time.Millisecond)
	send("up")
	if got, want := log.take(t, vw), row("pointer click left 960,540"); !slices.Equal(got, want) {
		t.Errorf("a tap whose lift was held up: %q, want %q", got, want)
	}
	send("down")
	time.Sleep(fingers.Hold)
	send("up")
	if got, want := log.take(t, vw), row("pointer click right 960,540"); !slices.Equal(got, want) {
		t.Errorf("a long press that arrived at once: %q, want %q", got, want)
	}
	// Silence is by the host's clock, whatever the viewer's says.
	send("down")
	clock.advance(fingers.Silence)
	send("up")
	if got := log.take(t, vw); len(got) != 0 {
		t.Errorf("a lift after silence did %q", got)
	}
}

// The browser viewer's mouse may press before it has moved. Only a mouse has a
// right button.
func TestRightButtonIsAMouses(t *testing.T) {
	_, vw, log, _ := controlled(t, nil)
	sendJSON(t, vw, right(finger("down", 0, 50, 50)), right(finger("up", 0, 50, 50)), finger("down", 0, 60, 60), finger("up", 0, 60, 60))
	if got, want := log.take(t, vw), row("pointer down right 50,50", "pointer up right 50,50", "pointer down left 60,60", "pointer up left 60,60"); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// states are the ways a viewer's fingers can be down, what each does to get
// there, and how it ends.
var states = []struct {
	name          string
	events, rest  []string
	before, letGo []string
}{
	{name: "waiting", events: row(finger("down", 0, 100, 100)), rest: row(finger("move", 0, 100, 100), finger("up", 0, 100, 100))},
	{name: "waiting, about to move", events: row(finger("down", 0, 100, 100)), rest: row(finger("move", 0, 400, 100), finger("up", 0, 400, 100))},
	{name: "moved, about to drag", events: row(finger("down", 0, 100, 100), after(30*time.Millisecond), finger("move", 0, 300, 100)), rest: row(finger("move", 0, 400, 100), finger("up", 0, 400, 100))},
	{name: "dragging", events: row(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100)), rest: row(finger("move", 0, 400, 100), finger("up", 0, 400, 100)),
		before: row("pointer down left 100,100", "pointer move left 300,100"), letGo: row("let go")},
	{name: "scrolling", events: row(finger("down", 0, 900, 600), finger("down", 1, 1100, 600), both(900, 510, 1100, 510)), rest: row(both(900, 300, 1100, 300), finger("up", 0, 900, 300), finger("up", 1, 1100, 300)),
		before: row("pointer move 1000,600", "pointer scroll 1000,600 by 0,120 fine")},
}

// holding is a key that is down.
var holding = states[0]

func init() {
	holding.name = "holding a key"
	holding.events, holding.rest = row(`{"kind":"key","action":"down","key":"left"}`), row(`{"kind":"key","action":"up","key":"left"}`)
	holding.before, holding.letGo = row("key down left"), row("let go")
}

// ended checks that the fingers' input was let go, that what they still do is
// nothing, and that the next tap is one.
func ended(t *testing.T, vw *viewer, log *mouseLog, name string, letGo, rest []string) {
	t.Helper()
	waitFor(t, name+": the end", func() bool { return slices.Equal(log.got(), letGo) })
	log.take(t, vw)
	sendJSON(t, vw, rest...)
	sendJSON(t, vw, finger("down", 0, 50, 50), finger("up", 0, 50, 50))
	if got, want := log.take(t, vw), row("pointer click left 50,50"); !slices.Equal(got, want) {
		t.Errorf("%s: afterwards %q, want %q", name, got, want)
	}
}

func TestSilentFingersAreForgotten(t *testing.T) {
	_, vw, log, clock := controlled(t, nil)
	for _, c := range states {
		play(t, vw, log, clock, c.events)
		if got := log.take(t, vw); !slices.Equal(got, c.before) {
			t.Fatalf("%s: %q, want %q", c.name, got, c.before)
		}
		// They are heard of in time.
		for range 3 {
			clock.advance(fingers.Silence - time.Millisecond)
			sendJSON(t, vw, finger("move", 7, 300, 100))
			if got := log.take(t, vw); len(got) != 0 {
				t.Fatalf("%s: held still did %q", c.name, got)
			}
		}
		clock.advance(fingers.Silence)
		if len(c.letGo) == 0 {
			time.Sleep(2 * releaseAgain) // nothing shows that they are forgotten
		}
		ended(t, vw, log, c.name, c.letGo, c.rest)
		clock.advance(time.Second)
	}
}

// The word that ends the silence can come before anyone has looked.
func TestLiftAfterSilenceClicksNothing(t *testing.T) {
	log, clock := &mouseLog{}, newClock()
	h := &hands{inj: log, now: clock.now}
	in := allowedInput(t, h, func() bool { return true })
	for _, c := range states {
		in.play(t, clock, c.events)
		clock.advance(fingers.Silence)
		in.play(t, clock, c.rest)
		if got, want := log.got(), append(slices.Clone(c.before), c.letGo...); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", c.name, got, want)
		}
		log.lines = nil
		clock.advance(time.Second)
	}
}

func TestRevokeInEachState(t *testing.T) {
	r, vw, log, clock := controlled(t, nil)
	for _, c := range append(slices.Clone(states), holding) {
		play(t, vw, log, clock, c.events)
		if got := log.take(t, vw); !slices.Equal(got, c.before) {
			t.Fatalf("%s: %q, want %q", c.name, got, c.before)
		}
		old := vw.ctl.Snapshot()
		r.session.Load().RevokeControl()
		waitControlState(t, vw, "revoked")
		for _, e := range c.rest { // from a viewer that goes on regardless
			var ev session.InputEvent
			if err := json.Unmarshal([]byte(e), &ev); err != nil {
				t.Fatal(err)
			}
			ev.ControlSession, ev.ControlRequest = old.Session, old.Request
			sendRaw(t, vw, ev)
		}
		time.Sleep(100 * time.Millisecond)
		if got := log.got(); !slices.Equal(got, c.letGo) {
			t.Fatalf("%s: revoked: %q, want %q", c.name, got, c.letGo)
		}
		// Allowed again while the fingers are still down.
		clock.advance(time.Hour)
		r.grantControl(t, vw)
		ended(t, vw, log, c.name, c.letGo, c.rest)
	}
}

// Control may end between the two things one event does.
func TestControlEndingInTheMiddle(t *testing.T) {
	log, clock := &mouseLog{}, newClock()
	h := &hands{inj: log, now: clock.now}
	asked := 0
	in := allowedInput(t, h, func() bool { asked++; return asked < 3 })
	in.play(t, clock, row(finger("down", 0, 100, 100), landed)) // asked once
	in.send(t, finger("move", 0, 300, 100))                     // twice: for the press, and again for the move
	if got, want := log.got(), row("pointer down left 100,100", "let go"); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A finger that has moved is a drag only once no second one has come for a
// while. All it did until then follows, from where it landed.
func TestDragWaitsForASecondFinger(t *testing.T) {
	_, vw, log, clock := controlled(t, nil)
	play(t, vw, log, clock, row(finger("down", 0, 100, 100), after(30*time.Millisecond), finger("move", 0, 130, 100), after(30*time.Millisecond), finger("move", 0, 170, 110), after(19*time.Millisecond), finger("move", 0, 200, 110)))
	if got := log.take(t, vw); len(got) != 0 {
		t.Fatalf("before 80 ms: %q", got)
	}
	play(t, vw, log, clock, row(after(time.Millisecond), finger("move", 0, 210, 110)))
	if got, want := log.take(t, vw), row("pointer down left 100,100", "pointer move left 130,100", "pointer move left 170,110", "pointer move left 200,110", "pointer move left 210,110"); !slices.Equal(got, want) {
		t.Fatalf("at 80 ms: %q, want %q", got, want)
	}
	sendJSON(t, vw, finger("move", 0, 220, 110), finger("up", 0, 220, 110))
	if got, want := log.take(t, vw), row("pointer move left 220,110", "pointer up left 220,110"); !slices.Equal(got, want) {
		t.Fatalf("after it: %q, want %q", got, want)
	}

	// One that stops dead before that says so again within a second.
	clock.advance(time.Second)
	play(t, vw, log, clock, row(finger("down", 0, 100, 100), after(30*time.Millisecond), finger("move", 0, 200, 100), after(time.Second), finger("move", 0, 200, 100)))
	if got, want := log.take(t, vw), row("pointer down left 100,100", "pointer move left 200,100"); !slices.Equal(got, want) {
		t.Fatalf("at rest: %q, want %q", got, want)
	}
}

// What the session layer still passes on after a session's end does nothing,
// though control was never taken back.
func TestNothingPassesAfterTheEnd(t *testing.T) {
	log, clock := &mouseLog{}, newClock()
	h := &hands{inj: log, now: clock.now}
	in := allowedInput(t, h, func() bool { return true })
	in.send(t, finger("down", 0, 100, 100))
	in.end()
	in.send(t, finger("up", 0, 100, 100))
	in.send(t, `{"kind":"key","text":"a"}`)
	if got := log.got(); len(got) != 0 {
		t.Fatalf("after the end: %q", got)
	}
}

// An injector with a plain wheel gets whole notches.
type plainWheel struct{ *mouseLog }

func (plainWheel) ScrollsFine() bool { return false }

func TestPlainWheelTurnsByNotches(t *testing.T) {
	_, vw, log, _ := controlled(t, func(o *Options) { o.Injector = plainWheel{o.Injector.(*mouseLog)} })
	sendJSON(t, vw, row(finger("down", 0, 900, 600), finger("down", 1, 1100, 600), both(900, 540, 1100, 540), both(900, 500, 1100, 500), both(900, 420, 1100, 420))...)
	if got, want := log.take(t, vw), row("pointer move 1000,600", "pointer scroll 1000,600 by 0,1", "pointer scroll 1000,600 by 0,1"); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// An older desktop viewer says nothing while its button is held still.
func TestOlderViewersHeldButtonStays(t *testing.T) {
	_, vw, log, clock := controlled(t, nil)
	press(t, vw, "left")
	log.take(t, vw)
	clock.advance(time.Minute)
	time.Sleep(3 * releaseAgain)
	if got := log.got(); len(got) != 0 {
		t.Fatalf("held still for a minute: %q", got)
	}
}

// The viewer gives control back and gets it again at once, so no time passes
// that could have made the host forget the fingers.
func TestControlGivenBackInEachState(t *testing.T) {
	r, vw, log, clock := controlled(t, nil)
	for _, c := range append(slices.Clone(states), holding) {
		play(t, vw, log, clock, c.events)
		log.take(t, vw)
		if err := vw.ctl.Withdraw(); err != nil {
			t.Fatal(err)
		}
		r.grantControl(t, vw)
		ended(t, vw, log, c.name, c.letGo, c.rest)
	}
}

// The session layer asks the gate as well. This is the last check, under the
// lock that a release takes.
func TestNothingPassesAShutGate(t *testing.T) {
	log := &mouseLog{}
	h := &hands{inj: log, now: newClock().now}
	may := true
	in := &input{hands: h, gate: session.NewHostControl(nil), may: func() bool { return may }, fingers: fingers.New(1920, 1080, true)}
	for _, ev := range []session.InputEvent{
		{Kind: "pointer", Action: "down", Button: "left", FW: 1920, FH: 1080}, {Kind: "pointer", Action: "up", Button: "left", FW: 1920, FH: 1080},
		{Kind: "pointer", Action: "down", Button: "left"},
		{Kind: "key", Key: "enter"}, {Kind: "key", Text: "a"},
	} {
		ev.ControlSession = in.gate.Snapshot().Session
		if err := in.Inject(ev); err != nil {
			t.Fatal(err)
		}
	}
	if got := log.got(); len(got) != 0 {
		t.Fatalf("without control: %q", got)
	}
}

// The secure desktop ends what the fingers do; one that is still down when it
// has gone does nothing.
func TestSecureDesktopInEachState(t *testing.T) {
	cap := &fakeCapturer{}
	r, vw, log, clock := controlled(t, func(o *Options) {
		o.Capturer, o.PauseErrors = hdCapturer{cap}, []error{errSecureFake}
	})
	for _, c := range append(slices.Clone(states), holding) {
		play(t, vw, log, clock, c.events)
		log.take(t, vw)
		cap.setErr(errSecureFake)
		r.ap.waitState(t, StateSecureDesktop)
		cap.setErr(nil)
		r.ap.waitState(t, StateControlling)
		ended(t, vw, log, c.name, c.letGo, c.rest)
	}
}

// Windows refuses input while an elevated window is in front.
func TestRefusedInput(t *testing.T) {
	_, vw, log, clock := controlled(t, nil)
	refuse := func(action string) { log.mu.Lock(); log.refuse = action; log.mu.Unlock() }
	refuse("down")
	play(t, vw, log, clock, row(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100), finger("move", 0, 400, 100), finger("up", 0, 400, 100)))
	if got := log.take(t, vw); len(got) != 0 {
		t.Fatalf("a press that was refused did %q", got)
	}
	for _, c := range []struct{ events, want []string }{
		{row(finger("down", 0, 100, 100), finger("move", 0, 300, 100), finger("up", 0, 300, 100)), row("pointer down left 100,100", "pointer move left 300,100", "let go")},
		{row(`{"kind":"pointer","action":"down","x":9,"y":9,"button":"left"}`, `{"kind":"pointer","action":"up","x":9,"y":9,"button":"left"}`), row("pointer down left 9,9", "let go")},
	} {
		refuse("up")
		sendJSON(t, vw, c.events...)
		waitFor(t, "the button to be let go", func() bool { return slices.Contains(log.got(), "let go") })
		refuse("")
		if got := log.take(t, vw); !slices.Equal(got, c.want) {
			t.Fatalf("got %q, want %q", got, c.want)
		}
	}
	// A flick comes all at once. Its lift must not be lost with a move.
	refuse("move")
	sendJSON(t, vw, finger("down", 0, 100, 100), finger("move", 0, 300, 100), finger("up", 0, 300, 100))
	waitFor(t, "the button to be let go", func() bool { return slices.Contains(log.got(), "let go") })
	refuse("")
	log.take(t, vw)
	// A drag whose move is refused goes on.
	play(t, vw, log, clock, row(finger("down", 0, 100, 100), landed))
	refuse("move")
	sendJSON(t, vw, finger("move", 0, 300, 100))
	log.arrived(t, vw)
	refuse("")
	sendJSON(t, vw, finger("move", 0, 400, 100), finger("up", 0, 400, 100))
	if got, want := log.take(t, vw), row("pointer down left 100,100", "pointer move left 400,100", "pointer up left 400,100"); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	// Windows may take the press of a click and refuse its lift.
	log.mu.Lock()
	log.refuse, log.half = "click", true
	log.mu.Unlock()
	sendJSON(t, vw, finger("down", 0, 100, 100), finger("up", 0, 100, 100))
	waitFor(t, "the button to be let go", func() bool { return slices.Contains(log.got(), "let go") })
}

// A key that is refused says nothing about a finger that holds the button.
func TestRefusedKeyDuringADrag(t *testing.T) {
	_, vw, log, clock := controlled(t, nil)
	for _, c := range []struct {
		name string
		end  func()
		want string
	}{
		{"lifted", func() { sendJSON(t, vw, finger("up", 0, 400, 100)) }, "pointer up left 400,100"},
		{"silent", func() { clock.advance(fingers.Silence) }, "let go"},
	} {
		play(t, vw, log, clock, row(finger("down", 0, 100, 100), landed, finger("move", 0, 300, 100)))
		log.take(t, vw)
		log.mu.Lock()
		log.refuse = "key down"
		log.mu.Unlock()
		sendJSON(t, vw, `{"kind":"key","action":"down","key":"left"}`)
		log.take(t, vw)
		c.end()
		waitFor(t, c.name+": the button to be let go", func() bool { return slices.Equal(log.got(), []string{c.want}) })
		log.take(t, vw)
		clock.advance(time.Second)
	}
}

// Windows may take only the first part of what is typed too, and leave a key
// down that no viewer will lift.
func TestHalfTypedIsLetGo(t *testing.T) {
	_, vw, log, _ := controlled(t, nil)
	for _, e := range []string{`{"kind":"key","text":"a"}`, `{"kind":"key","key":"enter"}`} {
		log.mu.Lock()
		log.refuse, log.half = "key", true
		log.mu.Unlock()
		sendJSON(t, vw, e)
		waitFor(t, e+" to be let go", func() bool { return slices.Contains(log.got(), "let go") })
		log.mu.Lock()
		log.refuse, log.half, log.lines = "", false, nil
		log.mu.Unlock()
	}
}
