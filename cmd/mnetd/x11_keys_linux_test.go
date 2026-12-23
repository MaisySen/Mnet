//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"fintex.au/mnet/internal/session"
)

// injectorsOnX are the injector of a headless host and the input process of an
// attended one, each on a screen of its own with a program that sees every key.
func injectorsOnX(t *testing.T, test func(t *testing.T, program *xClient, inject func(ev string) error)) {
	for _, attended := range []bool{false, true} {
		t.Run(map[bool]string{false: "headless", true: "attended"}[attended], func(t *testing.T) {
			program := newXClient(t, startXvfb(t, 1280, 800))
			program.every = true
			test(t, program, injectorOn(t, attended))
		})
	}
}

// injectorOn starts the injector of one of the hosts on the screen of the test.
func injectorOn(t *testing.T, attended bool) (inject func(ev string) error) {
	t.Helper()
	var inj authorizedInjector
	if attended {
		inj = attendedChild(t)
	} else {
		host, err := newX11Injector()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { host.(*x11Host).Close() })
		inj = host.(*x11Host)
	}
	return func(ev string) error {
		return inj.InjectAuthorized(inputEvent(t, ev), func() bool { return true })
	}
}

// does injects events that must work, and waits for what the program sees.
func does(t *testing.T, program *xClient, inject func(string) error, what string, events []string, want ...string) {
	t.Helper()
	for _, ev := range events {
		if err := inject(ev); err != nil {
			t.Errorf("%s: %s: %v", what, ev, err)
		}
	}
	program.sees(what, want...)
}

// refuses injects an event that must do nothing, and says that nothing of it is held.
func refuses(t *testing.T, program *xClient, inject func(string) error, what, event string) {
	t.Helper()
	if err := inject(event); !errors.Is(err, session.ErrInputRefused) {
		t.Errorf("%s: %s: %v", what, event, err)
	}
	program.read()
	program.sees(what)
}

func (x *xClient) heldKeys() []byte {
	x.t.Helper()
	k, err := xproto.QueryKeymap(x.c).Reply()
	if err != nil {
		x.t.Fatal(err)
	}
	var out []byte
	for code := range 256 {
		if k.Keys[code/8]&(1<<(code%8)) != 0 {
			out = append(out, byte(code))
		}
	}
	return out
}

// holds has the person at the computer press or let go of a key or a button.
func (x *xClient) holds(what, code byte) {
	x.t.Helper()
	if err := xtest.FakeInputChecked(x.c, what, code, 0, x.setup.DefaultScreen(x.c).Root, 0, 0, 0).Check(); err != nil {
		x.t.Fatal(err)
	}
	x.read()
	x.lines = nil
}

// layout gives the screen's keyboard other layouts, as a desktop does, and
// takes the one of the given number into use. The menu key goes to the next.
func (x *xClient) layout(names, variants string, use int, options ...string) {
	x.t.Helper()
	path, err := exec.LookPath("setxkbmap")
	if err != nil {
		x.t.Skip("needs setxkbmap on the PATH")
	}
	args := []string{"-layout", names, "-variant", variants, "-option", "", "-option", "grp:menu_toggle"}
	for _, option := range options {
		args = append(args, "-option", option)
	}
	if out, err := exec.Command(path, args...).CombinedOutput(); err != nil {
		x.t.Fatalf("setxkbmap %s: %v: %s", names, err, out)
	}
	for range 4 {
		if _, _, mask := rootPointer(x.t, x.c); int(mask>>13)&3 == use {
			x.read()
			x.lines = nil
			return
		}
		x.holds(xproto.KeyPress, 135) // the menu key: the next one
		x.holds(xproto.KeyRelease, 135)
	}
	x.t.Fatalf("no layout %d in %s", use, names)
}

// The table of keys, written down a second time.
var keyboardSyms = map[string]xproto.Keysym{
	"enter": 0xff0d, "backspace": 0xff08, "tab": 0xff09, "escape": 0xff1b, "insert": 0xff63, "delete": 0xffff,
	"home": 0xff50, "left": 0xff51, "up": 0xff52, "right": 0xff53, "down": 0xff54, "pageup": 0xff55, "pagedown": 0xff56, "end": 0xff57,
	"f1": 0xffbe, "f2": 0xffbf, "f3": 0xffc0, "f4": 0xffc1, "f5": 0xffc2, "f6": 0xffc3, "f7": 0xffc4, "f8": 0xffc5, "f9": 0xffc6, "f10": 0xffc7, "f11": 0xffc8, "f12": 0xffc9,
	"printscreen": 0xff61, "meta": 0xffeb, "space": ' ',
	"plus": '+', "minus": '-', "equals": '=', "comma": ',', "period": '.', "slash": '/', "backslash": '\\',
	"semicolon": ';', "quote": '\'', "bracketleft": '[', "bracketright": ']', "backquote": '`',
}

