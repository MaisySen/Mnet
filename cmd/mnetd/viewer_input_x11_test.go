//go:build linux

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"fintex.au/mnet/internal/daemon"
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
	every bool // each key by its name as it goes down and up, not what it types; and no move to where the mouse is
	x, y  int16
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
	case sym == 0xffe3:
		return "Ctrl"
	case sym == 0xffe9:
		return "Alt"
	case sym == 0xffeb:
		return "Super"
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
			if x.every && ev.RootX == x.x && ev.RootY == x.y {
				continue
			}
			x.x, x.y = ev.RootX, ev.RootY
			held := ""
			if ev.State&xproto.ButtonMask1 != 0 {
				held = " held"
			}
			x.lines = append(x.lines, fmt.Sprintf("move%s to %d,%d", held, ev.RootX, ev.RootY))
		case xproto.KeyPressEvent:
			if x.every {
				x.lines = append(x.lines, "down "+x.symbol(ev.Detail, 0))
			} else if s := x.symbol(ev.Detail, ev.State); s != "Shift" {
				x.lines = append(x.lines, "key "+s)
			}
		case xproto.KeyReleaseEvent:
			if x.every {
				x.lines = append(x.lines, "up "+x.symbol(ev.Detail, 0))
			} else if s := x.symbol(ev.Detail, ev.State); s == "Return" || s == "BackSpace" {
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
			r := controlledOnX(t, attended)
			v, vc := r.v, r.vc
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
			send(`{"kind":"key","key":"enter","action":"hold"}`, `{"kind":"key","key":"enter","action":"up"}`, `{"kind":"key","key":"enter","text":"a"}`, `{"kind":"key","key":"backspace","action":"down"}`, `{"kind":"key","key":"backspace","action":"up"}`)
			program.sees("unknown keys, then a known one", "key BackSpace", "key up BackSpace")
			if err := v.SendInput(inputEvent(t, `{"kind":"key","key":"f13"}`)); err == nil {
				t.Error("a key that no computer takes was sent")
			}
			if attended {
				send(`{"kind":"key","text":"a😀"}`, `{"kind":"key","text":"b"}`)
				program.sees("text without a key for it, then other text", "key b")
			}
			send(at("down", 0, 200, 150), passes(100*time.Millisecond), at("move", 0, 300, 150))
			program.sees("a drag begins", "move to 400,300", "press 1 at 400,300", "move held to 600,300")
			send(`{"kind":"key","key":"enter","action":"down"}`)
			program.sees("a key is held", "key Return", "key up Return")
			if err := vc.Withdraw(); err != nil {
				t.Fatal(err)
			}
			program.sees("control given back", "release 1 at 600,300")
		})
	}
}

