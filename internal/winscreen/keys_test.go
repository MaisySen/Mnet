package winscreen

import (
	"errors"
	"reflect"
	"testing"

	"fintex.au/mnet/internal/session"
)

func keyController(t *testing.T) (*controller, *recorder) {
	t.Helper()
	r := &recorder{}
	c := mustController(t, 1920, 1080, screen{w: 1920, h: 1080, vw: 1920, vh: 1080}, r)
	c.sign = func(sign rune) (uint16, bool, error) {
		if k, ok := usSigns[sign]; ok {
			return k.vk, k.shift, nil
		}
		return 0, false, errNoSign(sign)
	}
	return c, r
}

// usSigns are the keys of the US layout (winuser.h). Of all the signs only
// the plus needs Shift there.
var usSigns = map[rune]struct {
	vk    uint16
	shift bool
}{
	'+': {0xbb, true}, '=': {0xbb, false}, '-': {0xbd, false}, ',': {0xbc, false}, '.': {0xbe, false}, '/': {0xbf, false},
	'\\': {0xdc, false}, ';': {0xba, false}, '\'': {0xde, false}, '[': {0xdb, false}, ']': {0xdd, false}, '`': {0xc0, false},
}

// The virtual key of each name (winuser.h), and which of them a keyboard
// sends with the E0 prefix. Without that mark Windows takes an arrow for the
// number pad's, which types a digit while Num Lock is on.
func TestEveryKeyHasItsVirtualKey(t *testing.T) {
	named := map[string]action{
		"enter": {vk: 0x0d}, "backspace": {vk: 0x08}, "tab": {vk: 0x09}, "escape": {vk: 0x1b},
		"insert": {vk: 0x2d, flags: 1}, "delete": {vk: 0x2e, flags: 1}, "home": {vk: 0x24, flags: 1}, "end": {vk: 0x23, flags: 1},
		"pageup": {vk: 0x21, flags: 1}, "pagedown": {vk: 0x22, flags: 1},
		"up": {vk: 0x26, flags: 1}, "down": {vk: 0x28, flags: 1}, "left": {vk: 0x25, flags: 1}, "right": {vk: 0x27, flags: 1},
		"f1": {vk: 0x70}, "f2": {vk: 0x71}, "f3": {vk: 0x72}, "f4": {vk: 0x73}, "f5": {vk: 0x74}, "f6": {vk: 0x75},
		"f7": {vk: 0x76}, "f8": {vk: 0x77}, "f9": {vk: 0x78}, "f10": {vk: 0x79}, "f11": {vk: 0x7a}, "f12": {vk: 0x7b},
		"printscreen": {vk: 0x2c, flags: 1}, "meta": {vk: 0x5b, flags: 1},
	}
	up := func(a action) action { a.flags |= keyUp; return a }
	c, r := keyController(t)
	for _, name := range session.NamedKeys() {
		want, ok := named[name]
		if !ok {
			t.Errorf("%s has no virtual key here", name)
			continue
		}
		r.reset()
		mustInject(t, c, session.InputEvent{Kind: "key", Key: name})
		if got := r.all(); !reflect.DeepEqual(got, []action{want, up(want)}) {
			t.Errorf("%s sent %+v", name, got)
		}
	}
	alt, shift := action{vk: 0xa4}, action{vk: 0xa0}
	for _, name := range session.ShortcutKeys() {
		want := action{vk: uint16(name[0])}
		if sign := session.KeySign(name); sign != 0 {
			want.vk = usSigns[sign].vk
		} else if name == "space" {
			want.vk = 0x20
		} else if name >= "a" {
			want.vk -= 'a' - 'A'
		}
		r.reset()
		mustInject(t, c, session.InputEvent{Kind: "key", Key: name, Mods: session.ModAlt})
		all := []action{alt, want, up(want), up(alt)}
		if name == "plus" {
			all = []action{alt, shift, want, up(want), up(shift), up(alt)}
		}
		if got := r.all(); !reflect.DeepEqual(got, all) {
			t.Errorf("Alt+%s sent %+v", name, got)
		}
	}
}