func TestX11EveryKeyOfTheProtocol(t *testing.T) {
	injectorsOnX(t, func(t *testing.T, program *xClient, inject func(string) error) {
		pressed := func(name string, mods []string) {
			sym, known := keyboardSyms[name]
			if !known {
				if len(name) != 1 {
					t.Fatalf("this test does not know %q", name)
				}
				sym = xproto.Keysym(name[0])
			}
			plain, shifted := program.symbolOf(sym)
			around := map[string]string{"ctrl": "Ctrl", "alt": "Alt", "shift": "Shift", "meta": "Super"}
			var want []string
			for _, m := range mods {
				want = append(want, "down "+around[m])
			}
			if shifted { // which goes down before Super
				at := len(want)
				if slices.Contains(mods, "meta") {
					at--
				}
				want = slices.Insert(want, at, "down Shift")
			}
			want = append(want, "down "+plain, "up "+plain)
			for _, line := range slices.Backward(want[:len(want)-2]) {
				want = append(want, "up "+strings.TrimPrefix(line, "down "))
			}
			names, _ := json.Marshal(mods)
			does(t, program, inject, name+" with "+string(names), []string{fmt.Sprintf(`{"kind":"key","key":%q,"mods":%s}`, name, names)}, want...)
		}
		for _, name := range session.NamedKeys() {
			pressed(name, []string{})
			if name != "meta" {
				pressed(name, []string{"ctrl", "shift"})
			}
		}
		for _, name := range session.ShortcutKeys() {
			for _, mod := range []string{"ctrl", "alt", "meta"} {
				pressed(name, []string{mod})
			}
		}
		pressed("delete", []string{"ctrl", "alt"})
		pressed("l", []string{"meta"})
		pressed("t", []string{"ctrl", "alt", "shift", "meta"})
		does(t, program, inject, "a sign that has Shift already", []string{`{"kind":"key","key":"plus","mods":["ctrl","shift"]}`}, "down Ctrl", "down Shift", "down =", "up =", "up Shift", "up Ctrl")
		if held := program.heldKeys(); len(held) != 0 {
			t.Errorf("still held: %v", held)
		}
	})
}

// symbolOf is what the key that has sym says without Shift, and whether sym
// takes it.
func (x *xClient) symbolOf(sym xproto.Keysym) (plain string, shifted bool) {
	x.t.Helper()
	m, err := xproto.GetKeyboardMapping(x.c, x.setup.MinKeycode, byte(x.setup.MaxKeycode-x.setup.MinKeycode+1)).Reply()
	if err != nil {
		x.t.Fatal(err)
	}
	per := int(m.KeysymsPerKeycode)
	for level := range 2 {
		for at := 0; at < len(m.Keysyms); at += per {
			if m.Keysyms[at+level] == sym {
				return x.symbol(xproto.Keycode(int(x.setup.MinKeycode)+at/per), 0), level == 1
			}
		}
	}
	x.t.Fatalf("this keyboard has no key %#x", uint32(sym))
	return "", false
}

// The viewer says when a key repeats. The X server does it by itself for one
// that is down, also when the viewer's line stands still.
func TestX11HeldKeyRepeatsWhenTheViewerSaysSo(t *testing.T) {
	injectorsOnX(t, func(t *testing.T, program *xClient, inject func(string) error) {
		down, up := `{"kind":"key","key":"down","action":"down"}`, `{"kind":"key","key":"down","action":"up"}`
		once := []string{"down 0xff54", "up 0xff54"}
		does(t, program, inject, "a key held", []string{down}, once...)
		time.Sleep(time.Second) // servers repeat after 0.4 to 0.7 s
		program.read()
		program.sees("a line that stands still")
		does(t, program, inject, "its repeats and its end", []string{down, down, up}, slices.Concat(once, once)...)
		does(t, program, inject, "a click by its older name", []string{`{"kind":"key","key":"down","action":"click"}`}, once...)
	})
}

