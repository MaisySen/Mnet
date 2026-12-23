//go:build linux

package main

import (
	"errors"
	"log"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/session"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// The keys of a shortcut on a US keyboard: Ctrl, Alt, Shift and Win of the
// left hand and of the right one.
var stopHands = [][]byte{{37, 64, 50, 133}, {105, 108, 62, 134}}

// stopKeys are those keys for a shortcut of attendedStops, and its last key.
func stopKeys(name string, hand []byte) []byte {
	var keys []byte
	for n, part := range []string{"Ctrl", "Alt", "Shift", "Win"} {
		if strings.Contains(name, part) {
			keys = append(keys, hand[n])
		}
	}
	return append(keys, map[bool]byte{true: 96, false: 119}[strings.Contains(name, "F12")])
}

func (x *xClient) presses(keys ...byte) {
	x.t.Helper()
	for _, key := range keys {
		x.holds(xproto.KeyPress, key)
	}
}

func (x *xClient) letsGo(keys ...byte) {
	x.t.Helper()
	for _, key := range keys {
		x.holds(xproto.KeyRelease, key)
	}
}

// The options of the layouts, each with the shortcut that hosting takes, and
// with whether it works with the keys of the left hand and of the right one.
// It has to work whatever else is held: a viewer can hold modifiers in a drag,
// with the same keys or with others.
func TestX11SafetyTakesAShortcutThatWorks(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	const both, left, right = 3, 1, 2
	first, ctrl, alt, shift := attendedStops[0].name, "Ctrl+Win+Delete", "Alt+Win+Delete", "Shift+Win+Delete"
	const some = " (if that fails, with the keys of the other side)"
	for _, c := range []struct {
		layouts, option, name string
		hands                 int
		keys                  [][]byte // where they are not in their usual places
	}{
		{"us,ru", "grp:win_space_toggle", first, both, nil}, {"us,ru", "grp:alts_toggle", ctrl, both, nil},
		{"us,ru", "grp:shifts_toggle", ctrl, both, nil}, {"us,ru", "grp:ctrls_toggle", alt, both, nil},
		{"us,ru", "grp:alt_shift_toggle", ctrl, both, nil}, {"us,ru", "grp:ctrl_shift_toggle", alt, both, nil}, {"us,ru", "grp:ctrl_alt_toggle", shift, both, nil},
		{"us,ru", "lv3:ralt_switch", first, left, nil}, {"us,ru", "lv3:lalt_switch", first, right, nil}, {"us,ru", "lv3:alt_switch", ctrl, both, nil},
		{"us,ru", "altwin:meta_alt", first, both, nil}, {"us,ru", "ctrl:nocaps", first, both, nil},
		{"us,ru", "altwin:swap_alt_win", first, both, [][]byte{{37, 133, 50, 64}, {105, 134, 62, 108}}},
		{"us,ru", "altwin:ctrl_alt_win", first, both, [][]byte{{64, 133, 50, 37}, {108, 134, 62, 105}}},
		{"us,ru", "ctrl:swapcaps", first, both, [][]byte{{66, 64, 50, 133}, stopHands[1]}},
		// One side changes the layout. A shortcut that takes only the other one
		// would be hard to find, or not be there: many layouts have one Alt.
		{"us,ru", "grp:lalt_lshift_toggle", ctrl, both, nil}, {"us,ru", "grp:lctrl_lshift_toggle", alt, both, nil},
		{"us,ru", "grp:rctrl_rshift_toggle", alt, both, nil}, {"us,ru", "grp:lctrl_lalt_toggle", shift, both, nil},
		{"us,ru", "grp:lctrl_lwin_toggle", first, both, nil},
		// One key does it alone. It is no Alt, Ctrl or Shift any more, and with
		// some versions of the keyboard data in no modifier's place either, but
		// a person still takes it for one.
		{"us,ru", "grp:lalt_toggle", ctrl, both, nil}, {"us,ru", "grp:toggle", ctrl, both, nil},
		{"us,ru", "grp:lshift_toggle", ctrl, both, nil}, {"us,ru", "grp:rshift_toggle", ctrl, both, nil},
		{"us,ru", "grp:lctrl_toggle", alt, both, nil}, {"us,ru", "grp:rctrl_toggle", alt, both, nil}, {"de,ru", "grp:rctrl_toggle", alt, left, nil},
		{"us,ru", "grp:lwin_toggle", first, both, nil}, {"us,ru", "grp:caps_toggle", first, both, nil}, // no part of the first
		{"de,ru", "grp:win_space_toggle", first, left, nil}, {"de,ru", "grp:lalt_lshift_toggle", ctrl, both, nil}, {"de,ru", "grp:lctrl_lalt_toggle", shift, both, nil},
		{"fr,ara", "grp:lalt_lshift_toggle", ctrl, both, nil}, {"fr,ara", "grp:lctrl_lshift_toggle", alt, left, nil},
		{"es,ru", "grp:lctrl_lalt_toggle", shift, both, nil}, {"es,ru", "grp:lalt_lshift_toggle", ctrl, both, nil}, {"es,ru", "grp:lctrl_lshift_toggle", alt, left, nil},
		// Neo has a second Delete on a letter.
		{"de:neo,ru", "grp:alt_shift_toggle", ctrl, both, nil}, {"de:neo,ru", "grp:win_space_toggle", first, left, nil},
		// Two of these together leave one that is no part of either.
		{"us,ru", "grp:alt_shift_toggle,lv3:alt_switch", ctrl, both, nil}, {"us,ru", "grp:alt_shift_toggle,grp:ctrl_alt_toggle", "", 0, nil}, {"us,ru", "grp:ctrl_shift_toggle,lv3:alt_switch", "", 0, nil},
		// Or one that works with some keys only while the viewer holds Shift. The
		// first would be worse: with de,ru no key of it works then.
		{"us,ru", "grp:alts_toggle,grp:lctrl_lshift_toggle", ctrl + some, right, nil}, {"us,ru", "grp:lalt_lshift_toggle,grp:rctrl_rshift_toggle", ctrl + some, left, nil}, {"de,ru", "grp:lalt_lshift_toggle,grp:lctrl_lshift_toggle", ctrl + some, right, nil},
	} {
		t.Run(c.layouts+" "+c.option, func(t *testing.T) {
			hands := stopHands
			if c.keys != nil {
				hands = c.keys
			}
			program.t = t
			var layouts, variants []string
			for _, name := range strings.Split(c.layouts, ",") {
				name, variant, _ := strings.Cut(name, ":")
				layouts, variants = append(layouts, name), append(variants, variant)
			}
			program.layout(strings.Join(layouts, ","), strings.Join(variants, ","), 0, strings.Split(c.option, ",")...)
			if slices.Contains([]string{"grp:alt_shift_toggle", "grp:ctrl_shift_toggle", "grp:ctrl_alt_toggle", "lv3:alt_switch"}, c.option) {
				// It is right not to take the first: no order of its keys gives it.
				for _, hand := range stopHands {
					for _, order := range [][]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
						keys := []byte{hand[order[0]], hand[order[1]], hand[order[2]]}
						program.presses(keys...)
						if _, _, mask := rootPointer(t, program.c); mask&attendedStops[0].modifiers == attendedStops[0].modifiers {
							t.Errorf("the keys %v give the first shortcut", keys)
						}
						program.letsGo(keys...)
					}
				}
			}
			safety, err := newAttendedSafety()
			if err == nil {
				safety.Close()
			}
			if c.name == "" {
				if err == nil {
					t.Fatalf("takes %s", safety.Shortcut())
				}
				for _, s := range attendedStops {
					if !strings.Contains(err.Error(), s.name) {
						t.Errorf("does not say that %s cannot work: %v", s.name, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if name := safety.Shortcut(); name != c.name {
				t.Fatalf("takes %s, want %s", name, c.name)
			}
			var held [][]byte // by the viewer: all sets of one hand, and each key of the other
			for n, hand := range hands {
				for set := range 16 {
					var keys []byte
					for m, key := range hand {
						if set>>m&1 != 0 {
							keys = append(keys, key)
						}
					}
					if n == 0 || len(keys) == 1 {
						held = append(held, keys)
					}
				}
			}
			for n, hand := range hands {
				if c.hands>>n&1 == 0 {
					continue
				}
				keys := stopKeys(c.name, hand)
				for _, others := range held {
					safety, err := newAttendedSafety()
					if err != nil {
						t.Fatal(err)
					}
					program.presses(others...)
					program.presses(keys...)
					select {
					case <-safety.Stopped():
					case <-time.After(300 * time.Millisecond):
						t.Errorf("the keys %v do not stop it while %v are held", keys, others)
					}
					program.letsGo(append(keys, others...)...)
					safety.Close()
				}
			}
		})
	}
}

// A desktop that opens its overview with Win alone takes that key, and hands
// the next one on to nobody but the window in front. That must not be the last
// one of the shortcut, in whatever order it is pressed.
func TestX11SafetyWorksBesideAnOverviewKey(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	program.layout("us,ru", "", 0, "grp:alt_shift_toggle")
	// What counts is the press, not the repeats of a key that stays down.
	if err := xproto.ChangeKeyboardControlChecked(program.c, xproto.KbAutoRepeatMode, []uint32{xproto.AutoRepeatModeOff}).Check(); err != nil {
		t.Fatal(err)
	}
	desktop, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(desktop.Close)
	root := xproto.Setup(desktop).DefaultScreen(desktop).Root
	if err := xproto.GrabKeyChecked(desktop, false, root, 0, 133, xproto.GrabModeAsync, xproto.GrabModeSync).Check(); err != nil {
		t.Fatal(err)
	}
	seen := make(chan byte, 16)
	go func() {
		for {
			ev, err := desktop.WaitForEvent()
			if ev == nil && err == nil {
				return
			}
			press, ok := ev.(xproto.KeyPressEvent)
			switch {
			case !ok:
				xproto.AllowEvents(desktop, xproto.AllowSyncKeyboard, xproto.TimeCurrentTime)
			case press.Detail == 133:
				seen <- 133
				xproto.AllowEvents(desktop, xproto.AllowSyncKeyboard, xproto.TimeCurrentTime)
			default:
				xproto.AllowEvents(desktop, xproto.AllowReplayKeyboard, xproto.TimeCurrentTime)
			}
		}
	}()
	for _, winFirst := range []bool{false, true} {
		safety, err := newAttendedSafety()
		if err != nil {
			t.Fatal(err)
		}
		keys := stopKeys(safety.Shortcut(), stopHands[0])
		if winFirst {
			slices.Reverse(keys[:len(keys)-1])
		}
		program.presses(keys...)
		waitSafetyStop(t, safety)
		program.letsGo(keys...)
		safety.Close()
	}
	select {
	case <-seen:
	default:
		t.Error("the desktop never had its key, so this shows nothing")
	}
}

// What is reserved at the start is what the person was told of. When it goes
// the session does, also where another shortcut would work then, and it goes
// on where only one that was not taken comes back.
func TestX11SafetyKeepsToItsShortcut(t *testing.T) {
	for _, c := range []struct {
		from, to string
		ends     bool
	}{
		{"grp:win_space_toggle", "grp:alt_shift_toggle", true},
		{"grp:alt_shift_toggle", "grp:ctrl_shift_toggle", true},
		{"grp:ctrl_shift_toggle", "grp:ctrl_alt_toggle", true},
		{"grp:ctrl_alt_toggle", "grp:alt_shift_toggle", true},
		{"grp:alt_shift_toggle", "grp:win_space_toggle", false},
		// It has to stay what it was taken as: with every key of both hands, or
		// with some of them where there was nothing better.
		{"grp:win_space_toggle", "grp:lalt_lshift_toggle", true},
		{"grp:win_space_toggle", "grp:lshift_toggle", true},
		{"grp:alts_toggle,grp:lctrl_lshift_toggle", "grp:win_space_toggle", false},
		{"grp:alts_toggle,grp:lctrl_lshift_toggle", "grp:lctrl_lshift_toggle", false},
		{"grp:alts_toggle,grp:lctrl_lshift_toggle", "grp:ctrl_shift_toggle", true},
	} {
		t.Run(c.from+" to "+c.to, func(t *testing.T) {
			program := newXClient(t, startXvfb(t, 640, 480))
			program.layout("us,ru", "", 0, strings.Split(c.from, ",")...)
			safety, err := newAttendedSafety()
			if err != nil {
				t.Fatal(err)
			}
			defer safety.Close()
			name := safety.Shortcut()
			program.layout("us,ru", "", 0, c.to)
			if c.ends {
				waitSafetyStop(t, safety)
				return
			}
			select {
			case <-safety.Stopped():
				t.Fatal("ended")
			case <-time.After(200 * time.Millisecond):
			}
			if now := safety.Shortcut(); now != name {
				t.Errorf("was %s and is %s", name, now)
			}
			keys := stopKeys(name, stopHands[1])
			program.presses(keys...)
			waitSafetyStop(t, safety)
			program.letsGo(keys...)
		})
	}
}

type logLines struct{ videoLog }

func (l *logLines) Write(p []byte) (int, error) { l.logf("%s", p); return len(p), nil }

func hearLog(t *testing.T) *logLines {
	said, before := &logLines{}, log.Writer()
	log.SetOutput(said)
	t.Cleanup(func() { log.SetOutput(before) })
	return said
}

// dialAttended asks to view, and tells how that ended.
func dialAttended(t *testing.T, dial func() (*session.Mux, error)) <-chan error {
	t.Helper()
	ended := make(chan error, 1)
	go func() {
		m, err := dial()
		if err == nil {
			<-m.Closed()
		}
		ended <- err
	}()
	return ended
}

// A whole session with each of the switches: its window and the console name
// the shortcut that works, and that one ends it.
func TestX11SessionNamesTheShortcutThatStopsIt(t *testing.T) {
	for option, name := range map[string]string{
		"grp:win_space_toggle": "Ctrl+Alt+Shift+F12", "grp:alt_shift_toggle": "Ctrl+Win+Delete",
		"grp:ctrl_shift_toggle": "Alt+Win+Delete", "grp:ctrl_alt_toggle": "Shift+Win+Delete",
	} {
		t.Run(option, func(t *testing.T) {
			said := hearLog(t)
			program := newXClient(t, startXvfb(t, 640, 480))
			program.layout("us,ru", "", 0, option)
			ui := &fixtureAttendedUI{make(chan localPromptCall, 8)}
			host, addr := startListenerFixtureWith(t, 3*time.Second, ui, func(h *sessionHost) { h.safety = newAttendedSafety })
			conn := dialListenerFixture(t, addr, "127.0.0.1")
			ended := dialAttended(t, func() (*session.Mux, error) { return session.DialAttendedView(conn, "viewer", nil) })
			takePrompt(t, ui, "view").answer <- "allow"
			window := takePrompt(t, ui, "active")
			args, err := attendedDialogArgs(window.prompt)
			if err != nil || !strings.Contains(strings.Join(args, "\n"), "Local stop shortcut: "+name+".") {
				t.Errorf("the window says %q: %v", args, err)
			}
			eventually(t, "the shortcut on the console", func() bool { return len(said.about("viewer views this desktop; "+name+" stops that")) == 1 })
			keys := stopKeys(name, stopHands[0])
			program.presses(keys...)
			select {
			case err := <-ended:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(5 * time.Second):
				t.Errorf("%s does not end the session", name)
			}
			program.letsGo(keys...)
			eventually(t, "the desktop to be free", func() bool { return !host.attendedBusy.Load() })
		})
	}
}

// Where nobody could stop a session nobody is asked for one. The person hears
// why in a window and on the console, and the viewer that it was refused.
func TestX11NoStopShortcutNoQuestion(t *testing.T) {
	said := hearLog(t)
	program := newXClient(t, startXvfb(t, 640, 480))
	program.layout("us,ru", "", 0, "grp:ctrl_shift_toggle", "lv3:alt_switch")
	ui := &fixtureAttendedUI{make(chan localPromptCall, 8)}
	host, addr := startListenerFixtureWith(t, 3*time.Second, ui, func(h *sessionHost) { h.safety = newAttendedSafety })
	dial := func() <-chan error {
		conn := dialListenerFixture(t, addr, "127.0.0.1")
		return dialAttended(t, func() (*session.Mux, error) { return session.DialAttendedView(conn, "viewer", nil) })
	}
	refused := func() {
		t.Helper()
		select {
		case err := <-dial():
			var refusal *session.RefusedError
			if !errors.As(err, &refusal) || !strings.Contains(refusal.Reason, "cannot offer its local stop now") {
				t.Fatalf("the viewer hears %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("the viewer waits")
		}
	}
	refused()
	window := takePrompt(t, ui, "refused") // and no question before it
	args, err := attendedDialogArgs(window.prompt)
	text := strings.Join(args, "\n")
	for _, part := range []string{"viewer wanted to view this desktop and was refused", "Win+Space", "Ctrl+Alt+Shift+F12", "Shift+Win+Delete"} {
		if err != nil || !strings.Contains(text, part) {
			t.Errorf("the window says %q, without %q: %v", text, part, err)
		}
	}
	if lines := said.about("refused viewer without a question"); len(lines) != 1 || !strings.Contains(lines[0], "Win+Space") {
		t.Errorf("the console says %q", lines)
	}

	// A viewer that keeps trying opens no more windows, and does not take the
	// desktop from anyone meanwhile.
	refused()
	window.answer <- "" // closed, and still no more
	refused()
	if host.attendedBusy.Load() {
		t.Error("the desktop is taken")
	}
	select {
	case call := <-ui.calls:
		t.Errorf("a second window beside the first: %+v", call.prompt)
	case <-time.After(100 * time.Millisecond):
	}

	// With what the window says to change, it works, and asks.
	program.layout("us,ru", "", 0, "grp:win_space_toggle")
	ended := dial()
	takePrompt(t, ui, "view").answer <- "deny"
	if err := <-ended; err == nil {
		t.Error("declined, and it shows")
	}
	eventually(t, "the shortcut to be free", func() bool {
		safety, err := newAttendedSafety()
		if err == nil {
			safety.Close()
		}
		return err == nil
	})
	// It worked in between, so when it is wrong again there is a window again.
	program.layout("us,ru", "", 0, "grp:ctrl_shift_toggle", "lv3:alt_switch")
	refused()
	window = takePrompt(t, ui, "refused")

	// Nobody closed that one. It goes when the next viewer can be asked about,
	// and does not say "refused" beside the question.
	program.layout("us,ru", "", 0, "grp:win_space_toggle")
	ended = dial()
	question := takePrompt(t, ui, "view")
	select {
	case <-window.ctx.Done():
	case <-time.After(2 * time.Second):
		t.Error("the window with the refusal stays beside the question")
	}
	question.answer <- "deny"
	<-ended
}

// A viewer that tries again and again must not cover the desktop with windows,
// nor fill the console. It hears of its refusal each time, and the audit log
// has every one, as for all other refusals.
func TestX11RefusalIsNotRepeated(t *testing.T) {
	said := hearLog(t)
	var why atomic.Pointer[error]
	is := func(text string) { err := errors.New(text); why.Store(&err) }
	is("one reason")
	ui := &fixtureAttendedUI{make(chan localPromptCall, 64)}
	host, addr := startListenerFixtureWith(t, 3*time.Second, ui, func(h *sessionHost) {
		h.safety = func() (attendedSafety, error) { return nil, *why.Load() }
	})
	tries := 0
	refused := func(times int) {
		t.Helper()
		for range times {
			tries++
			conn := dialListenerFixture(t, addr, "127.0.0.1")
			var refusal *session.RefusedError
			if _, err := session.DialAttendedView(conn, "viewer", nil); !errors.As(err, &refusal) || !strings.Contains(refusal.Reason, "cannot offer its local stop now") {
				t.Fatalf("the viewer hears %v", err)
			}
			conn.Close()
		}
	}
	// lines are what the console has on refusals: why, and that there was one.
	shows := func(reason string, lines int) localPromptCall {
		t.Helper()
		window := takePrompt(t, ui, "refused")
		if window.prompt.Reason != reason {
			t.Errorf("the window says %q, want %q", window.prompt.Reason, reason)
		}
		select {
		case call := <-ui.calls:
			t.Fatalf("one more window: %+v", call.prompt)
		case <-time.After(100 * time.Millisecond):
		}
		// The second line comes after the viewer has its answer.
		eventually(t, "the console", func() bool { return len(said.about("refused")) >= lines })
		if n := len(said.about("refused")); n != lines {
			t.Errorf("%d lines on the console, want %d: %q", n, lines, said.about("refused"))
		}
		return window
	}
	refused(1)
	shows("one reason", 2).answer <- "" // closed at once
	refused(1)
	is("another reason")
	refused(10)
	old := shows("another reason", 4)
	is("a third reason")
	refused(10)
	newest := shows("a third reason", 6)
	select {
	case <-old.ctx.Done():
	case <-time.After(2 * time.Second):
		t.Error("the window with the older reason stays beside the newer one")
	}
	newest.answer <- ""
	is("one reason") // not new either
	refused(10)
	select {
	case call := <-ui.calls:
		t.Fatalf("a reason that was shown just now comes back: %+v", call.prompt)
	case <-time.After(100 * time.Millisecond):
	}
	host.mu.Lock()
	host.refused["one reason"] = time.Now().Add(-refusalQuiet)
	host.mu.Unlock()
	refused(10)
	shows("one reason", 8)
	eventually(t, "the audit log", func() bool {
		b, err := os.ReadFile(host.audit.path)
		return err == nil && strings.Count(string(b), `"event":"refuse"`) == tries
	})
}

// A shortcut that goes while the question is there takes the question along.
func TestX11StopShortcutGoesWithItsQuestion(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	program.layout("us,ru", "", 0)
	ui := &fixtureAttendedUI{make(chan localPromptCall, 8)}
	host, addr := startListenerFixtureWith(t, 3*time.Second, ui, func(h *sessionHost) { h.safety = newAttendedSafety })
	conn := dialListenerFixture(t, addr, "127.0.0.1")
	ended := dialAttended(t, func() (*session.Mux, error) { return session.DialAttendedView(conn, "viewer", nil) })
	question := takePrompt(t, ui, "view")
	program.layout("us,ru", "", 0, "grp:alt_shift_toggle")
	select {
	case <-question.ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("still asks")
	}
	if err := <-ended; err == nil {
		t.Error("shows the desktop")
	}
	eventually(t, "the desktop to be free", func() bool { return !host.attendedBusy.Load() })
}
