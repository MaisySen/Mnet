//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"fintex.au/mnet/internal/fingers"
	"fintex.au/mnet/internal/session"
)

// xClient is a program on the test's own screen: one window over all of it,
// with the keyboard focus. It writes down what it is sent.
type xClient struct {
	t     *testing.T
	c     *xgb.Conn
	setup *xproto.SetupInfo
	lines []string
}

func newXClient(t *testing.T, c *xgb.Conn) *xClient {
	t.Helper()
	x := &xClient{t: t, c: c, setup: xproto.Setup(c)}
	if err := xtest.Init(c); err != nil {
		t.Fatal(err)
	}
	screen := x.setup.DefaultScreen(c)
	window, err := xproto.NewWindowId(c)
	if err != nil {
		t.Fatal(err)
	}
	mask := uint32(xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease | xproto.EventMaskPointerMotion | xproto.EventMaskKeyPress | xproto.EventMaskKeyRelease | xproto.EventMaskExposure)
	if err := xproto.CreateWindowChecked(c, screen.RootDepth, window, screen.Root, 0, 0, screen.WidthInPixels, screen.HeightInPixels, 0, xproto.WindowClassInputOutput, screen.RootVisual, xproto.CwEventMask, []uint32{mask}).Check(); err != nil {
		t.Fatal(err)
	}
	xproto.MapWindow(c, window)
	eventually(t, "the window", func() bool {
		a, err := xproto.GetWindowAttributes(c, window).Reply()
		return err == nil && a.MapState == xproto.MapStateViewable
	})
	if err := xproto.SetInputFocusChecked(c, xproto.InputFocusPointerRoot, window, xproto.TimeCurrentTime).Check(); err != nil {
		t.Fatal(err)
	}
	x.read()
	x.lines = nil
	return x
}

// symbol is what a key types, by the rules every X program follows: Shift
// takes the second symbol, and so does Caps Lock for a letter without Shift.
func (x *xClient) symbol(code xproto.Keycode, state uint16) string {
	m, err := xproto.GetKeyboardMapping(x.c, code, 1).Reply()
	if err != nil {
		x.t.Fatal(err)
	}
	shift := state&xproto.ModMaskShift != 0
	if state&xproto.ModMaskLock != 0 && letterPair(m.Keysyms[0], m.Keysyms[1]) {
		shift = !shift
	}
	sym := m.Keysyms[0]
	if shift && m.Keysyms[1] != 0 {
		sym = m.Keysyms[1]
	}
	switch {
	case sym == 0xff0d:
		return "Return"
	case sym == 0xff08:
		return "BackSpace"
	case sym == 0xffe1 || sym == 0xffe2:
		return "Shift"
	case sym >= 0x01000000:
		return string(rune(sym - 0x01000000))
	case sym <= 0xff:
		return string(rune(sym))
	}
	return fmt.Sprintf("%#x", uint32(sym))
}

func (x *xClient) read() {
	x.t.Helper()
	if _, err := xproto.GetInputFocus(x.c).Reply(); err != nil {
		x.t.Fatal(err)
	}
	for {
		ev, err := x.c.PollForEvent()
		if err != nil {
			x.t.Fatal(err)
		}
		if ev == nil {
			return
		}
		switch ev := ev.(type) {
		case xproto.ButtonPressEvent:
			x.lines = append(x.lines, fmt.Sprintf("press %d at %d,%d", ev.Detail, ev.RootX, ev.RootY))
		case xproto.ButtonReleaseEvent:
			x.lines = append(x.lines, fmt.Sprintf("release %d at %d,%d", ev.Detail, ev.RootX, ev.RootY))
		case xproto.MotionNotifyEvent:
			held := ""
			if ev.State&xproto.ButtonMask1 != 0 {
				held = " held"
			}
			x.lines = append(x.lines, fmt.Sprintf("move%s to %d,%d", held, ev.RootX, ev.RootY))
		case xproto.KeyPressEvent:
			if s := x.symbol(ev.Detail, ev.State); s != "Shift" {
				x.lines = append(x.lines, "key "+s)
			}
		case xproto.KeyReleaseEvent:
			if s := x.symbol(ev.Detail, ev.State); s == "Return" || s == "BackSpace" {
				x.lines = append(x.lines, "key up "+s)
			}
		}
	}
}