// Where a sign is, and whether it takes Shift, is the business of the
// computer's own keyboard. Nothing is borrowed for one that it does not have.
func TestX11ShortcutsFollowTheLayout(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	type press struct {
		name  string
		code  byte // 0 when it is refused
		shift bool
	}
	for _, c := range []struct {
		layouts, variants string
		use               int
		keys              []press
	}{
		{"de", "", 0, []press{{"plus", 35, false}, {"minus", 61, false}, {"slash", 16, true}, {"equals", 19, true}, {"quote", 51, true}, {"bracketleft", 0, false}, {"backslash", 0, false}, {"backquote", 0, false}, {"z", 29, false}, {"y", 52, false}, {"0", 19, false}}},
		{"fr", "", 0, []press{{"minus", 15, false}, {"period", 59, true}, {"a", 24, false}, {"q", 38, false}, {"m", 47, false}, {"1", 10, false}, {"0", 19, false}, {"bracketright", 0, false}}},
		{"us", "intl", 0, []press{{"quote", 0, false}, {"backquote", 0, false}, {"plus", 21, true}}},
		{"us", "dvorak", 0, []press{{"c", 31, false}, {"v", 60, false}, {"slash", 34, false}}},
		{"us,ru", "", 1, []press{{"c", 54, false}, {"q", 24, false}, {"5", 14, false}, {"minus", 20, false}, {"period", 61, false}, {"slash", 94, false}, {"bracketleft", 0, false}, {"space", 65, false}}},
		{"ru,fr", "", 0, []press{{"a", 24, false}, {"w", 52, false}}},
		{"us,fr", "", 1, []press{{"a", 24, false}, {"q", 38, false}, {"bracketleft", 0, false}}},
		{"ru,us", "", 0, []press{{"bracketleft", 0, false}, {"backquote", 0, false}}},
		// No Latin letters at all: the place of the key.
		{"kh", "", 0, []press{{"x", 53, false}}}, // it has an x with AltGr on the key of the minus
		{"ru", "", 0, []press{{"a", 38, false}, {"z", 52, false}, {"p", 33, false}, {"m", 58, false}, {"3", 12, false}}},
		// The list of symbols does not say where the third layout begins.
		{"gr,ru,us", "", 2, []press{{"q", 24, false}, {"c", 54, false}, {"minus", 0, false}, {"f5", 71, false}}},
		{"fr,ru,us", "", 2, []press{{"a", 0, false}, {"c", 54, false}}},
		{"de,ru,us", "", 2, []press{{"bracketleft", 0, false}, {"backslash", 0, false}}},
	} {
		t.Run(fmt.Sprintf("%s(%s) %d", c.layouts, c.variants, c.use), func(t *testing.T) {
			program.t = t
			program.layout(c.layouts, c.variants, c.use)
			inj, err := newX11Injector()
			if err != nil {
				t.Fatal(err)
			}
			x := inj.(*x11Host)
			defer x.Close()
			before := program.keymap()
			for _, k := range c.keys {
				err := x.InjectAuthorized(inputEvent(t, fmt.Sprintf(`{"kind":"key","key":%q,"mods":["ctrl"]}`, k.name)), nil)
				if k.code == 0 {
					if !errors.Is(err, session.ErrInputRefused) {
						t.Errorf("%s: %v", k.name, err)
					}
				} else if err != nil {
					t.Errorf("%s: %v", k.name, err)
				}
				var want []byte
				if k.code != 0 {
					ctrl, shift := byte(37), byte(50)
					want = []byte{ctrl, k.code}
					if k.shift {
						want = []byte{ctrl, shift, k.code}
					}
				}
				if got := program.pressedCodes(); !slices.Equal(got, want) {
					t.Errorf("%s pressed %v, want %v", k.name, got, want)
				}
			}
			if !slices.Equal(program.keymap(), before) {
				t.Error("the keyboard was changed")
			}
		})
	}
}

func (x *xClient) keymap() []xproto.Keysym {
	x.t.Helper()
	m, err := xproto.GetKeyboardMapping(x.c, x.setup.MinKeycode, byte(x.setup.MaxKeycode-x.setup.MinKeycode+1)).Reply()
	if err != nil {
		x.t.Fatal(err)
	}
	return m.Keysyms
}

// pressedCodes are the keycodes that went down since the last look. The
// injector waits for the server, so they are all there.
func (x *xClient) pressedCodes() (codes []byte) {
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
			return codes
		}
		if press, ok := ev.(xproto.KeyPressEvent); ok {
			codes = append(codes, byte(press.Detail))
		}
	}
}

// A key that a text borrowed for a character is no key of the keyboard: a
// shortcut must not depend on what was typed before it.
func TestX11ShortcutNeedsAKeyOfItsOwn(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	code := keycodeFor(program.c, '`')
	if err := xproto.ChangeKeyboardMappingChecked(program.c, 1, xproto.Keycode(code), 2, []xproto.Keysym{0xe9, 0xc9}).Check(); err != nil {
		t.Fatal(err)
	}
	inj, err := newX11Injector()
	if err != nil {
		t.Fatal(err)
	}
	x := inj.(*x11Host)
	defer x.Close()
	inject := func(ev string) error { return x.InjectAuthorized(inputEvent(t, ev), nil) }
	does(t, program, inject, "a text with the sign", []string{"{\"kind\":\"key\",\"text\":\"`\"}"}, "key `")
	program.every = true
	refuses(t, program, inject, "a shortcut with it", `{"kind":"key","key":"backquote","mods":["ctrl"]}`)
}