// A viewer gone silent holds nothing, and the input process goes on.
func TestX11AttendedProcessLetsGoWhenTold(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	program.every = true
	p := attendedChild(t)
	use := func(ev string) error {
		return p.InjectAuthorized(inputEvent(t, ev), func() bool { return true })
	}
	for range 2 {
		for _, ev := range []string{`{"kind":"pointer","action":"down","button":"left","x":20,"y":20,"mods":["ctrl"]}`, `{"kind":"key","action":"down","key":"enter"}`} {
			if err := use(ev); err != nil {
				t.Fatal(err)
			}
		}
		if err := p.ReleaseAll(); err != nil {
			t.Fatal(err)
		}
		program.read()
		if n := len(program.lines); n < 6 || !slices.Equal(program.lines[n-6:], []string{"down Ctrl", "press 1 at 20,20", "down Return", "up Return", "release 1 at 20,20", "up Ctrl"}) {
			t.Fatalf("the program saw %q", program.lines)
		}
		program.lines = nil
	}
	// A pointer event that is refused still ends the grant, whatever refuses it.
	for _, ev := range []string{`{"kind":"pointer","action":"down","button":"back","x":20,"y":20}`, `{"kind":"pointer","action":"click","button":"left","x":640,"y":20}`} {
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

// The process that serves a headless host, stopped in the middle of a drag.
// The button's state is the X server's and outlives the process.
func TestX11HeadlessStopHarness(t *testing.T) {
	dir := os.Getenv("MNET_HEADLESS_STOP_FIXTURE")
	if dir == "" {
		t.Skip("owned subprocess fixture only")
	}
	host := &sessionHost{
		owner: newSessionHostOwner(), nodeName: "host", stateDir: dir, autoAccept: true, helloBudget: 3 * time.Second,
		peers: func() []daemon.SessionPeer {
			return []daemon.SessionPeer{{Name: "viewer", IPv4: "127.0.0.1", PublicKey: fixtureKey}}
		},
		audit:    &sessionLogger{path: filepath.Join(dir, "sessions.jsonl")},
		capturer: func(context.Context, string) (session.Capturer, error) { return newX11Capturer() },
		injector: newX11Injector,
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil || !host.owner.attachListener(ln) {
		os.Exit(2)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM)
	go func() { <-stop; host.owner.Close() }()
	fmt.Printf("listening on %s\n", ln.Addr())
	host.serve(ln)
	os.Exit(0)
}

func TestX11HeadlessStopLeavesNoButtonDown(t *testing.T) {
	for name, hello := range map[string]session.Hello{"with a grant": {ControlV1: true}, "without": {}} {
		t.Run(name, func(t *testing.T) {
			observer := startXvfb(t, 1280, 800)
			command := exec.Command(os.Args[0], "-test.run=^TestX11HeadlessStopHarness$")
			command.Env = append(os.Environ(), "MNET_HEADLESS_STOP_FIXTURE="+t.TempDir())
			out, err := command.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			defer command.Process.Kill()
			line, err := bufio.NewReader(out).ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			addr, err := net.ResolveTCPAddr("tcp", strings.TrimSpace(strings.TrimPrefix(line, "listening on ")))
			if err != nil {
				t.Fatal(err)
			}
			m, _, err := session.DialHello(dialListenerFixture(t, addr, "127.0.0.1"), "viewer", nil, hello)
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			var vc *session.ViewerControl
			if hello.ControlV1 {
				vc = session.NewViewerControl(nil)
			}
			v := session.ConnectViewerWithOptions(m, session.ViewerOptions{Control: vc})
			if vc != nil {
				waitAttended(t, vc, "allowed")
			}
			held := func() bool { _, _, mask := rootPointer(t, observer); return mask&xproto.ButtonMask1 != 0 }
			if err := v.SendInput(inputEvent(t, `{"kind":"pointer","action":"down","button":"left","x":20,"y":20}`)); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the button", held)
			if err := command.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			if err := command.Wait(); err != nil {
				t.Fatal(err)
			}
			if held() {
				t.Fatal("the process is gone and its button still down")
			}
		})
	}
}

// Screens of different sizes can make pictures of one size. An input process
// that finds another screen than the capture's gets no grant: every click
// would land in the wrong place.
func TestX11AttendedGrantNeedsTheSameScreen(t *testing.T) {
	for _, sizes := range [][4]int{{1280, 800, 2560, 1600}, {1920, 1080, 2880, 1620}, {1280, 800, 1280, 720}, {1280, 800, 1024, 800}, {2560, 1600, 2560, 1600}} {
		t.Run(fmt.Sprint(sizes), func(t *testing.T) {
			startXvfb(t, sizes[0], sizes[1])
			capture, err := newX11Capturer()
			if err != nil {
				t.Fatal(err)
			}
			want := "allowed"
			if sizes[0] != sizes[2] || sizes[1] != sizes[3] {
				want = "declined"
				startXvfb(t, sizes[2], sizes[3]) // the screen that is there by the time of the answer
			}
			waitAttended(t, attendedOnX(t, capture, false).vc, want)
		})
	}
}

// controlledOnX is a host on the test's screen, with its real injector, and a
// viewer it gave control.
func controlledOnX(t *testing.T, attended bool) *inputRig {
	t.Helper()
	if attended {
		screen, err := newX11Capturer()
		if err != nil {
			t.Fatal(err)
		}
		r := attendedOnX(t, screen, false)
		waitAttended(t, r.vc, "allowed")
		return r
	}
	_, addr := startListenerFixtureWith(t, 3*time.Second, nil, func(h *sessionHost) {
		h.capturer = func(context.Context, string) (session.Capturer, error) { return newX11Capturer() }
		h.injector = newInjector
	})
	m, _, err := session.DialHello(dialListenerFixture(t, addr, "127.0.0.1"), "viewer", nil, session.Hello{ControlV1: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	r := &inputRig{t: t, vc: session.NewViewerControl(nil)}
	r.v = session.ConnectViewerWithOptions(m, session.ViewerOptions{Control: r.vc})
	waitAttended(t, r.vc, "allowed")
	return r
}

// sendNow sends events by the viewer's own clock.
func (r *inputRig) sendNow(events ...string) {
	r.t.Helper()
	for _, ev := range events {
		if err := r.v.SendInput(inputEvent(r.t, ev)); err != nil {
			r.t.Fatalf("%s: %v", ev, err)
		}
	}
}

// attendedOnX is an attended session with the real input process, whose
// person has allowed control.
func attendedOnX(t *testing.T, capture session.Capturer, pointer bool) *inputRig {
	t.Helper()
	client, server := attendedPair(t, true)
	vc := session.NewViewerControl(nil)
	v := session.ConnectViewerWithOptions(client, session.ViewerOptions{Control: vc})
	ui := &fixtureAttendedUI{make(chan localPromptCall, 8)}
	r := &inputRig{t: t, v: v, vc: vc, ui: ui}
	_, done := serveAttendedSession(context.Background(), server, "peer", true, ui, capture, func() (session.Injector, error) {
		child := attendedChild(t)
		r.kill.Store(child.cmd.Process.Kill)
		return child, nil
	}, func() bool { return true }, nil)
	t.Cleanup(func() { client.Close(); <-done })
	r.active = takePrompt(t, ui, "active")
	waitAttended(t, vc, "available")
	ask := vc.Request
	if pointer {
		ask = vc.RequestPointer
	}
	if err := ask(); err != nil {
		t.Fatal(err)
	}
	takePrompt(t, ui, "control").answer <- "allow"
	return r
}

// Control that ends in the middle of an event ends the input process, which
// lets go. Viewing goes on, and so does control once it is allowed again.
func TestX11AttendedControlEndsInTheMiddle(t *testing.T) {
	ends := []struct {
		name, state string
		end         func(*inputRig)
	}{
		{"pause", "paused", func(r *inputRig) { r.active.answer <- "pause" }},
		{"revoke", "revoked", func(r *inputRig) { r.active.answer <- "revoke" }},
		{"withdrawal", "declined", func(r *inputRig) { _ = r.vc.Withdraw() }},
	}
	for _, what := range []string{"text", "scroll", "drag"} {
		for _, c := range ends {
			t.Run(what+", "+c.name, func(t *testing.T) {
				program := newXClient(t, startXvfb(t, 1280, 800))
				capture, err := newX11Capturer()
				if err != nil {
					t.Fatal(err)
				}
				r := attendedOnX(t, capture, false)
				waitAttended(t, r.vc, "allowed")
				// While the program has the X server to itself, the input
				// process stands still in the middle of what it does.
				hold := func() {
					t.Helper()
					if err := xproto.GrabServerChecked(program.c).Check(); err != nil {
						t.Fatal(err)
					}
				}
				most := 0
				switch what {
				case "text":
					most = 1000
					r.send(`{"kind":"key","text":"` + strings.Repeat("a", most) + `"}`)
					eventually(t, "the text", func() bool { program.read(); return len(program.lines) > 0 })
					hold()
				case "scroll":
					hold()
					most = 2 * 30
					r.send(`{"kind":"pointer","action":"scroll","dy":30}`)
				case "drag":
					r.send(`{"kind":"pointer","action":"down","button":"left","x":40,"y":40}`)
					program.sees("the press", "move to 40,40", "press 1 at 40,40")
					hold()
					most = 3 // the move, and the end of it
					r.send(`{"kind":"pointer","action":"move","x":90,"y":40}`)
				}
				time.Sleep(100 * time.Millisecond) // until the process is at it
				c.end(r)
				waitAttended(t, r.vc, c.state)
				if err := xproto.UngrabServerChecked(program.c).Check(); err != nil {
					t.Fatal(err)
				}
				eventually(t, "nothing held", func() bool {
					p, err := xproto.QueryPointer(program.c, program.setup.DefaultScreen(program.c).Root).Reply()
					if err != nil {
						t.Fatal(err)
					}
					k, err := xproto.QueryKeymap(program.c).Reply()
					if err != nil {
						t.Fatal(err)
					}
					return p.Mask == 0 && !slices.ContainsFunc(k.Keys, func(b byte) bool { return b != 0 })
				})
				if c.state != "paused" {
					if err := r.vc.Request(); err != nil {
						t.Fatalf("asking again: %v", err)
					}
				}
				r.allowAgain()
				if program.read(); len(program.lines) >= most {
					t.Fatalf("nothing was cut short: %d", len(program.lines))
				}
				program.lines = nil
				r.send(`{"kind":"key","text":"b"}`)
				program.sees("the next grant", "key b")
			})
		}
	}
}

// Wherever in an event its owner goes, that is what the injector says, and not
// that it failed.
func TestX11AttendedEventSaysThatItsOwnerWent(t *testing.T) {
	startXvfb(t, 1280, 800)
	input, err := newAttendedX11Injector()
	if err != nil {
		t.Fatal(err)
	}
	defer input.(*attendedX11Injector).Close()
	for _, event := range []string{
		`{"kind":"key","text":"ab"}`,
		`{"kind":"pointer","action":"scroll","dy":3}`,
		`{"kind":"pointer","action":"click","button":"left","x":5,"y":5}`,
	} {
		whole := 0
		if err := input.(authorizedInjector).InjectAuthorized(inputEvent(t, event), func() bool { whole++; return true }); err != nil {
			t.Fatalf("%s: %v", event, err)
		}
		for last := range whole {
			asked := 0
			err := input.(authorizedInjector).InjectAuthorized(inputEvent(t, event), func() bool { asked++; return asked <= last })
			if !errors.Is(err, errAttendedInputRetired) {
				t.Fatalf("%s, its owner gone after %d of %d questions: %v", event, last, whole, err)
			}
		}
	}
}

// An owner that goes is no failure, but a button that cannot be let go is one.
func TestX11AttendedReleaseThatFailsIsReported(t *testing.T) {
	var p *attendedProcessInjector
	t.Run("a press", func(inner *testing.T) { // the X server goes with it
		program := newXClient(inner, startXvfb(inner, 1280, 800))
		p = attendedChild(t)
		if err := p.InjectAuthorized(session.InputEvent{Kind: "pointer", Action: "down", Button: "left", X: 40, Y: 40}, func() bool { return true }); err != nil {
			t.Fatal(err)
		}
		program.sees("the press", "move to 40,40", "press 1 at 40,40")
	})
	if p == nil {
		t.Skip("no X server")
	}
	if p.Close() == nil {
		t.Fatal("a button that was not let go counts as let go")
	}
}

// The process says so itself, whatever else fails with the X server: only a
// release that failed tries a connection of its own.
func TestX11AttendedProcessFailsWithItsRelease(t *testing.T) {
	for _, held := range []bool{true, false} {
		t.Run(map[bool]string{true: "held", false: "nothing held"}[held], func(t *testing.T) {
			// Where the release tries again: no server, and never a real one.
			t.Setenv("DISPLAY", ":65000")
			in, commands := io.Pipe()
			replies, out := io.Pipe()
			defer replies.Close()
			ended, started := make(chan error, 1), false
			t.Run("an X server", func(t *testing.T) {
				startXvfb(t, 1280, 800)
				started = true
				go func() { ended <- runAttendedProcess(in, out, time.Minute) }()
				answers := json.NewDecoder(replies)
				var reply attendedProcessReply
				if err := answers.Decode(&reply); err != nil || !reply.OK {
					t.Fatalf("not ready: %v", err)
				}
				if !held {
					return
				}
				press := session.InputEvent{Kind: "pointer", Action: "down", Button: "left", X: 40, Y: 40, Mods: session.ModCtrl}
				if err := json.NewEncoder(commands).Encode(attendedProcessCommand{Kind: "input", ID: 1, Event: press}); err != nil {
					t.Fatal(err)
				}
				// Each press is said before it is made.
				for _, want := range []attendedProcessReply{
					{Kind: "holding", Keys: []byte{37}},
					{Kind: "holding", Buttons: []byte{1}, Keys: []byte{37}},
					{Kind: "input", ID: 1, OK: true, Buttons: []byte{1}, Keys: []byte{37}},
				} {
					var got attendedProcessReply
					if err := answers.Decode(&got); err != nil || !reflect.DeepEqual(got, want) {
						t.Fatalf("%+v, %v; want %+v", got, err, want)
					}
				}
			})
			commands.Close()
			if !started {
				t.Skip("no X server")
			}
			if t.Failed() {
				return // it waits for someone to read its next reply
			}
			err := <-ended
			if tried := err != nil && strings.Contains(err.Error(), "cannot connect to :65000"); tried != held {
				t.Fatalf("the process ended with %v", err)
			}
		})
	}
}

// An input process that dies in the middle of an event has given no answer to
// it. What it said before its presses is what is let go.
func TestX11AttendedProcessDiesInTheMiddleOfAnEvent(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	const dies = `echo '{"Kind":"ready","OK":true,"Width":640,"Height":480}' >&4
while read -r line <&3; do case $line in *input*)
  echo '{"Kind":"holding","Keys":"JQ=="}' >&4; echo '{"Kind":"holding","Buttons":"AQ==","Keys":"JQ=="}' >&4; kill -9 $$;;
esac; done`
	p, err := newInputProcessWithInit(exec.Command("/bin/sh", "-c", dies), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const ctrl, foreign = 37, 38
	for _, key := range []byte{ctrl, foreign} {
		program.holds(xproto.KeyPress, key)
	}
	program.holds(xproto.ButtonPress, 1)
	if err := p.InjectAuthorized(inputEvent(t, `{"kind":"pointer","action":"down","button":"left","x":9,"y":9,"mods":["ctrl"]}`), func() bool { return true }); err == nil || errors.Is(err, session.ErrInputRefused) {
		t.Errorf("a dead process answers %v", err)
	}
	if err := p.Close(); err == nil {
		t.Error("a killed process ended well")
	}
	if _, _, mask := rootPointer(t, program.c); mask&xproto.ButtonMask1 != 0 {
		t.Error("the button is still down")
	}
	if held := program.heldKeys(); !slices.Equal(held, []byte{foreign}) {
		t.Errorf("%v is down, want only what the process did not press", held)
	}
}

// A person at the computer holds the left button while a viewer taps.
func TestX11AttendedTapBesideAHeldButton(t *testing.T) {
	for _, pointer := range []bool{false, true} {
		t.Run(map[bool]string{false: "whole grant", true: "pointer grant"}[pointer], func(t *testing.T) {
			program := newXClient(t, startXvfb(t, 1280, 800))
			capture, err := newX11Capturer()
			if err != nil {
				t.Fatal(err)
			}
			r := attendedOnX(t, capture, pointer)
			v, vc := r.v, r.vc
			waitAttended(t, vc, "allowed")
			at := func(action string, x, y int) string { return fingerOn(action, 0, x, y, 1280, 800) }
			send := func(events ...string) {
				t.Helper()
				for _, e := range events {
					if err := v.SendInput(inputEvent(t, e)); err != nil {
						t.Fatal(err)
					}
				}
			}
			person := func(press, button byte) {
				t.Helper()
				if err := xtest.FakeInputChecked(program.c, press, button, 0, program.setup.DefaultScreen(program.c).Root, 0, 0, 0).Check(); err != nil {
					t.Fatal(err)
				}
			}
			person(xproto.ButtonPress, 1)
			x, y, _ := rootPointer(t, program.c)
			program.sees("the person's press", fmt.Sprintf("press 1 at %d,%d", x, y))
			if pointer {
				send(`{"kind":"pointer","action":"click","button":"left","x":30,"y":30}`)
				eventually(t, "the end", func() bool {
					select {
					case <-v.Mux.Closed():
						return true
					default:
						return false
					}
				})
				person(xproto.ButtonRelease, 1)
				program.sees("a pointer grant", fmt.Sprintf("release 1 at %d,%d", x, y))
				return
			}
			send(at("down", 30, 30), at("up", 30, 30)) // a tap
			send(at("down", 30, 30), at("move", 200, 30), at("up", 300, 30))
			// A mouse of a viewer that says no picture size: a press, and its release.
			send(`{"kind":"pointer","action":"down","button":"left","x":40,"y":40}`, `{"kind":"pointer","action":"up","button":"left","x":40,"y":40}`)
			send(`{"kind":"key","text":"a"}`)
			program.sees("beside the person's hand", "key a")
			person(xproto.ButtonRelease, 1)
			program.sees("the person lets go", fmt.Sprintf("release 1 at %d,%d", x, y))
			send(at("down", 100, 100), at("up", 100, 100))
			program.sees("the next tap", "move to 100,100", "press 1 at 100,100", "release 1 at 100,100")
			// The wheel is buttons too.
			person(xproto.ButtonPress, 5)
			send(`{"kind":"pointer","action":"scroll","dy":1}`, `{"kind":"pointer","action":"scroll","dy":-1}`)
			program.sees("a scroll beside a held wheel", "press 5 at 100,100", "press 4 at 100,100", "release 4 at 100,100")
		})
	}
}

// Text typed from spare keys is paced and can take seconds.
func TestX11TextEndsWithItsGrant(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	inj, err := newX11Injector()
	if err != nil {
		t.Fatal(err)
	}
	x := inj.(*x11Host)
	defer x.Close()
	checked, ok := inj.(interface {
		InjectAuthorized(session.InputEvent, func() bool) error
	})
	if !ok {
		t.Fatal("nothing asks whether the grant still holds")
	}
	var text strings.Builder
	for n := range 200 {
		text.WriteRune(rune(0x4e00 + n))
	}
	began := time.Now()
	err = checked.InjectAuthorized(session.InputEvent{Kind: "key", Text: text.String()}, func() bool { return time.Since(began) < 300*time.Millisecond })
	if took := time.Since(began); err == nil || took > time.Second {
		t.Fatalf("%v after %v", err, took)
	}
	// Characters of the layout need no pause: they are asked about one by one.
	program.read()
	program.lines = nil
	asked := 0
	err = checked.InjectAuthorized(session.InputEvent{Kind: "key", Text: "abcdef"}, func() bool { asked++; return asked <= 3 })
	program.read()
	if n := len(program.lines); err == nil || n < 1 || n > 3 {
		t.Fatalf("%v, and the program saw %q", err, program.lines)
	}
	// The injector goes on after a grant: a key it borrowed for a character
	// that was typed must not get another one before programs have read it.
	used := func() (last time.Time) {
		for _, key := range x.textKeys {
			if key.used.After(last) {
				last = key.used
			}
		}
		return last
	}
	time.Sleep(remapSettle) // so that nothing has to wait, and each stroke asks once
	before := used()
	asked = 0
	err = checked.InjectAuthorized(session.InputEvent{Kind: "key", Text: "\u5b57\u5b58"}, func() bool { asked++; return asked <= 2 })
	if err == nil || !used().After(before) {
		t.Fatalf("%v, and no key counts as typed since", err)
	}
	program.read()
	program.lines = nil
	if err := x.Inject(session.InputEvent{Kind: "key", Text: "a"}); err != nil {
		t.Fatal(err)
	}
	program.sees("a text without a grant to end", "key a")
}

// A viewer that never asked for control gets the wheel it always had: one
// notch for each event, down unless it says up, and never sideways.
func TestX11WheelWithoutAGrant(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	inj, err := newX11Injector()
	if err != nil {
		t.Fatal(err)
	}
	defer inj.(*x11Host).Close()
	x, y, _ := rootPointer(t, program.c)
	var want []string
	for _, c := range []struct{ dx, dy, button int }{{0, 5, 5}, {0, 0, 5}, {0, -3, 4}, {2, 1, 5}} {
		if err := inj.Inject(session.InputEvent{Kind: "pointer", Action: "scroll", DX: c.dx, DY: c.dy}); err != nil {
			t.Fatal(err)
		}
		want = append(want, fmt.Sprintf("press %d at %d,%d", c.button, x, y), fmt.Sprintf("release %d at %d,%d", c.button, x, y))
	}
	program.sees("the wheel", want...)
}

// The server keeps down what a lost connection pressed, so another connection
// has to lift it.
func TestX11ReleaseOutlivesItsConnection(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	program.every = true
	for name, release := range map[string]func(*x11Host) error{"let go": (*x11Host).ReleaseAll, "closed": (*x11Host).Close} {
		inj, err := newX11Injector()
		if err != nil {
			t.Fatal(err)
		}
		x := inj.(*x11Host)
		if err := x.InjectAuthorized(inputEvent(t, `{"kind":"pointer","action":"down","button":"left","x":20,"y":20,"mods":["ctrl","shift"]}`), nil); err != nil {
			t.Fatal(err)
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
		program.sees(name, "move to 20,20", "down Ctrl", "down Shift", "press 1 at 20,20", "release 1 at 20,20", "up Shift", "up Ctrl")
		if err := xtest.FakeInputChecked(program.c, xproto.MotionNotify, 0, 0, program.setup.DefaultScreen(program.c).Root, 0, 0, 0).Check(); err != nil {
			t.Fatal(err)
		}
		program.read()
		program.lines = nil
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
		`{"kind":"key","key":"c","mods":["ctrl"]}`,
		`{"kind":"pointer","action":"click","button":"left","x":20,"y":20,"mods":["shift"]}`,
		`{"kind":"key","key":"enter","action":"hold"}`,
		`{"kind":"key","key":"enter","text":"a"}`,
	} {
		if err := x.Inject(inputEvent(t, ev)); !errors.Is(err, session.ErrInputRefused) {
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
	if err := x.InjectAuthorized(inputEvent(t, `{"kind":"pointer","action":"scroll","dx":-9223372036854775808,"dy":2000000000}`), func() bool { return true }); err != nil {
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