// sees waits for exactly want, and forgets it.
func (x *xClient) sees(what string, want ...string) {
	x.t.Helper()
	for end := time.Now().Add(5 * time.Second); len(x.lines) < len(want) && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		x.read()
	}
	if !slices.Equal(x.lines, want) {
		x.t.Errorf("%s: the program saw\n %q\nwant\n %q", what, x.lines, want)
	}
	x.lines = nil
}

func (x *xClient) key(sym xproto.Keysym, presses ...byte) {
	x.t.Helper()
	code := keycodeFor(x.c, sym)
	if code == 0 {
		x.t.Fatalf("this keyboard has no key %#x", uint32(sym))
	}
	for _, press := range presses {
		if err := xtest.FakeInputChecked(x.c, press, code, 0, x.setup.DefaultScreen(x.c).Root, 0, 0, 0).Check(); err != nil {
			x.t.Fatal(err)
		}
	}
	x.read()
	x.lines = nil
}

// What a phone does, through a real session and the real injectors, as a
// program on a real X server sees it. The screen is twice the picture.
func TestX11ProgramSeesAPhonesFingers(t *testing.T) {
	for _, attended := range []bool{false, true} {
		t.Run(map[bool]string{false: "headless", true: "attended"}[attended], func(t *testing.T) {
			program := newXClient(t, startXvfb(t, 2560, 1440))
			var v *session.Viewer
			vc := session.NewViewerControl(nil)
			if attended {
				client, server := attendedPair(t, true)
				v = session.ConnectViewerWithOptions(client, session.ViewerOptions{Control: vc})
				ui := &fixtureAttendedUI{make(chan localPromptCall, 8)}
				screen, err := newX11Capturer()
				if err != nil {
					t.Fatal(err)
				}
				_, done := serveAttendedSession(context.Background(), server, "peer", true, ui, screen, func() (session.Injector, error) { return attendedChild(t), nil }, func() bool { return true }, nil)
				defer func() { client.Close(); <-done }()
				takePrompt(t, ui, "active")
				waitAttended(t, vc, "available")
				if err := vc.Request(); err != nil {
					t.Fatal(err)
				}
				takePrompt(t, ui, "control").answer <- "allow"
			} else {
				_, addr := startListenerFixtureWith(t, 3*time.Second, nil, func(h *sessionHost) {
					h.capturer = func(context.Context, string) (session.Capturer, error) { return newX11Capturer() }
					h.injector = newInjector
				})
				m, _, err := session.DialHello(dialListenerFixture(t, addr, "127.0.0.1"), "viewer", nil, session.Hello{ControlV1: true})
				if err != nil {
					t.Fatal(err)
				}
				defer m.Close()
				v = session.ConnectViewerWithOptions(m, session.ViewerOptions{Control: vc})
			}
			waitAttended(t, vc, "allowed")
			at := func(action string, id, x, y int) string { return fingerOn(action, id, x, y, 1280, 720) }
			send := func(events ...string) {
				t.Helper()
				for _, e := range events {
					if wait, isTime := strings.CutPrefix(e, "+"); isTime {
						d, _ := time.ParseDuration(wait)
						time.Sleep(d)
						continue
					}
					if err := v.SendInput(inputEvent(t, e)); err != nil {
						t.Fatal(err)
					}
				}
			}
			wheel := func(button, times int) []string {
				out := []string{"move to 1200,800"}
				for range times {
					out = append(out, fmt.Sprintf("press %d at 1200,800", button), fmt.Sprintf("release %d at 1200,800", button))
				}
				return out
			}
			two := func(dx, dy int) []string {
				var out []string
				for _, action := range []string{"down", "move", "up"} {
					x, y := 0, 0
					if action != "down" {
						x, y = dx, dy
					}
					out = append(out, at(action, 0, 500+x, 400+y), at(action, 1, 700+x, 400+y))
				}
				return out
			}

			send(at("down", 0, 100, 100), at("up", 0, 100, 100))
			program.sees("tap", "move to 200,200", "press 1 at 200,200", "release 1 at 200,200")
			send(at("down", 0, 200, 150), at("move", 0, 300, 150), at("move", 0, 400, 250), at("up", 0, 410, 260))
			program.sees("drag", "move to 400,300", "press 1 at 400,300", "move held to 600,300", "move held to 800,500", "move held to 820,520", "release 1 at 820,520")
			send(at("down", 0, 50, 60), passes(fingers.Hold+100*time.Millisecond), at("up", 0, 50, 60))
			program.sees("long press", "move to 100,120", "press 3 at 100,120", "release 3 at 100,120")
			// 60 pixels are a notch on a picture 720 high.
			send(two(0, -180)...)
			program.sees("two fingers up", wheel(5, 3)...)
			send(two(0, 120)...)
			program.sees("two fingers down", wheel(4, 2)...)
			send(two(-120, 0)...)
			program.sees("two fingers left", wheel(7, 2)...)
			send(two(60, 0)...)
			program.sees("two fingers right", wheel(6, 1)...)
			send(`{"kind":"key","text":"Hi, you"}`, `{"kind":"key","key":"backspace"}`, `{"kind":"key","key":"enter"}`)
			program.sees("typing", "key H", "key i", "key ,", "key  ", "key y", "key o", "key u", "key BackSpace", "key up BackSpace", "key Return", "key up Return")
			send(`{"kind":"key","key":"escape"}`, `{"kind":"key","key":"enter","action":"hold"}`, `{"kind":"key","key":"enter","action":"up"}`, `{"kind":"key","key":"enter","text":"a"}`, `{"kind":"key","key":"backspace","action":"down"}`, `{"kind":"key","key":"backspace","action":"up"}`)
			program.sees("unknown keys, then a known one", "key BackSpace", "key up BackSpace")
			if attended {
				send(`{"kind":"key","text":"a😀"}`, `{"kind":"key","text":"b"}`)
				program.sees("text without a key for it, then other text", "key b")
			}
			send(at("down", 0, 200, 150), passes(100*time.Millisecond), at("move", 0, 300, 150))
			program.sees("a drag begins", "move to 400,300", "press 1 at 400,300", "move held to 600,300")
			send(`{"kind":"key","key":"enter","action":"down"}`)
			program.sees("a key is held", "key Return")
			if err := vc.Withdraw(); err != nil {
				t.Fatal(err)
			}
			program.sees("control given back", "release 1 at 600,300", "key up Return")
		})
	}
}