func mouse(action, button string, x int, mods ...string) string {
	names, _ := json.Marshal(append([]string{}, mods...))
	return fmt.Sprintf(`{"kind":"pointer","action":%q,"button":%q,"x":%d,"y":10,"mods":%s}`, action, button, x, names)
}

// The modifiers of a click and of the wheel go around it. Those of a held
// button go down before it and up after it, and with the last one that needs
// them. What comes in between leaves them alone.
func TestX11ModifiersAroundTheMouse(t *testing.T) {
	wheel := func(mods string, dx, dy int) string {
		return fmt.Sprintf(`{"kind":"pointer","action":"scroll","dx":%d,"dy":%d,"mods":%s}`, dx, dy, mods)
	}
	rows := []struct {
		name         string
		events, want []string
	}{
		{"click", stream(mouse("click", "left", 20, "ctrl")), stream("down Ctrl", "press 1 at 20,10", "release 1 at 20,10", "up Ctrl")},
		{"right click with all three", stream(mouse("click", "right", 20, "shift", "alt", "ctrl")),
			stream("down Ctrl", "down Alt", "down Shift", "press 3 at 20,10", "release 3 at 20,10", "up Shift", "up Alt", "up Ctrl")},
		{"wheel", stream(wheel(`["ctrl"]`, 0, -2)), stream("down Ctrl", "press 4 at 20,10", "release 4 at 20,10", "press 4 at 20,10", "release 4 at 20,10", "up Ctrl")},
		{"a wheel that does not turn", stream(wheel(`["ctrl"]`, 0, 0)), nil},
		{"drag", stream(mouse("down", "left", 20, "ctrl", "shift"), mouse("move", "left", 30), mouse("up", "left", 40)),
			stream("down Ctrl", "down Shift", "press 1 at 20,10", "move held to 30,10", "move held to 40,10", "release 1 at 40,10", "up Shift", "up Ctrl")},
		{"in the middle of a drag", stream(mouse("down", "left", 20, "ctrl"), wheel(`["ctrl"]`, 0, 1), `{"kind":"key","key":"c","mods":["ctrl"]}`, `{"kind":"key","key":"v","mods":["ctrl","shift"]}`, `{"kind":"key","key":"left"}`, mouse("up", "left", 20)),
			stream("down Ctrl", "press 1 at 20,10", "press 5 at 20,10", "release 5 at 20,10", "down c", "up c", "down Shift", "down v", "up v", "up Shift", "down 0xff51", "up 0xff51", "release 1 at 20,10", "up Ctrl")},
		{"two buttons, the first up first", stream(mouse("down", "left", 20, "ctrl"), mouse("down", "right", 20, "ctrl", "alt"), mouse("up", "left", 20), mouse("up", "right", 20)),
			stream("down Ctrl", "press 1 at 20,10", "down Alt", "press 3 at 20,10", "release 1 at 20,10", "release 3 at 20,10", "up Alt", "up Ctrl")},
		{"two buttons, the last up first", stream(mouse("down", "left", 20, "ctrl"), mouse("down", "middle", 20, "ctrl", "alt"), mouse("up", "middle", 20), mouse("up", "left", 20)),
			stream("down Ctrl", "press 1 at 20,10", "down Alt", "press 2 at 20,10", "release 2 at 20,10", "up Alt", "release 1 at 20,10", "up Ctrl")},
		{"a click beside a drag", stream(mouse("down", "left", 20, "ctrl"), mouse("click", "right", 20, "ctrl"), mouse("up", "left", 20)),
			stream("down Ctrl", "press 1 at 20,10", "press 3 at 20,10", "release 3 at 20,10", "release 1 at 20,10", "up Ctrl")},
	}
	injectorsOnX(t, func(t *testing.T, program *xClient, inject func(string) error) {
		for _, c := range rows {
			does(t, program, inject, "the way there", stream(mouse("move", "", 20)), "move to 20,10")
			does(t, program, inject, c.name, c.events, c.want...)
			if held := program.heldKeys(); len(held) != 0 {
				t.Errorf("%s: still held: %v", c.name, held)
			}
			does(t, program, inject, "the way back", stream(mouse("move", "", 10)), "move to 10,10")
		}
		does(t, program, inject, "a drag", stream(mouse("down", "left", 10, "ctrl")), "down Ctrl", "press 1 at 10,10")
		refuses(t, program, inject, "a text that would be shortcuts", `{"kind":"key","text":"wq"}`)
		does(t, program, inject, "its end", stream(mouse("up", "left", 10)), "release 1 at 10,10", "up Ctrl")
	})
}