func TestShortcutsGoWhole(t *testing.T) {
	ctrl, alt, shift, win := action{vk: 0xa2}, action{vk: 0xa4}, action{vk: 0xa0}, action{vk: 0x5b, flags: 1}
	up := func(a action) action { a.flags |= keyUp; return a }
	s, tab, left := action{vk: 'S'}, action{vk: 0x09}, action{vk: 0x25, flags: 1}
	c, r := keyController(t)
	for _, k := range []struct {
		ev   session.InputEvent
		want []action
	}{
		{session.InputEvent{Kind: "key", Key: "s", Mods: session.ModCtrl}, []action{ctrl, s, up(s), up(ctrl)}},
		{session.InputEvent{Kind: "key", Key: "tab", Mods: session.ModAlt}, []action{alt, tab, up(tab), up(alt)}},
		{session.InputEvent{Kind: "key", Key: "left", Mods: session.ModShift}, []action{shift, left, up(left), up(shift)}},
		{session.InputEvent{Kind: "key", Key: "s", Mods: session.ModCtrl | session.ModAlt | session.ModShift | session.ModMeta},
			[]action{ctrl, alt, shift, win, s, up(s), up(win), up(shift), up(alt), up(ctrl)}},
	} {
		r.reset()
		mustInject(t, c, k.ev)
		if got := r.all(); !reflect.DeepEqual(got, k.want) || len(r.batches) != 1 {
			t.Errorf("%+v sent %+v in %d calls\nwant %+v", k.ev, got, len(r.batches), k.want)
		}
	}
	if len(c.held.keys) != 0 {
		t.Errorf("still held: %+v", c.held.keys)
	}
}

// Shift is there once, whether the layout or the person asks for it. A sign
// that this computer's layout has not is refused with nothing pressed, and so
// is every sign when nobody can tell where it is.
func TestSignsFollowTheLayout(t *testing.T) {
	ctrl, shift, plus := action{vk: 0xa2}, action{vk: 0xa0}, action{vk: 0xbb}
	up := func(a action) action { a.flags |= keyUp; return a }
	c, r := keyController(t)
	for _, k := range []struct {
		key  string
		mods session.KeyMods
		want []action
	}{
		{"plus", session.ModCtrl | session.ModShift, []action{ctrl, shift, plus, up(plus), up(shift), up(ctrl)}},
		{"plus", session.ModCtrl, []action{ctrl, shift, plus, up(plus), up(shift), up(ctrl)}},
		{"equals", session.ModCtrl, []action{ctrl, plus, up(plus), up(ctrl)}},
		{"equals", session.ModCtrl | session.ModShift, []action{ctrl, shift, plus, up(plus), up(shift), up(ctrl)}},
	} {
		r.reset()
		mustInject(t, c, session.InputEvent{Kind: "key", Key: k.key, Mods: k.mods})
		if got := r.all(); !reflect.DeepEqual(got, k.want) {
			t.Errorf("%v+%s sent %+v\nwant %+v", k.mods, k.key, got, k.want)
		}
	}
	r.reset()
	c.sign = func(sign rune) (uint16, bool, error) { return 0, false, errNoSign(sign) }
	for range 2 {
		if err := c.inject(session.InputEvent{Kind: "key", Key: "slash", Mods: session.ModCtrl}); !errors.Is(err, session.ErrInputRefused) || len(r.all()) != 0 {
			t.Errorf("%v, sent %+v", err, r.all())
		}
		c.sign = nil
	}
}

// The modifiers of a drag are no keys that the viewer holds, and take no room
// from those.
func TestModifiersOfADragAreNotCounted(t *testing.T) {
	c, _ := keyController(t)
	mustInject(t, c, mouseAt("down", "left", session.ModCtrl|session.ModAlt|session.ModShift))
	for n := range maxHeldKeys {
		mustInject(t, c, session.InputEvent{Kind: "key", Text: string(rune(0x100 + n)), Action: "down"})
	}
	if err := c.inject(session.InputEvent{Kind: "key", Text: "x", Action: "down"}); err == nil {
		t.Errorf("more than %d keys held", maxHeldKeys)
	}
}

