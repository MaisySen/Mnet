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
	return mustController(t, 1920, 1080, screen{w: 1920, h: 1080, vw: 1920, vh: 1080}, r), r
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
	alt := action{vk: 0xa4}
	for _, name := range session.ShortcutKeys() {
		want := action{vk: uint16(name[0])}
		if name == "space" {
			want.vk = 0x20
		} else if name >= "a" {
			want.vk -= 'a' - 'A'
		}
		r.reset()
		mustInject(t, c, session.InputEvent{Kind: "key", Key: name, Mods: session.ModAlt})
		if got := r.all(); !reflect.DeepEqual(got, []action{alt, want, up(want), up(alt)}) {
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
