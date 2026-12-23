//go:build linux

package main

import (
	"bufio"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

// twoKeyboards is a screen with a keyboard that a person types on, next to the
// one of XTEST that the injectors press. All other tests press the person's
// keys through XTEST too, and then the X server never changes from one
// keyboard to the other, as it does on every real desktop.
//
// It is a Xephyr, which has the keyboard of the screen that it is a window on:
// here an Xvfb, whose keys the test presses.
type twoKeyboards struct {
	t       *testing.T
	outer   *xgb.Conn
	program *xClient
}

const personsKeyboardName = "Xephyr virtual keyboard"

func newTwoKeyboards(t *testing.T) *twoKeyboards {
	t.Helper()
	path, err := exec.LookPath("Xephyr")
	if err != nil {
		t.Skip("needs Xephyr on the PATH, for a second keyboard")
	}
	outer := startXvfb(t, 800, 600)
	if err := xtest.Init(outer); err != nil {
		t.Fatal(err)
	}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	cmd := exec.Command(path, fmt.Sprintf(":%d", 1000+rand.IntN(50000)), "-displayfd", "3", "-screen", "640x480", "-nolisten", "tcp", "-noreset")
	cmd.ExtraFiles = []*os.File{write}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	write.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	})
	_ = read.SetReadDeadline(time.Now().Add(45 * time.Second))
	number, err := bufio.NewReader(read).ReadString('\n')
	if err != nil {
		t.Fatalf("Xephyr did not start: %v", err)
	}
	t.Setenv("DISPLAY", ":"+strings.TrimSpace(number))
	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	k := &twoKeyboards{t: t, outer: outer, program: newXClient(t, c)}
	k.program.every = true
	k.outerInput(xproto.MotionNotify, 0, 100, 100) // what is typed goes to the window under the mouse
	eventually(t, "the mouse on the inner screen", func() bool { x, y, _ := rootPointer(t, c); return x == 100 && y == 100 })
	k.program.read()
	k.program.lines = nil
	return k
}

func (k *twoKeyboards) outerInput(what, code byte, x, y int16) {
	k.t.Helper()
	if err := xtest.FakeInputChecked(k.outer, what, code, 0, xproto.Setup(k.outer).DefaultScreen(k.outer).Root, x, y, 0).Check(); err != nil {
		k.t.Fatal(err)
	}
}

// person presses keys, or lets go of them, on the person's own keyboard, and
// waits until the program has them.
func (k *twoKeyboards) person(what byte, codes ...byte) {
	k.t.Helper()
	k.program.read()
	k.program.lines = nil
	for _, code := range codes {
		k.outerInput(what, code, 0, 0)
	}
	eventually(k.t, "the person's keys", func() bool { k.program.read(); return len(k.program.lines) >= len(codes) })
	k.program.lines = nil
}

func (k *twoKeyboards) types(code byte) {
	k.t.Helper()
	k.person(xproto.KeyPress, code)
	k.person(xproto.KeyRelease, code)
}

// layout sets the layout of one keyboard, or of both without a name.
func (k *twoKeyboards) layout(device string, args ...string) {
	k.t.Helper()
	path, err := exec.LookPath("setxkbmap")
	if err != nil {
		k.t.Skip("needs setxkbmap on the PATH")
	}
	if device != "" {
		_, id, err := xInputKeyboard(k.program.c, device)
		if err != nil || id == 0 {
			k.t.Fatalf("no keyboard %q: %v", device, err)
		}
		args = append([]string{"-device", fmt.Sprint(id)}, args...)
	}
	if out, err := exec.Command(path, args...).CombinedOutput(); err != nil {
		k.t.Fatalf("setxkbmap %q: %v: %s", args, err, out)
	}
}