func mouseAt(action, button string, mods session.KeyMods) session.InputEvent {
	return session.InputEvent{Kind: "pointer", Action: action, Button: button, X: 960, Y: 540, Mods: mods}
}

// The modifiers are down before the button and up after it, for a drag as well
// as for a click and a turn of the wheel.
func TestModifiersAroundTheMouse(t *testing.T) {
	ctrl, shift, alt := action{vk: 0xa2}, action{vk: 0xa0}, action{vk: 0xa4}
	up := func(a action) action { a.flags |= keyUp; return a }
	at := func(flags uint32) action {
		return action{mouse: true, x: normalize(960, 0, 1920), y: normalize(540, 0, 1080), flags: mouseMove | mouseAbsolute | mouseVirtualDesk | flags}
	}
	held := func(a action, mods session.KeyMods) action { a.mods = mods; return a }
	lift := func(flags uint32) action { return action{mouse: true, flags: flags} }
	wheel := action{mouse: true, flags: mouseWheel, data: -120}
	const c1, s1, a1 = session.ModCtrl, session.ModShift, session.ModAlt
	key := func(name string, mods session.KeyMods) session.InputEvent {
		return session.InputEvent{Kind: "key", Key: name, Mods: mods}
	}
	end := session.InputEvent{Kind: "release all"}
	for _, k := range []struct {
		name string
		evs  []session.InputEvent
		want []action
	}{
		{"click", []session.InputEvent{mouseAt("click", "left", c1|s1)},
			[]action{ctrl, shift, at(mouseLeftDown), lift(mouseLeftUp), up(shift), up(ctrl)}},
		{"wheel", []session.InputEvent{{Kind: "pointer", Action: "scroll", DY: 1, Mods: c1}}, []action{ctrl, wheel, up(ctrl)}},
		{"a wheel that does not turn", []session.InputEvent{{Kind: "pointer", Action: "scroll", Mods: c1}}, nil},
		{"drag", []session.InputEvent{mouseAt("down", "left", s1|c1), mouseAt("move", "", 0), mouseAt("up", "left", 0), mouseAt("click", "left", 0)},
			[]action{ctrl, shift, held(at(mouseLeftDown), c1|s1), at(0), at(mouseLeftUp), up(shift), up(ctrl), at(mouseLeftDown), lift(mouseLeftUp)}},
		// Let go by anything else: the button first, or a copy becomes a move.
		{"drag that ends", []session.InputEvent{key("s", c1), mouseAt("down", "right", c1|a1), end, end},
			[]action{ctrl, {vk: 'S'}, up(action{vk: 'S'}), up(ctrl), ctrl, alt, held(at(mouseRightDown), c1|a1), lift(mouseRightUp), up(alt), up(ctrl)}},
		{"keys during a drag", []session.InputEvent{mouseAt("down", "left", c1), key("s", c1|s1), {Kind: "pointer", Action: "scroll", DY: 1, Mods: c1}, {Kind: "key", Key: "left", Action: "down"}, end},
			[]action{ctrl, held(at(mouseLeftDown), c1), shift, {vk: 'S'}, up(action{vk: 'S'}), up(shift), wheel,
				{vk: 0x25, flags: keyExtended}, {vk: 0x25, flags: keyExtended | keyUp}, lift(mouseLeftUp), up(ctrl)}},
		{"two buttons with one modifier", []session.InputEvent{mouseAt("down", "left", c1), mouseAt("down", "right", c1|s1), mouseAt("up", "left", 0), mouseAt("up", "right", 0)},
			[]action{ctrl, held(at(mouseLeftDown), c1), shift, held(at(mouseRightDown), c1|s1), at(mouseLeftUp), at(mouseRightUp), up(shift), up(ctrl)}},
		{"a click of the button that is down", []session.InputEvent{mouseAt("down", "left", c1), mouseAt("click", "left", c1), end},
			[]action{ctrl, held(at(mouseLeftDown), c1), at(mouseLeftDown), lift(mouseLeftUp), up(ctrl)}},
		{"a press of the button that is down, with another modifier", []session.InputEvent{mouseAt("down", "left", c1), mouseAt("down", "left", s1), end},
			[]action{ctrl, held(at(mouseLeftDown), c1), shift, held(at(mouseLeftDown), s1), lift(mouseLeftUp), up(shift), up(ctrl)}},
	} {
		c, r := keyController(t)
		for _, ev := range k.evs {
			if ev == end {
				if err := c.releaseAll(); err != nil {
					t.Fatal(err)
				}
				continue
			}
			mustInject(t, c, ev)
		}
		if got := r.all(); len(got) != len(k.want) || len(got) > 0 && !reflect.DeepEqual(got, k.want) {
			t.Errorf("%s sent\n     %+v\nwant %+v", k.name, got, k.want)
		}
		if len(c.held.keys) != 0 || c.held.with != [len(buttons)]session.KeyMods{} {
			t.Errorf("%s: still held %+v", k.name, c.held)
		}
	}
	c, r := keyController(t)
	for _, ev := range []session.InputEvent{mouseAt("move", "", c1), mouseAt("up", "left", c1), mouseAt("click", "left", session.ModMeta)} {
		if err := c.inject(ev); !errors.Is(err, session.ErrInputRefused) || len(r.all()) != 0 {
			t.Errorf("%+v: %v, sent %+v", ev, err, r.all())
		}
	}
}