// A viewer gone silent holds nothing, and the input process goes on.
func TestX11AttendedProcessLetsGoWhenTold(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	p := attendedChild(t)
	use := func(ev string) error {
		return p.InjectAuthorized(inputEvent(t, ev), func() bool { return true })
	}
	for range 2 {
		for _, ev := range []string{`{"kind":"pointer","action":"down","button":"left","x":20,"y":20}`, `{"kind":"key","action":"down","key":"enter"}`} {
			if err := use(ev); err != nil {
				t.Fatal(err)
			}
		}
		if err := p.ReleaseAll(); err != nil {
			t.Fatal(err)
		}
		program.read()
		if n := len(program.lines); n < 4 || !slices.Equal(program.lines[n-4:], []string{"press 1 at 20,20", "key Return", "release 1 at 20,20", "key up Return"}) {
			t.Fatalf("the program saw %q", program.lines)
		}
		program.lines = nil
	}
	// A pointer event that is refused still ends the grant, whatever refuses it.
	for _, ev := range []string{`{"kind":"pointer","action":"down","button":"back","x":20,"y":20}`, `{"kind":"pointer","action":"up","button":"left","x":20,"y":20}`, `{"kind":"pointer","action":"click","button":"left","x":640,"y":20}`} {
		p.Close()
		p = attendedChild(t)
		if err := p.InjectAuthorized(inputEvent(t, ev), func() bool { return true }); err == nil || errors.As(err, new(inputRefused)) {
			t.Errorf("%s: %v", ev, err)
		}
		eventually(t, "the end of the process", func() bool {
			select {
			case <-p.Stopped():
				return true
			default:
				return false
			}
		})
	}
	program.read()
	program.sees("nothing of these")
}

// The server keeps down what a lost connection pressed, so another connection
// has to lift it.
func TestX11ReleaseOutlivesItsConnection(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	for name, release := range map[string]func(*x11Host) error{"let go": (*x11Host).ReleaseAll, "closed": (*x11Host).Close} {
		inj, err := newX11Injector()
		if err != nil {
			t.Fatal(err)
		}
		x := inj.(*x11Host)
		for _, ev := range []string{`{"kind":"pointer","action":"down","button":"left","x":20,"y":20}`, `{"kind":"key","action":"down","key":"backspace"}`} {
			if err := x.Inject(inputEvent(t, ev)); err != nil {
				t.Fatal(err)
			}
		}
		x.conn.Close()
		if err := release(x); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		_, _, mask := rootPointer(t, program.c)
		keys, err := xproto.QueryKeymap(program.c).Reply()
		if err != nil {
			t.Fatal(err)
		}
		if mask&xproto.ButtonMask1 != 0 || slices.ContainsFunc(keys.Keys, func(b byte) bool { return b != 0 }) {
			t.Errorf("%s: still held: buttons %#x, keys %v", name, mask, keys.Keys)
		}
	}
}