// aside takes a keyboard out of use in one of two ways: switched off, as with
// xinput disable, or floating, which is on and tells only who asks for it.
// back brings it back. It is nil for a floating one, since the Xephyr of
// Ubuntu 22.04 crashes when that is attached again.
func (k *twoKeyboards) aside(device, how string) (back func()) {
	k.t.Helper()
	major, id, err := xInputKeyboard(k.program.c, device)
	if err != nil || id == 0 {
		k.t.Fatalf("no keyboard %q: %v", device, err)
	}
	send := func(minor byte, data ...byte) {
		k.t.Helper()
		if err := xInputSend(k.program.c, false, major, minor, data...).Check(); err != nil {
			k.t.Fatal(err)
		}
	}
	if how == "floating" {
		send(43, 1, 0, 0, 0, 4, 0, 2, 0, id, 0, 0, 0) // XIChangeHierarchy, DetachSlave
		return nil
	}
	atom, err := xproto.InternAtom(k.program.c, true, 14, "Device Enabled").Reply()
	if err != nil {
		k.t.Fatal(err)
	}
	enable := func(on byte) {
		k.t.Helper()
		data := make([]byte, 20)
		xgb.Put32(data, uint32(atom.Atom))
		xgb.Put32(data[4:], xproto.AtomInteger)
		data[8], data[9], data[12], data[16] = id, 8, 1, on
		send(37, data...) // ChangeDeviceProperty
	}
	enable(0)
	return func() { enable(1) }
}

// symbols are those of each key that has any, on one keyboard.
func (k *twoKeyboards) symbols(device string) map[byte]string {
	k.t.Helper()
	major, id, err := xInputKeyboard(k.program.c, device)
	if err != nil {
		k.t.Fatal(err)
	}
	m, err := (&x11Host{conn: k.program.c, xInput: major, xtest: id, xtestAsked: true}).keymap()
	if err != nil {
		k.t.Fatal(err)
	}
	out := map[byte]string{}
	per := int(m.KeysymsPerKeycode)
	for at := 0; at < len(m.Keysyms); at += per {
		syms := m.Keysyms[at : at+per]
		if n := slices.IndexFunc(syms, func(s xproto.Keysym) bool { return s != 0 }); n >= 0 {
			out[byte(at/per)+byte(xproto.Setup(k.program.c).MinKeycode)] = fmt.Sprintf("%x", syms[:min(per, 4)])
		}
	}
	return out
}

// hearsOfMaps counts what the server says of a changed keyboard map.
func hearsOfMaps(t *testing.T) func() int {
	t.Helper()
	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return func() (n int) {
		if _, err := xproto.GetInputFocus(c).Reply(); err != nil {
			t.Fatal(err)
		}
		for {
			ev, err := c.PollForEvent()
			if err != nil {
				t.Fatal(err)
			}
			if ev == nil {
				return n
			}
			if _, ok := ev.(xproto.MappingNotifyEvent); ok {
				n++
			}
		}
	}
}

var stopChord = []byte{37, 64, 50, 96} // Ctrl, Alt, Shift and F12

// The X server tells every program of a new keyboard map each time that input
// changes from one keyboard to another, with the same layout on both too. That
// is no reason to end a session: the stop shortcut still works.
func TestX11SafetyOutlivesASwitchOfKeyboards(t *testing.T) {
	for _, c := range []struct{ name, person, xtest string }{{"one layout", "us", "us"}, {"two layouts", "fr", "de"}} {
		t.Run(c.name, func(t *testing.T) {
			k := newTwoKeyboards(t)
			k.layout("", "-layout", "us")
			k.layout(personsKeyboardName, "-layout", c.person)
			k.layout(xtestKeyboardName, "-layout", c.xtest)
			safety, err := newAttendedSafety()
			if err != nil {
				t.Fatal(err)
			}
			defer safety.Close()
			viewer, told := attendedChild(t), hearsOfMaps(t)
			for range 3 {
				k.types(57)
				if err := viewer.InjectAuthorized(inputEvent(t, `{"kind":"key","key":"c","mods":["ctrl"]}`), func() bool { return true }); err != nil {
					t.Fatal(err)
				}
				k.program.sees("the viewer's shortcut", "down Ctrl", "down c", "up c", "up Ctrl")
			}
			if n := told(); n < 6 {
				t.Fatalf("the server told of %d maps, so this shows nothing", n)
			}
			select {
			case <-safety.Stopped():
				t.Fatal("ended by a switch of keyboards")
			case <-time.After(200 * time.Millisecond):
			}
			for _, key := range stopChord {
				k.outerInput(xproto.KeyPress, key, 0, 0)
			}
			waitSafetyStop(t, safety)
			for _, key := range stopChord {
				k.outerInput(xproto.KeyRelease, key, 0, 0)
			}
		})
	}
}