// What Windows took of a click or a press is let go at once, the button before
// its modifiers.
func TestMouseWithModifiersTakenInPartIsLetGo(t *testing.T) {
	for _, k := range []struct {
		ev   session.InputEvent
		want [][]uint32 // what is let go after so many were taken: virtual keys, and 1 for the button
	}{
		{mouseAt("click", "left", session.ModCtrl|session.ModShift), [][]uint32{nil, {0xa2}, {0xa0, 0xa2}, {1, 0xa0, 0xa2}, {0xa0, 0xa2}, {0xa2}}},
		{mouseAt("down", "left", session.ModCtrl), [][]uint32{nil, {0xa2}}},
		{session.InputEvent{Kind: "pointer", Action: "scroll", DY: 1, Mods: session.ModCtrl}, [][]uint32{nil, {0xa2}, {0xa2}}},
	} {
		for taken, want := range k.want {
			calls := 0
			var undone []uint32
			c, err := newController(1920, 1080, fixedScreen(screen{w: 1920, h: 1080, vw: 1920, vh: 1080}), func(as []action) (int, error) {
				if calls++; calls == 1 {
					return taken, nil
				}
				for _, a := range as {
					switch {
					case a.mouse && a.flags == mouseLeftUp:
						undone = append(undone, 1)
					case a.mouse, a.flags&keyUp == 0:
						t.Errorf("pressed to undo: %+v", a)
					default:
						undone = append(undone, uint32(a.vk))
					}
				}
				return len(as), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := c.inject(k.ev); err == nil {
				t.Errorf("%s: %d taken, and no error", k.ev.Action, taken)
			}
			if !reflect.DeepEqual(undone, want) || len(c.held.keys) != 0 || c.held.buttons != [len(buttons)]bool{} {
				t.Errorf("%s: %d taken, let go of %#x, want %#x; held %+v", k.ev.Action, taken, undone, want, c.held)
			}
		}
	}
}

// Windows may take any number of a shortcut's entries, when the secure
// desktop comes to the front for one. What it took is let go at once.
func TestShortcutTakenInPartIsLetGo(t *testing.T) {
	ev := session.InputEvent{Kind: "key", Key: "s", Mods: session.ModCtrl | session.ModShift}
	for taken := range 6 {
		down, calls := map[uint16]bool{}, 0
		c, err := newController(1920, 1080, fixedScreen(screen{w: 1920, h: 1080, vw: 1920, vh: 1080}), func(as []action) (int, error) {
			if calls++; calls == 1 {
				as = as[:taken]
			}
			for _, a := range as {
				if calls > 1 && !down[a.vk] {
					t.Errorf("%d of 6 taken: %#x is let go, which the person here may hold", taken, a.vk)
				}
				down[a.vk] = a.flags&keyUp == 0
			}
			return len(as), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.inject(ev); err == nil {
			t.Errorf("%d of 6 taken, and no error", taken)
		}
		for vk, is := range down {
			if is {
				t.Errorf("%d of 6 taken: %#x stayed down", taken, vk)
			}
		}
	}

	// When Windows refuses that as well, it stays owed for ReleaseAll.
	refuse := true
	var sent []action
	c, err := newController(1920, 1080, fixedScreen(screen{w: 1920, h: 1080, vw: 1920, vh: 1080}), func(as []action) (int, error) {
		if refuse {
			if len(as) == 6 {
				return 2, nil
			}
			return 0, errSecureFake
		}
		sent = append(sent, as...)
		return len(as), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.inject(ev) == nil || len(c.held.keys) != 2 {
		t.Fatalf("held %+v", c.held.keys)
	}
	refuse = false
	if err := c.releaseAll(); err != nil || len(sent) != 2 || len(c.held.keys) != 0 {
		t.Errorf("%v, sent %+v, held %+v", err, sent, c.held.keys)
	}
}

var errSecureFake = errors.New("the secure desktop is in front")

// Windows keeps these two from programs. Half of them must not be pressed.
func TestWhatWindowsKeepsIsRefusedWhole(t *testing.T) {
	c, r := keyController(t)
	all := session.ModCtrl | session.ModAlt
	for _, ev := range []session.InputEvent{
		{Kind: "key", Key: "delete", Mods: all},
		{Kind: "key", Key: "delete", Mods: all | session.ModShift},
		{Kind: "key", Key: "l", Mods: session.ModMeta},
		{Kind: "key", Key: "s"}, {Kind: "key", Key: "hyper"}, {Kind: "key", Key: "tab", Action: "down", Mods: session.ModAlt},
		{Kind: "key", Text: "a", Mods: session.ModCtrl},
	} {
		if err := c.inject(ev); !errors.Is(err, session.ErrInputRefused) || len(r.all()) != 0 {
			t.Errorf("%+v: %v, sent %+v", ev, err, r.all())
		}
	}
	for _, ev := range []session.InputEvent{
		{Kind: "key", Key: "delete", Mods: session.ModCtrl}, {Kind: "key", Key: "delete", Mods: session.ModAlt},
		{Kind: "key", Key: "l", Mods: session.ModCtrl}, {Kind: "key", Key: "l", Mods: session.ModMeta | session.ModCtrl}, // live captions
		{Kind: "key", Key: "escape", Mods: all},
	} {
		mustInject(t, c, ev)
	}
}

// The viewer says when a key repeats, as a keyboard does: with another press.
func TestHeldKeyRepeatsAndIsLetGo(t *testing.T) {
	left := action{vk: 0x25, flags: keyExtended}
	leftUp := action{vk: 0x25, flags: keyExtended | keyUp}
	c, r := keyController(t)
	ev := session.InputEvent{Kind: "key", Key: "left", Action: "down"}
	mustInject(t, c, ev)
	mustInject(t, c, ev)
	ev.Action = "up"
	mustInject(t, c, ev)
	mustInject(t, c, ev)
	if got := r.all(); !reflect.DeepEqual(got, []action{left, left, leftUp}) {
		t.Errorf("sent %+v", got)
	}
	r.reset()
	ev.Action = "down"
	mustInject(t, c, ev)
	r.reset()
	if err := c.releaseAll(); err != nil || !reflect.DeepEqual(r.all(), []action{leftUp}) {
		t.Errorf("%v, let go with %+v", err, r.all())
	}
	// A repeat counts once towards the most.
	for i := range maxHeldKeys - 1 {
		mustInject(t, c, session.InputEvent{Kind: "key", Action: "down", Text: string(rune(0x4e00 + i))})
	}
	for range 3 {
		mustInject(t, c, ev)
	}
	if err := c.inject(session.InputEvent{Kind: "key", Action: "down", Key: "right"}); err == nil {
		t.Error("one key more than the bound was held")
	}
}