// Of what the person at the computer holds nothing is pressed again, and
// nothing let go.
func TestX11LeavesThePersonsKeysAlone(t *testing.T) {
	injectorsOnX(t, func(t *testing.T, program *xClient, inject func(string) error) {
		code := func(sym xproto.Keysym) byte { return keycodeFor(program.c, sym) }
		does(t, program, inject, "the way there", stream(mouse("move", "", 20)), "move to 20,10")
		for name, ctrl := range map[string]byte{"left": code(0xffe3), "right": code(0xffe4)} {
			program.holds(xproto.KeyPress, ctrl)
			does(t, program, inject, name+" Ctrl and a shortcut", stream(`{"kind":"key","key":"c","mods":["ctrl"]}`), "down c", "up c")
			does(t, program, inject, name+" Ctrl and more", stream(`{"kind":"key","key":"c","mods":["ctrl","shift"]}`), "down Shift", "down c", "up c", "up Shift")
			does(t, program, inject, name+" Ctrl and the mouse", stream(mouse("click", "left", 20, "ctrl"), mouse("down", "left", 20, "ctrl", "alt"), mouse("up", "left", 20)),
				"press 1 at 20,10", "release 1 at 20,10", "down Alt", "press 1 at 20,10", "release 1 at 20,10", "up Alt")
			if held := program.heldKeys(); !slices.Equal(held, []byte{ctrl}) {
				t.Errorf("the person holds %d, and now %v is down", ctrl, held)
			}
			program.holds(xproto.KeyRelease, ctrl)
		}
		for _, key := range []struct {
			sym xproto.Keysym
			ev  string
		}{{'c', `{"kind":"key","key":"c","mods":["ctrl"]}`}, {0xff0d, `{"kind":"key","key":"enter"}`}, {0xff0d, `{"kind":"key","key":"enter","action":"down"}`}, {0xffeb, `{"kind":"key","key":"meta"}`}} {
			program.holds(xproto.KeyPress, code(key.sym))
			refuses(t, program, inject, "a key that the person holds", key.ev)
			if held := program.heldKeys(); !slices.Equal(held, []byte{code(key.sym)}) {
				t.Errorf("the person holds %#x, and now %v is down", uint32(key.sym), held)
			}
			program.holds(xproto.KeyRelease, code(key.sym))
		}
		// A person at the computer who holds Shift makes a cut of a Delete.
		program.holds(xproto.KeyPress, code(0xffe1))
		if strings.HasSuffix(t.Name(), "attended") {
			refuses(t, program, inject, "beside the person's Shift", `{"kind":"key","key":"delete"}`)
			refuses(t, program, inject, "a shortcut beside the person's Shift", `{"kind":"key","key":"w","mods":["ctrl"]}`)
		}
		does(t, program, inject, "with the person's Shift", stream(`{"kind":"key","key":"tab","mods":["shift"]}`), "down 0xff09", "up 0xff09")
		program.holds(xproto.KeyRelease, code(0xffe1))
		// Locks are on, and held by nobody.
		for _, lock := range []xproto.Keysym{symNumLock, symCapsLock} {
			program.key(lock, xproto.KeyPress, xproto.KeyRelease)
		}
		does(t, program, inject, "beside the locks", stream(`{"kind":"key","key":"c","mods":["ctrl"]}`, `{"kind":"key","key":"delete"}`), "down Ctrl", "down c", "up c", "up Ctrl", "down 0xffff", "up 0xffff")
	})
}

// Many people make another Ctrl of Caps Lock. It has the same symbol as the
// left one, and is on without that one being down.
func TestX11LeavesThePersonsOtherCtrlAlone(t *testing.T) {
	injectorsOnX(t, func(t *testing.T, program *xClient, inject func(string) error) {
		program.layout("us", "", 0)
		if out, err := exec.Command("setxkbmap", "-option", "ctrl:nocaps").CombinedOutput(); err != nil {
			t.Fatalf("setxkbmap: %v: %s", err, out)
		}
		const caps = 66
		program.holds(xproto.KeyPress, caps)
		does(t, program, inject, "a shortcut", stream(`{"kind":"key","key":"c","mods":["ctrl"]}`), "down c", "up c")
		if held := program.heldKeys(); !slices.Equal(held, []byte{caps}) {
			t.Errorf("the person holds %d, and now %v is down", caps, held)
		}
	})
}

