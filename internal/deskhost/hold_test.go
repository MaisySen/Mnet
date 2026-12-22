package deskhost

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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
	refuse string // the action it fails
}

func (l *mouseLog) Inject(ev session.InputEvent) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.refuse != "" && ev.Action == l.refuse {
		return errors.New("refused")
	}
	switch ev.Action {
	case "down":
		if l.down == nil {
			l.down = map[string]bool{}
		}
		l.down[ev.Button] = true
	case "up":
		delete(l.down, ev.Button)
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
	if ev.ID != 0 || ev.FW != 0 || ev.FH != 0 {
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

// take waits until what was sent has arrived, and returns and forgets it.
func (l *mouseLog) take(t *testing.T, vw *viewer) []string {
	t.Helper()
	const end = `key "end of the row"`
	if err := vw.v.SendInput(session.InputEvent{Kind: "key", Text: "end of the row"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the events", func() bool { return slices.Contains(l.got(), end) })
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.lines[:len(l.lines)-1]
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

// sendJSON sends events as the phones' engine does (SessionViewer.SendInputJSON).
func sendJSON(t *testing.T, vw *viewer, events ...string) {
	t.Helper()
	for _, e := range events {
		var ev session.InputEvent
		if err := json.Unmarshal([]byte(e), &ev); err != nil {
			t.Fatalf("%s: %v", e, err)
		}
		if err := vw.v.SendInput(ev); err != nil {
			t.Fatalf("%s: %v", e, err)
		}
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
	r := startHost(t, opts, func(s *server) { s.now = clock.now })
	r.ap = ap
	vw := r.admit(t, "viewer", "127.0.0.1")
	r.grantControl(t, vw)
	return r, vw, log, clock
}

func TestComputerSaysWhatInputItTakes(t *testing.T) {
	_, vw, _, _ := controlled(t, nil)
	if got := vw.ctl.Snapshot().Inputs; !slices.Equal(got, []string{"touch", "text"}) {
		t.Fatalf("the viewer hears of %q", got)
	}
}

// The streams are those the phones' viewers, the browser viewer and the older
// desktop viewers produce.
func TestViewersEventsAsMouseAndKeyboard(t *testing.T) {
	_, vw, log, clock := controlled(t, nil)
	mouse := func(action, button string, x, y int) string {
		return fmt.Sprintf(`{"kind":"pointer","action":"%s","x":%d,"y":%d,"button":"%s"}`, action, x, y, button)
	}
	hover := func(x, y int) string {
		return fmt.Sprintf(`{"kind":"pointer","action":"move","x":%d,"y":%d,"fw":1920,"fh":1080}`, x, y)
	}
	type row struct {
		name   string
		events []string
		want   []string
	}
	run := func(rows []row) {
		for _, c := range rows {
			clock.advance(time.Second) // two rows are never a double tap
			sendJSON(t, vw, c.events...)
			if got := log.take(t, vw); !slices.Equal(got, c.want) {
				t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
			}
		}
	}
	run([]row{
		{"tap", []string{finger("down", 0, 960, 540), finger("up", 0, 960, 540)},
			[]string{"pointer down left 960,540", "pointer up left 960,540"}},
		{"tap of a finger that rolls a little", []string{finger("down", 0, 960, 540), finger("move", 0, 966, 543), finger("up", 0, 968, 545)},
			[]string{"pointer down left 960,540", "pointer up left 960,540"}},
		{"double tap, not quite on one spot", []string{finger("down", 0, 960, 540), finger("up", 0, 960, 541), finger("down", 0, 970, 548), finger("up", 0, 970, 548)},
			[]string{"pointer down left 960,540", "pointer up left 960,540", "pointer down left 960,540", "pointer up left 960,540"}},
		{"taps on two spots", []string{finger("down", 0, 960, 540), finger("up", 0, 960, 540), finger("down", 0, 990, 540), finger("up", 0, 990, 540)},
			[]string{"pointer down left 960,540", "pointer up left 960,540", "pointer down left 990,540", "pointer up left 990,540"}},
		{"drag", []string{finger("down", 0, 100, 100), finger("move", 0, 110, 100), finger("move", 0, 150, 120), finger("move", 0, 300, 400), finger("move", 0, 101, 101), finger("up", 0, 105, 104)},
			[]string{"pointer down left 100,100", "pointer move left 150,120", "pointer move left 300,400", "pointer move left 101,101", "pointer up left 105,104"}},
		{"flick, its moves dropped on the way", []string{finger("down", 0, 100, 100), finger("up", 0, 900, 100)},
			[]string{"pointer down left 100,100", "pointer up left 900,100"}},
		{"tap where a drag ended", []string{finger("down", 0, 100, 100), finger("up", 0, 900, 100), finger("down", 0, 905, 100), finger("up", 0, 905, 100)},
			[]string{"pointer down left 100,100", "pointer up left 900,100", "pointer down left 905,100", "pointer up left 905,100"}},
		{"tap where a drag began", []string{finger("down", 0, 100, 100), finger("up", 0, 900, 100), finger("down", 0, 105, 100), finger("up", 0, 105, 100)},
			[]string{"pointer down left 100,100", "pointer up left 900,100", "pointer down left 105,100", "pointer up left 105,100"}},
		{"finger held still, then dragged and held", []string{finger("down", 0, 100, 100), finger("move", 0, 100, 100), finger("move", 0, 100, 100), finger("move", 0, 200, 100), finger("move", 0, 200, 100), finger("up", 0, 200, 100)},
			[]string{"pointer down left 100,100", "pointer move left 200,100", "pointer up left 200,100"}},
		{"cancelled drag", []string{finger("down", 0, 100, 100), finger("move", 0, 300, 100), finger("cancel", 0, 300, 100), finger("move", 0, 400, 100)},
			[]string{"pointer down left 100,100", "pointer move left 300,100", "let go"}},
		{"pinch, the second finger up first", []string{finger("down", 0, 500, 500), finger("down", 1, 900, 500), finger("move", 0, 450, 500), finger("move", 1, 950, 500), finger("up", 1, 950, 500), finger("move", 0, 400, 500), finger("up", 0, 400, 500)},
			[]string{"pointer down left 500,500", "pointer move left 450,500", "pointer move left 400,500", "pointer up left 400,500"}},
		{"pinch, the first finger up first", []string{finger("down", 0, 500, 500), finger("down", 1, 900, 500), finger("up", 0, 500, 500), finger("move", 1, 950, 500), finger("up", 1, 950, 500)},
			[]string{"pointer down left 500,500", "pointer up left 500,500"}},
		{"cancelled pinch", []string{finger("down", 0, 500, 500), finger("down", 1, 900, 500), finger("cancel", 1, 900, 500), finger("move", 0, 450, 500), finger("cancel", 0, 450, 500)},
			[]string{"pointer down left 500,500", "pointer move left 450,500", "let go"}},
		{"second finger rests while the first taps again", []string{finger("down", 0, 500, 500), finger("down", 1, 900, 500), finger("up", 0, 500, 500), finger("down", 0, 100, 100), finger("move", 1, 901, 500), finger("up", 1, 901, 500), finger("up", 0, 100, 100)},
			[]string{"pointer down left 500,500", "pointer up left 500,500", "pointer down left 100,100", "pointer up left 100,100"}},
		{"finger down twice", []string{finger("down", 0, 100, 100), finger("down", 0, 300, 100), finger("up", 0, 300, 100)},
			[]string{"pointer down left 100,100", "pointer move left 300,100", "pointer up left 300,100"}},
		{"made against another picture", []string{fingerOn("down", 0, 100, 100, 1080, 1920), fingerOn("move", 0, 200, 100, 1080, 1920), fingerOn("up", 0, 200, 100, 1080, 1920)}, nil},
		{"half a picture size", []string{fingerOn("down", 0, 100, 100, 1920, 0), fingerOn("up", 0, 100, 100, 0, 1080)}, nil},
		{"up against another picture", []string{finger("down", 0, 100, 100), fingerOn("move", 0, 900, 900, 1080, 1920), fingerOn("up", 0, 900, 900, 1080, 1920)},
			[]string{"pointer down left 100,100", "let go"}},
		{"cancel against another picture", []string{finger("down", 0, 100, 100), fingerOn("cancel", 0, 900, 900, 1080, 1920)},
			[]string{"pointer down left 100,100", "let go"}},
		{"the other finger's up against another picture", []string{finger("down", 0, 100, 100), finger("down", 1, 500, 100), fingerOn("up", 1, 500, 100, 1080, 1920), finger("move", 0, 300, 100), finger("up", 0, 300, 100)},
			[]string{"pointer down left 100,100", "pointer move left 300,100", "pointer up left 300,100"}},
		{"typing", []string{`{"kind":"key","text":"héllo 😀"}`, `{"key":"enter","kind":"key"}`, `{"kind":"key","key":"backspace"}`, `{"kind":"key","text":"a\nb"}`},
			[]string{`key "héllo 😀"`, "key enter", "key backspace", `key "a\nb"`}},
		{"a phone's own buttons", []string{`{"kind":"nav","key":"back"}`, `{"kind":"nav","key":"home"}`, `{"kind":"nav","key":"recents"}`, `{"kind":"nav","key":"notifications"}`}, nil},
		{"older phone", []string{mouse("click", "left", 30, 40), `{"kind":"pointer","action":"scroll","dy":1}`},
			[]string{"pointer click left 30,40", "pointer scroll 0,0 by 0,1"}},
		{"older desktop viewer", []string{`{"kind":"pointer","action":"move","x":5,"y":6}`, mouse("down", "left", 5, 6), mouse("move", "", 6, 6), mouse("down", "right", 6, 6), mouse("up", "right", 6, 6), mouse("move", "left", 6, 6), mouse("up", "left", 7, 7)},
			[]string{"pointer move 5,6", "pointer down left 5,6", "pointer move 6,6", "pointer down right 6,6", "pointer up right 6,6", "pointer move left 6,6", "pointer up left 7,7"}},
		{"another finger while a button of a desktop viewer is down", []string{mouse("down", "left", 5, 6), mouse("down", "right", 5, 6), mouse("up", "right", 5, 6), finger("down", 1, 500, 500), finger("up", 1, 500, 500), mouse("up", "left", 5, 6)},
			[]string{"pointer down left 5,6", "pointer down right 5,6", "pointer up right 5,6", "pointer up left 5,6"}},
	})
	// From here on the viewer has a mouse: it moves without a button.
	run([]row{
		{"browser viewer's mouse", []string{hover(100, 100), hover(101, 100), finger("down", 0, 101, 100), finger("move", 0, 103, 100), finger("move", 0, 103, 100), finger("up", 0, 104, 100)},
			[]string{"pointer move 100,100", "pointer move 101,100", "pointer down left 101,100", "pointer move left 103,100", "pointer up left 104,100"}},
		{"browser viewer's right button", []string{strings.Replace(finger("down", 0, 50, 50), "left", "right", 1), strings.Replace(finger("up", 0, 52, 50), "left", "right", 1), `{"kind":"pointer","action":"scroll","x":1,"y":2,"dx":1,"dy":-3,"fw":1920,"fh":1080}`},
			[]string{"pointer down right 50,50", "pointer up right 52,50", "pointer scroll 1,2 by 1,-3"}},
		{"double click of a mouse", []string{finger("down", 0, 60, 60), finger("up", 0, 60, 60), finger("down", 0, 62, 60), finger("up", 0, 62, 60)},
			[]string{"pointer down left 60,60", "pointer up left 60,60", "pointer down left 62,60", "pointer up left 62,60"}},
	})
}

// Two taps far apart in time are two clicks, each where it was.
func TestSlowTapsAreNoDoubleTap(t *testing.T) {
	_, vw, log, clock := controlled(t, nil)
	sendJSON(t, vw, finger("down", 0, 960, 540), finger("up", 0, 960, 540))
	log.take(t, vw)
	clock.advance(doubleTap + time.Millisecond)
	sendJSON(t, vw, finger("down", 0, 965, 540), finger("up", 0, 965, 540))
	if got, want := log.take(t, vw), []string{"pointer down left 965,540", "pointer up left 965,540"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSilentFingerLetsGo(t *testing.T) {
	_, vw, log, clock := controlled(t, nil)
	sendJSON(t, vw, finger("down", 0, 100, 100), finger("move", 0, 300, 100))
	log.take(t, vw)
	// It is heard of each second, also by a second finger's word.
	for i := range 4 {
		clock.advance(touchSilence - time.Millisecond)
		sendJSON(t, vw, finger("move", i%2, 300, 100))
		if got := log.take(t, vw); len(got) != 0 {
			t.Fatalf("a finger held still did %q", got)
		}
	}
	time.Sleep(3 * releaseAgain)
	if got := log.got(); len(got) != 0 {
		t.Fatalf("a finger heard of was let go: %q", got)
	}
	clock.advance(touchSilence)
	waitFor(t, "the button to be let go", func() bool { return slices.Equal(log.got(), []string{"let go"}) })
	// What that finger still does is nothing, until it goes down again.
	log.take(t, vw)
	sendJSON(t, vw, finger("move", 0, 400, 100), finger("up", 0, 400, 100), finger("down", 0, 50, 50), finger("up", 0, 50, 50))
	if got, want := log.take(t, vw), []string{"pointer down left 50,50", "pointer up left 50,50"}; !slices.Equal(got, want) {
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

func TestFingerWithoutControlDoesNothing(t *testing.T) {
	_, vw, log, _ := controlled(t, nil)
	sendJSON(t, vw, finger("down", 0, 100, 100), finger("move", 0, 300, 100))
	log.take(t, vw)
	st := vw.ctl.Snapshot()
	if err := vw.ctl.Withdraw(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the button to be let go", func() bool { return slices.Equal(log.got(), []string{"let go"}) })
	for _, action := range []string{"move", "up", "down", "cancel", "click"} {
		var ev session.InputEvent
		if err := json.Unmarshal([]byte(finger(action, 0, 100, 100)), &ev); err != nil {
			t.Fatal(err)
		}
		ev.ControlSession, ev.ControlRequest = st.Session, st.Request
		sendRaw(t, vw, ev)
	}
	time.Sleep(200 * time.Millisecond)
	if got := log.got(); len(got) != 1 {
		t.Fatalf("input after control ended: %q", got)
	}
}

// The session layer asks the gate as well. This is the last check, under the
// lock that a release takes.
func TestNothingPassesAShutGate(t *testing.T) {
	log := &mouseLog{}
	h := &hands{inj: log, now: newClock().now}
	may := true
	in := &input{hands: h, gate: session.NewHostControl(nil), may: func() bool { return may }, hold: hold{w: 1920, h: 1080}}
	for _, ev := range []session.InputEvent{
		{Kind: "pointer", Action: "down", Button: "left", FW: 1920, FH: 1080}, {Kind: "pointer", Action: "down", Button: "left"},
		{Kind: "key", Key: "enter"}, {Kind: "key", Text: "a"},
	} {
		ev.ControlSession = in.gate.Snapshot().Session
		if err := in.Inject(ev); err != nil {
			t.Fatal(err)
		}
	}
	if got := log.got(); len(got) != 0 || in.hold.on {
		t.Fatalf("without control: %q", got)
	}
}

// The secure desktop lets go of the button; the finger that is still down when
// it has gone does not move the mouse about.
func TestFingerOverASecureDesktop(t *testing.T) {
	cap := &fakeCapturer{}
	r, vw, log, _ := controlled(t, func(o *Options) {
		o.Capturer, o.PauseErrors = hdCapturer{cap}, []error{errSecureFake}
	})
	sendJSON(t, vw, finger("down", 0, 100, 100), finger("move", 0, 300, 100))
	log.take(t, vw)
	cap.setErr(errSecureFake)
	r.ap.waitState(t, StateSecureDesktop)
	waitFor(t, "the button to be let go", func() bool { return slices.Equal(log.got(), []string{"let go"}) })
	cap.setErr(nil)
	r.ap.waitState(t, StateControlling)
	log.take(t, vw)
	sendJSON(t, vw, finger("move", 0, 500, 100), finger("up", 0, 500, 100))
	if got := log.take(t, vw); len(got) != 0 {
		t.Fatalf("the finger went on: %q", got)
	}
}

// Windows refuses input while an elevated window is in front.
func TestRefusedPressAndLift(t *testing.T) {
	_, vw, log, _ := controlled(t, nil)
	refuse := func(action string) { log.mu.Lock(); log.refuse = action; log.mu.Unlock() }
	refuse("down")
	sendJSON(t, vw, finger("down", 0, 100, 100), finger("move", 0, 300, 100), finger("up", 0, 300, 100))
	if got := log.take(t, vw); len(got) != 0 {
		t.Fatalf("a press that was refused did %q", got)
	}
	for _, lift := range []string{finger("up", 0, 100, 100), `{"kind":"pointer","action":"up","x":100,"y":100,"button":"left"}`} {
		refuse("up")
		sendJSON(t, vw, strings.Replace(lift, "up", "down", 1), lift)
		waitFor(t, "the button to be let go", func() bool { return slices.Contains(log.got(), "let go") })
		refuse("")
		if got, want := log.take(t, vw), []string{"pointer down left 100,100", "let go"}; !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}