func TestX11RefusesWhatItDoesNotKnow(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	inj, err := newX11Injector()
	if err != nil {
		t.Fatal(err)
	}
	x := inj.(*x11Host)
	defer x.Close()
	for _, ev := range []string{
		`{"kind":"pointer","action":"click","button":"back","x":20,"y":20}`,
		`{"kind":"pointer","action":"down","button":"Left","x":20,"y":20}`,
		`{"kind":"pointer","action":"up","button":"x","x":20,"y":20}`,
		`{"kind":"pointer","action":"click","button":"left","x":640,"y":20}`,
		`{"kind":"key","key":"tab"}`,
		`{"kind":"key","key":"enter","action":"click"}`,
		`{"kind":"key","key":"enter","action":"up"}`,
		`{"kind":"key","key":"enter","text":"a"}`,
	} {
		if err := x.Inject(inputEvent(t, ev)); !errors.As(err, new(inputRefused)) {
			t.Errorf("%s: %v", ev, err)
		}
	}
	program.read()
	program.sees("nothing of these")
	// Older viewers name no button for the left one.
	if err := x.Inject(inputEvent(t, `{"kind":"pointer","action":"click","x":20,"y":20}`)); err != nil {
		t.Fatal(err)
	}
	program.sees("a button without a name", "move to 20,20", "press 1 at 20,20", "release 1 at 20,20")
	// One event cannot turn the wheel for ever.
	if err := x.Inject(inputEvent(t, `{"kind":"pointer","action":"scroll","dx":-9223372036854775808,"dy":2000000000}`)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the wheel", func() bool { program.read(); return len(program.lines) >= 4*maxWheelTurns })
	if n := len(program.lines); n != 4*maxWheelTurns {
		t.Errorf("the wheel turned with %d events, want %d", n, 4*maxWheelTurns)
	}
}

// Num Lock is on on most desktops and Caps Lock on some. Neither may turn a
// phone's text into something else, or refuse it.
func TestX11AttendedTextBesideLocks(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	p := attendedChild(t)
	typed := func(text string) error {
		return p.InjectAuthorized(session.InputEvent{Kind: "key", Text: text}, func() bool { return true })
	}
	on := func(what string) {
		t.Helper()
		if err := typed("aB1!\n"); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		program.sees(what, "key a", "key B", "key 1", "key !", "key Return", "key up Return")
	}
	on("no lock")
	program.key(0xff7f, xproto.KeyPress, xproto.KeyRelease)
	if _, _, mask := rootPointer(t, program.c); mask&0xff == 0 {
		t.Fatal("Num Lock is not on")
	}
	on("Num Lock")
	program.key(0xffe5, xproto.KeyPress, xproto.KeyRelease)
	if _, _, mask := rootPointer(t, program.c); mask&xproto.ModMaskLock == 0 {
		t.Fatal("Caps Lock is not on")
	}
	on("Num Lock and Caps Lock")
	// A held Ctrl would make shortcuts of the text: refused, and the grant goes on.
	program.key(0xffe3, xproto.KeyPress)
	if err := typed("a"); !errors.As(err, new(inputRefused)) {
		t.Fatalf("with Ctrl held: %v", err)
	}
	program.key(0xffe3, xproto.KeyRelease)
	on("after Ctrl")
	for _, long := range []int{1025, 4097} {
		if err := typed(strings.Repeat("a", long)); !errors.As(err, new(inputRefused)) {
			t.Fatalf("a text of %d characters: %v", long, err)
		}
	}
	on("after texts that were too long")
	// Layouts name é by its old symbol.
	spare := program.setup.MaxKeycode
	per := 2
	if err := xproto.ChangeKeyboardMappingChecked(program.c, 1, spare, byte(per), []xproto.Keysym{0xe9, 0xc9}).Check(); err != nil {
		t.Fatal(err)
	}
	program.read()
	program.lines = nil
	if err := typed("éÉ"); err != nil {
		t.Fatal(err)
	}
	program.sees("letters of the layout", "key é", "key É")
}