// A key of the number pad types a digit or a point only with Num Lock, and
// something else with Shift. It is no key for a shortcut.
func TestX11ShortcutsKeepOffTheNumberPad(t *testing.T) {
	k := &keyboard{first: 8, per: 4, syms: make([]xproto.Keysym, 4*248)}
	copy(k.keySyms(9), []xproto.Keysym{0xff9f, '.', 0xff9f, '.'})
	copy(k.keySyms(20), []xproto.Keysym{0xff9c, 0xffb1, '1', '1'})
	if code, _, err := k.sign('.'); !errors.Is(err, session.ErrInputRefused) {
		t.Errorf("a point on key %d: %v", code, err)
	}
	if code := k.letter('1'); code != 0 {
		t.Errorf("a 1 on key %d", code)
	}
	copy(k.keySyms(60), []xproto.Keysym{'.', ':', '.', ':'})
	copy(k.keySyms(10), []xproto.Keysym{'!', 0, 0, '1'})
	if code, shift, err := k.sign('.'); code != 60 || shift || err != nil {
		t.Errorf("a point on key %d, %v: %v", code, shift, err)
	}
	if code := k.letter('1'); code != 10 {
		t.Errorf("a 1 on key %d", code)
	}
}

// Ctrl+Alt+F1 to F12 can switch to another console, away from X. It does not
// matter who holds which part of it.
func TestX11LeavesTheConsoleAlone(t *testing.T) {
	injectorsOnX(t, func(t *testing.T, program *xClient, inject func(string) error) {
		for n := 1; n <= 12; n++ {
			for _, mods := range []string{`["ctrl","alt"]`, `["ctrl","alt","shift"]`, `["ctrl","alt","shift","meta"]`} {
				refuses(t, program, inject, "a console", fmt.Sprintf(`{"kind":"key","key":"f%d","mods":%s}`, n, mods))
			}
		}
		does(t, program, inject, "a drag", stream(mouse("move", "", 20), mouse("down", "left", 20, "ctrl", "alt")), "move to 20,10", "down Ctrl", "down Alt", "press 1 at 20,10")
		refuses(t, program, inject, "the drag's modifiers", `{"kind":"key","key":"f2"}`)
		does(t, program, inject, "its end", stream(mouse("up", "left", 20)), "release 1 at 20,10", "up Alt", "up Ctrl")
		ctrl := keycodeFor(program.c, 0xffe3)
		program.holds(xproto.KeyPress, ctrl)
		refuses(t, program, inject, "the person's Ctrl", `{"kind":"key","key":"f3","mods":["alt"]}`)
		program.holds(xproto.KeyRelease, ctrl)
		does(t, program, inject, "what is no console", stream(`{"kind":"key","key":"f4","mods":["alt"]}`), "down Alt", "down 0xffc1", "up 0xffc1", "up Alt")
	})
}

// The input process has no gate of a session, and checks each event itself.
// One that it refuses for its keys leaves the grant as it is.
func TestX11InputChecksEachEventItself(t *testing.T) {
	injectorsOnX(t, func(t *testing.T, program *xClient, inject func(string) error) {
		for _, ev := range []string{
			`{"kind":"key","key":"c"}`,
			`{"kind":"key","key":"c","mods":["shift"]}`,
			`{"kind":"key","key":"c","mods":["ctrl"],"action":"down"}`,
			`{"kind":"key","key":"meta","action":"down"}`,
			`{"kind":"key","key":"f13"}`,
			`{"kind":"key","key":"enter","action":"hold"}`,
			`{"kind":"key","key":"enter","text":"a"}`,
			`{"kind":"key","key":"enter","x":3}`,
			`{"kind":"key","text":"a","mods":["ctrl"]}`,
			`{"kind":"key"}`,
			mouse("move", "", 30, "ctrl"),
			mouse("up", "left", 30, "ctrl"),
			mouse("click", "left", 30, "meta"),
			`{"kind":"pointer","action":"scroll","dy":1,"mods":["meta"]}`,
		} {
			refuses(t, program, inject, "an event that no viewer may send", ev)
		}
		does(t, program, inject, "afterwards", stream(`{"kind":"key","key":"c","mods":["ctrl"]}`), "down Ctrl", "down c", "up c", "up Ctrl")
	})
}

// A keyboard without the modifier: nothing is pressed, and the grant goes on.
func TestX11KeyboardWithoutAModifier(t *testing.T) {
	injectorsOnX(t, func(t *testing.T, program *xClient, inject func(string) error) {
		for _, sym := range []xproto.Keysym{0xffe9, 0xffea} {
			for code := keycodeFor(program.c, sym); code != 0; code = keycodeFor(program.c, sym) {
				if err := xproto.ChangeKeyboardMappingChecked(program.c, 1, xproto.Keycode(code), 1, []xproto.Keysym{0}).Check(); err != nil {
					t.Fatal(err)
				}
			}
		}
		program.read()
		program.lines = nil
		refuses(t, program, inject, "a shortcut", `{"kind":"key","key":"c","mods":["ctrl","alt"]}`)
		refuses(t, program, inject, "a click", mouse("click", "left", 30, "ctrl", "alt"))
		refuses(t, program, inject, "a drag", mouse("down", "left", 30, "ctrl", "alt"))
		does(t, program, inject, "without it", stream(`{"kind":"key","key":"c","mods":["ctrl"]}`), "down Ctrl", "down c", "up c", "up Ctrl")
	})
}