// The keys of both keyboards come close together, and each has a map of its
// own that is good for the shortcut. No look at them may take the modifiers of
// one and the symbols of the other.
func TestX11SafetyLooksAtOneKeyboardAtATime(t *testing.T) {
	for _, option := range []string{"altwin:swap_alt_win", "altwin:ctrl_alt_win"} {
		t.Run(option, func(t *testing.T) {
			k := newTwoKeyboards(t)
			k.layout("", "-layout", "us")
			k.layout(personsKeyboardName, "-layout", "us", "-option", option)
			safety, err := newAttendedSafety()
			if err != nil {
				t.Fatal(err)
			}
			defer safety.Close()
			told := hearsOfMaps(t)
			viewer, root := k.program.c, xproto.Setup(k.program.c).DefaultScreen(k.program.c).Root
			for n := range 100 {
				for _, what := range []byte{xproto.KeyPress, xproto.KeyRelease} {
					xtest.FakeInput(k.outer, what, 57, 0, 0, 0, 0, 0)
					k.outer.Sync()
					xtest.FakeInput(viewer, what, 38, 0, root, 0, 0, 0)
					viewer.Sync()
				}
				select {
				case <-safety.Stopped():
					t.Fatalf("ended by switch %d of keyboards", n)
				default:
				}
			}
			if n := told(); n < 100 {
				t.Fatalf("the server told of %d maps, so this shows little", n)
			}
			select {
			case <-safety.Stopped():
				t.Fatal("ended by a switch of keyboards")
			case <-time.After(time.Second):
			}
		})
	}
}

// Every keyboard counts, since any can be the one that a person reaches for.
func TestX11SafetyNeedsItsShortcutOnEveryKeyboard(t *testing.T) {
	for _, device := range []string{personsKeyboardName, xtestKeyboardName} {
		t.Run(device, func(t *testing.T) {
			k := newTwoKeyboards(t)
			k.layout("", "-layout", "us")
			safety, err := newAttendedSafety()
			if err != nil {
				t.Fatal(err)
			}
			defer safety.Close()
			k.layout(device, "-layout", "us", "-option", "lv3:alt_switch")
			k.types(57)
			k.program.holds(xproto.KeyPress, 57)
			k.program.holds(xproto.KeyRelease, 57)
			waitSafetyStop(t, safety)
			safety.Close() // or it still has the desktop
			other, err := newAttendedSafety()
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			if name := other.Shortcut(); name != "Ctrl+Win+Delete" {
				t.Errorf("%s beside a keyboard without an Alt", name)
			}
		})
	}
}

// A keyboard that is switched off or floating keeps the map it had, for ever.
// It can stop nothing, and must not keep anyone from hosting. When it comes
// back with a map that has no shortcut, the session ends as it is used.
func TestX11SafetySkipsAKeyboardOutOfUse(t *testing.T) {
	for _, how := range []string{"off", "floating"} {
		t.Run(how, func(t *testing.T) {
			k := newTwoKeyboards(t)
			k.layout("", "-layout", "us")
			none := []string{"-layout", "us,ru", "-option", "grp:ctrl_shift_toggle", "-option", "lv3:alt_switch"}
			k.layout(personsKeyboardName, none...)
			if safety, err := newAttendedSafety(); err == nil {
				safety.Close()
				t.Fatal("starts beside a keyboard without any shortcut")
			} else if !strings.Contains(err.Error(), `the keyboard "`+personsKeyboardName+`"`) || strings.Contains(err.Error(), xtestKeyboardName) {
				t.Errorf("does not say which keyboard it is: %v", err)
			}
			back := k.aside(personsKeyboardName, how)
			safety, err := newAttendedSafety()
			if err != nil {
				t.Fatal(err)
			}
			defer safety.Close()
			if name := safety.Shortcut(); name != attendedStops[0].name {
				t.Errorf("takes %s", name)
			}
			k.program.holds(xproto.KeyPress, 57)
			k.program.holds(xproto.KeyRelease, 57)
			select {
			case <-safety.Stopped():
				t.Fatal("ended")
			case <-time.After(200 * time.Millisecond):
			}
			if back == nil {
				return
			}
			back()
			k.outerInput(xproto.KeyPress, 57, 0, 0)
			k.outerInput(xproto.KeyRelease, 57, 0, 0)
			waitSafetyStop(t, safety)
		})
	}
}

// What the watcher is there for: a map in which the stop shortcut is somewhere
// else, or nowhere, ends the session. Any other new map does not.
func TestX11SafetyEndsWithItsShortcut(t *testing.T) {
	setKey := func(program *xClient, code byte, sym xproto.Keysym) {
		t.Helper()
		if err := xproto.ChangeKeyboardMappingChecked(program.c, 1, xproto.Keycode(code), 1, []xproto.Keysym{sym}).Check(); err != nil {
			t.Fatal(err)
		}
	}
	setMod := func(program *xClient, slot int, code xproto.Keycode) {
		t.Helper()
		codes := []xproto.Keycode{50, 66, 37, 64, 77, 0, 133, 0}
		codes[slot] = code
		if _, err := xproto.SetModifierMapping(program.c, 1, codes).Reply(); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name   string
		change func(*xClient)
		ends   bool
	}{
		{"the same map again", func(x *xClient) { setKey(x, 38, 'a') }, false},
		{"a letter", func(x *xClient) { setKey(x, 38, 'b') }, false},
		{"another layout", func(x *xClient) { x.layout("de", "", 0) }, false},
		{"modifiers in fewer places", func(x *xClient) { setMod(x, 3, 64) }, false},
		{"F12 is another key", func(x *xClient) { setKey(x, 96, 0xffc8) }, true},
		{"another key before it is F12 too", func(x *xClient) { setKey(x, 60, attendedStops[0].sym) }, true},
		{"no Alt", func(x *xClient) { setMod(x, 3, 0) }, true},
		{"F12 is a modifier", func(x *xClient) { setMod(x, 5, 96) }, true},
		// Alt is only on a keycode that no key has then, and only with Shift.
		{"both Alt keys are AltGr", func(x *xClient) { x.layout("us", "", 0, "lv3:alt_switch") }, true},
		{"Alt+Shift changes the layout", func(x *xClient) { x.layout("us,ru", "", 0, "grp:alt_shift_toggle") }, true},
		{"Alt and Win are swapped", func(x *xClient) { x.layout("us", "", 0, "altwin:swap_alt_win"); stopChord = []byte{37, 133, 50, 96} }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			program := newXClient(t, startXvfb(t, 640, 480))
			safety, err := newAttendedSafety()
			if err != nil {
				t.Fatal(err)
			}
			defer safety.Close()
			defer func(chord []byte) { stopChord = chord }(stopChord)
			told := hearsOfMaps(t)
			program.t = t
			c.change(program)
			if told() == 0 {
				t.Fatal("the server told of no new map")
			}
			if !c.ends {
				select {
				case <-safety.Stopped():
					t.Fatal("ended")
				case <-time.After(200 * time.Millisecond):
				}
				for _, key := range stopChord {
					program.holds(xproto.KeyPress, key)
				}
			}
			waitSafetyStop(t, safety)
		})
	}
}