// Control can end while the injector looks at the keyboard: then it presses
// nothing any more.
func TestX11InputEndsWithItsControl(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	program.every = true
	headless, err := newX11Injector()
	if err != nil {
		t.Fatal(err)
	}
	defer headless.(*x11Host).Close()
	attended, err := newAttendedX11Injector()
	if err != nil {
		t.Fatal(err)
	}
	defer attended.(*attendedX11Injector).Close()
	for name, c := range map[string]struct {
		inj   authorizedInjector
		asked int // how often it hears that control goes on
	}{"headless": {headless.(*x11Host), 0}, "attended": {attended.(*attendedX11Injector), 1}} {
		for _, ev := range []string{`{"kind":"key","key":"enter"}`, `{"kind":"key","key":"c","mods":["ctrl"]}`, `{"kind":"pointer","action":"scroll","dy":2}`,
			mouse("click", "left", 20, "ctrl"), mouse("click", "left", 20), mouse("down", "left", 20, "ctrl"), mouse("down", "left", 20)} {
			left := c.asked
			err := c.inj.InjectAuthorized(inputEvent(t, ev), func() bool { left--; return left >= 0 })
			if !errors.Is(err, errAttendedInputRetired) || errors.Is(err, session.ErrInputRefused) {
				t.Errorf("%s: %s: %v", name, ev, err)
			}
			program.read()
			program.sees(name + ": " + ev)
		}
	}
}

// The key of the menus is the left Super, or the right one where there is no
// left one.
func TestX11MetaIsWhicheverSuperThereIs(t *testing.T) {
	injectorsOnX(t, func(t *testing.T, program *xClient, inject func(string) error) {
		does(t, program, inject, "the left one", stream(`{"kind":"key","key":"meta"}`), "down Super", "up Super")
		for code := keycodeFor(program.c, 0xffeb); code != 0; code = keycodeFor(program.c, 0xffeb) {
			if err := xproto.ChangeKeyboardMappingChecked(program.c, 1, xproto.Keycode(code), 1, []xproto.Keysym{0}).Check(); err != nil {
				t.Fatal(err)
			}
		}
		does(t, program, inject, "the right one", stream(`{"kind":"key","key":"meta"}`), "down 0xffec", "up 0xffec")
	})
}