// Programs read a key by the layout of the keyboard that it comes from, and
// the core requests tell of the one that was used last, here the person's.
func TestX11KeysGoByTheLayoutOfXTEST(t *testing.T) {
	for _, attended := range []bool{false, true} {
		for _, c := range []struct {
			person, xtest string
			slash         []string
		}{
			{"us", "us", []string{"down Ctrl", "down /", "up /", "up Ctrl"}},
			{"fr", "us", []string{"down Ctrl", "down /", "up /", "up Ctrl"}},
			{"us", "de", []string{"down Ctrl", "down Shift", "down 7", "up 7", "up Shift", "up Ctrl"}},
		} {
			t.Run(fmt.Sprintf("%s beside %s, attended %v", c.xtest, c.person, attended), func(t *testing.T) {
				k := newTwoKeyboards(t)
				program := k.program
				// The person's Caps Lock is another Ctrl.
				k.layout("", "-layout", "us")
				k.layout(personsKeyboardName, "-layout", c.person, "-option", "ctrl:nocaps")
				k.layout(xtestKeyboardName, "-layout", c.xtest)
				inject := injectorOn(t, attended)
				first := func() { t.Helper(); k.types(57) } // the person's keyboard is the last one used

				first()
				does(t, program, inject, "a letter", stream(`{"kind":"key","key":"z","mods":["ctrl"]}`), "down Ctrl", "down z", "up z", "up Ctrl")
				first()
				does(t, program, inject, "a sign", stream(`{"kind":"key","key":"slash","mods":["ctrl"]}`), c.slash...)
				first()
				program.every = false
				does(t, program, inject, "a text", stream(`{"kind":"key","text":"zaQ/"}`), "key z", "key a", "key Q", "key /")
				program.every = true
				if !attended {
					first()
					program.every = false
					does(t, program, inject, "a text of no layout", stream(`{"kind":"key","text":"ж"}`), "key ж")
					program.every = true
				}

				// What the person holds is theirs, on whichever keyboard.
				for _, ctrl := range []byte{37, 66} {
					k.person(xproto.KeyPress, ctrl)
					does(t, program, inject, "under the person's Ctrl", stream(`{"kind":"key","key":"c","mods":["ctrl","shift"]}`), "down Shift", "down c", "up c", "up Shift")
					if held := program.heldKeys(); !slices.Equal(held, []byte{ctrl}) {
						t.Errorf("the person holds %d, and %v is down", ctrl, held)
					}
					if attended {
						refuses(t, program, inject, "beside the person's Ctrl", `{"kind":"key","key":"delete"}`)
					}
					k.person(xproto.KeyRelease, ctrl)
				}
				k.person(xproto.KeyPress, 54)
				refuses(t, program, inject, "the key that the person holds", `{"kind":"key","key":"c","mods":["ctrl"]}`)
				k.person(xproto.KeyRelease, 54)

				// And what the viewer holds stays while the person types. Not with a
				// Ctrl: for each key Xephyr gives the inner screen the modifiers
				// that are on outside, and so lets go of the viewer's.
				does(t, program, inject, "a drag", stream(mouse("move", "", 20), mouse("down", "left", 20)), "move to 20,10", "press 1 at 20,10")
				first()
				does(t, program, inject, "its end", stream(mouse("up", "left", 20)), "release 1 at 20,10")
				if held := program.heldKeys(); len(held) != 0 {
					t.Errorf("still down: %v", held)
				}
				if _, _, mask := rootPointer(t, program.c); mask != 0 {
					t.Errorf("still on: %#x", mask)
				}
			})
		}
		// The layout in use is that of the screen, whoever switched to it.
		t.Run(fmt.Sprintf("the person's second layout, attended %v", attended), func(t *testing.T) {
			k := newTwoKeyboards(t)
			k.layout("", "-layout", "us,ru", "-option", "grp:menu_toggle")
			inject := injectorOn(t, attended)
			k.types(135)
			if _, _, mask := rootPointer(t, k.program.c); mask>>13&3 != 1 {
				t.Fatalf("not in the second layout: %#x", mask)
			}
			does(t, k.program, inject, "a letter", stream(`{"kind":"key","key":"c","mods":["ctrl"]}`), "down Ctrl", "down c", "up c", "up Ctrl")
			refuses(t, k.program, inject, "a sign of the first layout", `{"kind":"key","key":"bracketleft","mods":["ctrl"]}`)
		})
	}
}

// A server without the list of devices, or with a broken one, is no reason to
// wait or to crash.
func TestX11KeyboardOfXTESTIsFound(t *testing.T) {
	program := newXClient(t, startXvfb(t, 640, 480))
	major, id, err := xInputKeyboard(program.c, xtestKeyboardName)
	if major == 0 || id == 0 || err != nil {
		t.Fatalf("device %d of extension %d: %v", id, major, err)
	}
	if major, id, err := xInputKeyboard(program.c, "no such keyboard"); major == 0 || id != 0 || err != nil {
		t.Errorf("device %d of extension %d: %v", id, major, err)
	}
	// A keyboard can be unplugged between the list and the question.
	answer := make(chan error, 2)
	go func() {
		_, err := keymapOf(program.c, major, 99)
		answer <- err
		_, err = modmapOf(program.c, major, 99)
		answer <- err
	}()
	for range 2 {
		select {
		case err := <-answer:
			if err == nil {
				t.Error("a map of a keyboard that is not there")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("waits for ever for a keyboard that is not there")
		}
	}
	inj, err := newX11Injector()
	if err != nil {
		t.Fatal(err)
	}
	x := inj.(*x11Host)
	defer x.Close()
	theirs, err := x.keymap()
	if err != nil {
		t.Fatal(err)
	}
	mods, err := x.modmap()
	if err != nil {
		t.Fatal(err)
	}
	x.xtest = 0 // as on a server that does not tell
	core, err := x.keymap()
	if err != nil || core.KeysymsPerKeycode != theirs.KeysymsPerKeycode || !slices.Equal(core.Keysyms, theirs.Keysyms) {
		t.Errorf("another map with one layout: %v", err)
	}
	coreMods, err := x.modmap()
	if err != nil || coreMods.KeycodesPerModifier != mods.KeycodesPerModifier || !slices.Equal(coreMods.Keycodes, mods.Keycodes) {
		t.Errorf("other modifiers with one layout: %v", err)
	}
	does(t, program, func(ev string) error { return x.InjectAuthorized(inputEvent(t, ev), nil) }, "a key", stream(`{"kind":"key","key":"enter"}`), "key Return", "key up Return")
}

// A character that no layout has borrows a key, on every keyboard at once. A
// key that only the person's keyboard has is not free for that, whichever
// keyboard was used last.
func TestX11TextBorrowsNoKeyOfThePerson(t *testing.T) {
	for _, last := range []string{"the person's", "the viewer's"} {
		t.Run(last+" key was the last", func(t *testing.T) {
			k := newTwoKeyboards(t)
			k.layout("", "-layout", "us")
			k.layout(personsKeyboardName, "-model", "jp106", "-layout", "jp")
			before := k.symbols(personsKeyboardName)
			for _, code := range []byte{97, 132} { // the two that a US keyboard does not have
				if before[code] == "" {
					t.Fatalf("a Japanese keyboard without its key %d", code)
				}
			}
			x := newX11HostForTest(t)
			inject := func(ev string) error { return x.InjectAuthorized(inputEvent(t, ev), nil) }
			k.types(57)
			if last == "the viewer's" {
				does(t, k.program, inject, "a key", stream(`{"kind":"key","key":"left"}`), "down 0xff51", "up 0xff51")
			}
			k.program.every = false
			does(t, k.program, inject, "text", stream(`{"kind":"key","text":"жшщюяэбд"}`), "key ж", "key ш", "key щ", "key ю", "key я", "key э", "key б", "key д")
			if err := x.Close(); err != nil {
				t.Error(err)
			}
			if after := k.symbols(personsKeyboardName); !maps.Equal(after, before) {
				t.Errorf("the person's keys were\n%v and are\n%v", before, after)
			}
		})
	}
}

// Someone gives a keyboard another layout while the host has borrowed keys. A
// key that the new layout has is no longer the host's, to type with or to
// empty when it stops.
func TestX11TextGivesUpAKeyThatALayoutTakes(t *testing.T) {
	for _, device := range []string{personsKeyboardName, ""} {
		t.Run("keyboard "+device, func(t *testing.T) {
			k := newTwoKeyboards(t)
			k.layout("", "-layout", "us")
			// Little more is free than a session borrows.
			setup, us := xproto.Setup(k.program.c), k.symbols(xtestKeyboardName)
			left := maxTextKeys
			for code := int(setup.MaxKeycode); code >= int(setup.MinKeycode); code-- {
				if us[byte(code)] != "" || code == 97 || code == 132 { // the new layout takes these two
					continue
				}
				if left--; left >= 0 {
					continue
				}
				if err := xproto.ChangeKeyboardMappingChecked(k.program.c, 1, xproto.Keycode(code), 1, []xproto.Keysym{0xffd5}).Check(); err != nil {
					t.Fatal(err)
				}
			}
			spare := k.symbols(xtestKeyboardName)
			x := newX11HostForTest(t)
			inject := func(ev string) error { return x.InjectAuthorized(inputEvent(t, ev), nil) }
			k.program.every = false
			text, want := "", []string{}
			for r := 'а'; r < 'а'+maxTextKeys; r++ {
				text, want = text+string(r), append(want, "key "+string(r))
			}
			does(t, k.program, inject, "every key that it borrows", stream(`{"kind":"key","text":"`+text+`"}`), want...)
			k.layout(device, "-model", "jp106", "-layout", "jp")
			theirs := k.symbols(personsKeyboardName)
			taken := 0
			for _, key := range x.textKeys {
				if theirs[key.code] != "" {
					taken++
				}
			}
			if taken == 0 {
				t.Fatal("the new layout has none of the borrowed keys, so this shows nothing")
			}
			does(t, k.program, inject, "the text again", stream(`{"kind":"key","text":"`+text+`"}`), want...)
			if len(x.textKeys) != maxTextKeys {
				t.Errorf("borrows %d keys, and %d are free", len(x.textKeys), maxTextKeys)
			}
			if err := x.Close(); err != nil {
				t.Error(err)
			}
			for code, syms := range theirs {
				if after := k.symbols(personsKeyboardName)[code]; after != syms {
					t.Errorf("key %d of the person's was %s and is %s", code, syms, after)
				}
			}
			if device != "" {
				if after := k.symbols(xtestKeyboardName); !maps.Equal(after, spare) {
					t.Errorf("XTEST's keys were\n%v and are\n%v", spare, after)
				}
			}
		})
	}
}

// A program can be slow to read its keys, and reads each by the map that is
// there by then. So what one text typed stays on its keys while the next one
// comes, also beside a keyboard that no new map reaches.
func TestX11TextIsReadAfterTheNextOne(t *testing.T) {
	for _, how := range []string{"", "off", "floating"} {
		t.Run("the person's keyboard "+how, func(t *testing.T) {
			k := newTwoKeyboards(t)
			k.layout("", "-layout", "us")
			if how != "" {
				k.aside(personsKeyboardName, how)
			}
			x := newX11HostForTest(t)
			k.program.every = false
			k.program.read()
			k.program.lines = nil
			for _, text := range []string{"жш", "щю", "жю"} {
				if err := x.InjectAuthorized(inputEvent(t, `{"kind":"key","text":"`+text+`"}`), nil); err != nil {
					t.Fatal(err)
				}
			}
			k.program.sees("three texts at once", "key ж", "key ш", "key щ", "key ю", "key ж", "key ю")
			if len(x.textKeys) != 4 {
				t.Errorf("%d keys for four letters", len(x.textKeys))
			}
		})
	}
}

// A key that a new map takes is given up, but not before programs had their
// time to read what was typed with it.
func TestX11TextLeavesALostKeyUntilItIsRead(t *testing.T) {
	k := newTwoKeyboards(t)
	k.layout("", "-layout", "us")
	x := newX11HostForTest(t)
	inject := func(text string) {
		t.Helper()
		if err := x.InjectAuthorized(inputEvent(t, `{"kind":"key","text":"`+text+`"}`), nil); err != nil {
			t.Fatal(err)
		}
	}
	inject("жш")
	lost := x.textKeys[0]
	major, id, err := xInputKeyboard(k.program.c, personsKeyboardName)
	if err != nil {
		t.Fatal(err)
	}
	if err := xInputSend(k.program.c, false, major, xInputChangeKeyMapping, id, lost.code, 1, 1, 0xd5, 0xff, 0, 0).Check(); err != nil {
		t.Fatal(err)
	}
	inject("щ")
	if since := time.Since(lost.used); since < remapSettle {
		t.Errorf("empties a key %v after it was typed", since)
	}
	if ours := k.symbols(xtestKeyboardName)[lost.code]; ours != "" {
		t.Errorf("the lost key still has %s", ours)
	}
	if theirs := k.symbols(personsKeyboardName)[lost.code]; !strings.Contains(theirs, "ffd5") {
		t.Errorf("the person's key has %q", theirs)
	}
}

func newX11HostForTest(t *testing.T) *x11Host {
	t.Helper()
	host, err := newX11Injector()
	if err != nil {
		t.Fatal(err)
	}
	x := host.(*x11Host)
	x.textMode = "keysym"
	t.Cleanup(func() { x.Close() })
	return x
}

// The modifiers are those of the keyboard that is pressed too.
func TestX11ModifiersAreThoseOfXTEST(t *testing.T) {
	k := newTwoKeyboards(t)
	k.layout("", "-layout", "us")
	x := &x11Host{conn: k.program.c}
	before, err := x.modmap()
	if err != nil {
		t.Fatal(err)
	}
	k.layout(personsKeyboardName, "-layout", "us", "-option", "ctrl:swapcaps")
	k.types(57)
	core, err := xproto.GetModifierMapping(k.program.c).Reply()
	if err != nil || slices.Equal(core.Keycodes, before.Keycodes) {
		t.Fatalf("the person's modifiers are no others, so this shows nothing: %v", err)
	}
	if after, err := x.modmap(); err != nil || !slices.Equal(after.Keycodes, before.Keycodes) {
		t.Errorf("were %v and are %v: %v", before.Keycodes, after.Keycodes, err)
	}
}