// fakeTool is a directory with a program of that name in it.
func fakeTool(t *testing.T, name, does string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+does+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Whichever part of an event fails, what was pressed for it is let go.
func TestX11PartThatFailsHoldsNothing(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	inj, err := newX11Injector()
	if err != nil {
		t.Fatal(err)
	}
	x := inj.(*x11Host)
	defer x.Close()
	t.Setenv("PATH", fakeTool(t, "xclip", "exec cat >/dev/null")+":"+os.Getenv("PATH"))
	broken := errors.New("broken")
	for _, ev := range []string{
		`{"kind":"key","text":"A!"}`,
		`{"kind":"key","text":"pasted, ctrl and v"}`,
		`{"kind":"key","key":"plus","mods":["ctrl","alt"]}`,
		mouse("down", "left", 20, "ctrl", "shift"),
		mouse("click", "left", 20, "ctrl", "shift"),
		`{"kind":"pointer","action":"scroll","dy":1,"mods":["ctrl","shift"]}`,
	} {
		least := 3
		if x.textMode = ""; strings.Contains(ev, "pasted") {
			x.textMode, least = "clipboard", 2
		}
		for part, whole := 1, false; !whole; part++ {
			presses := 0
			x.tell = func([]byte, []byte) error {
				if presses++; presses == part {
					return broken
				}
				return nil
			}
			err := x.InjectAuthorized(inputEvent(t, ev), nil)
			if whole = presses < part; whole {
				if err != nil || presses < least {
					t.Errorf("%s: %v after %d presses", ev, err, presses)
				}
				if err := x.ReleaseAll(); err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, broken) || errors.Is(err, session.ErrInputRefused) {
				t.Errorf("%s, press %d: %v", ev, part, err)
			}
			_, _, mask := rootPointer(t, program.c)
			if held := program.heldKeys(); mask != 0 || len(held) != 0 || len(x.keys) != 0 || len(x.heldButtons()) != 0 || x.heldMods() != 0 {
				t.Errorf("%s, press %d: still held: %#x, keys %v; the injector knows of %v, %v and %v", ev, part, mask, held, x.heldButtons(), x.keys, x.heldMods())
			}
		}
	}
}

// A drag with Ctrl, through a session, and whatever ends it.
func TestX11NothingStaysHeld(t *testing.T) {
	for _, c := range []struct {
		name, only string
		end        func(*inputRig) error
	}{
		{"silence", "", func(*inputRig) error { return nil }},
		{"the viewer gives control back", "", func(r *inputRig) error { return r.vc.Withdraw() }},
		{"the viewer goes", "", func(r *inputRig) error { r.v.Mux.Close(); return nil }},
		{"control is paused", "attended", func(r *inputRig) error { r.active.answer <- "pause"; return nil }},
		{"control is revoked", "attended", func(r *inputRig) error { r.active.answer <- "revoke"; return nil }},
		{"the input process is killed", "attended", func(r *inputRig) error { return r.kill.Load().(func() error)() }},
	} {
		for _, attended := range []bool{false, true} {
			if c.only == "attended" && !attended {
				continue
			}
			t.Run(c.name+map[bool]string{false: ", headless", true: ", attended"}[attended], func(t *testing.T) {
				program := newXClient(t, startXvfb(t, 1280, 800))
				program.every = true
				r := controlledOnX(t, attended)
				// No size of a picture: silence counts for the modifiers' sake.
				r.sendNow(mouse("move", "", 20), mouse("down", "left", 20, "ctrl", "shift"), `{"kind":"key","key":"left","action":"down"}`)
				program.sees("the drag", "move to 20,10", "down Ctrl", "down Shift", "press 1 at 20,10", "down 0xff51", "up 0xff51")
				if err := c.end(r); err != nil {
					t.Fatal(err)
				}
				program.sees("the end", "release 1 at 20,10", "up Shift", "up Ctrl")
				if held := program.heldKeys(); len(held) != 0 {
					t.Errorf("still held: %v", held)
				}
			})
		}
	}
}

// What the browser viewer sends to a computer: moves with no button held, each
// button, the wheel up to ten notches both ways, and its picture's size with
// every event.
func TestX11BrowserViewersMouse(t *testing.T) {
	for _, attended := range []bool{false, true} {
		t.Run(map[bool]string{false: "headless", true: "attended"}[attended], func(t *testing.T) {
			program := newXClient(t, startXvfb(t, 1280, 800))
			program.every = true
			r := controlledOnX(t, attended)
			at := func(action, button string, x int, more string) string {
				if button != "" {
					more += fmt.Sprintf(`,"button":%q`, button)
				}
				return fmt.Sprintf(`{"kind":"pointer","action":%q,"x":%d,"y":10,"fw":1280,"fh":800%s}`, action, x, more)
			}
			r.sendNow(at("move", "", 30, ""), at("move", "", 40, ""))
			program.sees("moves with no button", "move to 30,10", "move to 40,10")
			for button, code := range map[string]int{"left": 1, "middle": 2, "right": 3} {
				held := map[int]string{1: " held"}[code]
				r.sendNow(at("down", button, 40, ""), at("move", button, 50, ""), at("up", button, 40, ""))
				program.sees(button, fmt.Sprintf("press %d at 40,10", code), "move"+held+" to 50,10", "move"+held+" to 40,10", fmt.Sprintf("release %d at 40,10", code))
			}
			for _, turn := range []struct{ dx, dy, code, times int }{{0, -10, 4, 10}, {0, 10, 5, 10}, {-10, 0, 6, 10}, {10, 0, 7, 10}, {0, 1, 5, 1}} {
				r.sendNow(at("scroll", "", 40, fmt.Sprintf(`,"dx":%d,"dy":%d`, turn.dx, turn.dy)))
				var want []string
				for range turn.times {
					want = append(want, fmt.Sprintf("press %d at 40,10", turn.code), fmt.Sprintf("release %d at 40,10", turn.code))
				}
				program.sees(fmt.Sprint("the wheel by ", turn.dx, turn.dy), want...)
			}
			r.sendNow(at("down", "left", 40, `,"mods":["shift"]`), at("up", "left", 40, ""))
			program.sees("a press with Shift", "down Shift", "press 1 at 40,10", "release 1 at 40,10", "up Shift")
		})
	}
}

// Where a text cannot be pasted, it is typed.
func TestX11TextThatIsNotPastedIsTyped(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	inj, err := newX11Injector()
	if err != nil {
		t.Fatal(err)
	}
	x := inj.(*x11Host)
	defer x.Close()
	x.textMode = "clipboard"
	path := os.Getenv("PATH")
	text := func(string) error { return x.InjectAuthorized(inputEvent(t, `{"kind":"key","text":"ab"}`), nil) }
	t.Setenv("PATH", fakeTool(t, "xclip", "exit 1")+":"+path)
	does(t, program, text, "no clipboard", stream(""), "key a", "key b")
	t.Setenv("PATH", fakeTool(t, "xclip", "exec cat >/dev/null")+":"+path)
	program.holds(xproto.KeyPress, 55)
	does(t, program, text, "someone holds the V", stream(""), "key a", "key b")
	program.holds(xproto.KeyRelease, 55)
}
