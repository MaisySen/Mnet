package winscreen

import (
	"fmt"
	"slices"

	"fintex.au/mnet/internal/session"
)

const (
	vkSpace    = 0x20
	vkSnapshot = 0x2c
	vkLWin     = 0x5b
)

// namedKeys are the virtual keys of session.NamedKeys. Those a keyboard sends
// with the E0 prefix say so: without it Windows takes them for the number
// pad's, which type digits while Num Lock is on.
var namedKeys = map[string]key{
	"enter": {code: vkReturn}, "backspace": {code: vkBack}, "tab": {code: vkTab}, "escape": {code: 0x1b},
	"insert": {code: 0x2d, extended: true}, "delete": {code: 0x2e, extended: true},
	"home": {code: 0x24, extended: true}, "end": {code: 0x23, extended: true},
	"pageup": {code: 0x21, extended: true}, "pagedown": {code: 0x22, extended: true},
	"up": {code: 0x26, extended: true}, "down": {code: 0x28, extended: true},
	"left": {code: 0x25, extended: true}, "right": {code: 0x27, extended: true},
	"f1": {code: 0x70}, "f2": {code: 0x71}, "f3": {code: 0x72}, "f4": {code: 0x73}, "f5": {code: 0x74}, "f6": {code: 0x75},
	"f7": {code: 0x76}, "f8": {code: 0x77}, "f9": {code: 0x78}, "f10": {code: 0x79}, "f11": {code: 0x7a}, "f12": {code: 0x7b},
	"printscreen": {code: vkSnapshot, extended: true}, "meta": {code: vkLWin, extended: true},
}

// modKeys are the left ones, as most people press them.
var modKeys = map[session.KeyMods]key{
	session.ModCtrl:  {code: 0xa2},
	session.ModAlt:   {code: 0xa4},
	session.ModShift: {code: 0xa0},
	session.ModMeta:  {code: vkLWin, extended: true},
}

// namedKey is the key an event that passed session.CheckKey names. The
// virtual key of a letter or a digit is its capital's character.
func namedKey(name string) (key, error) {
	if k, ok := namedKeys[name]; ok {
		return k, nil
	}
	switch {
	case name == "space":
		return key{code: vkSpace}, nil
	case len(name) == 1 && name[0] >= 'a' && name[0] <= 'z':
		return key{code: uint16(name[0] - 'a' + 'A')}, nil
	case len(name) == 1 && name[0] >= '0' && name[0] <= '9':
		return key{code: uint16(name[0])}, nil
	}
	return key{}, fmt.Errorf("winscreen: unknown key %q", name)
}

// keptByWindows are the shortcuts that Windows takes from a keyboard alone.
// A program that sends them would press the modifiers and nothing else.
func keptByWindows(ev session.InputEvent) error {
	const secure = session.ModCtrl | session.ModAlt
	if ev.Key == "delete" && ev.Mods&secure == secure || ev.Key == "l" && ev.Mods == session.ModMeta {
		return fmt.Errorf("%w: Windows lets no program press %v+%s", session.ErrInputRefused, ev.Mods, ev.Key)
	}
	return nil
}

// signKey finds the key that carries a sign in the keyboard layout of this
// computer, and whether that takes Shift. The error is ErrInputRefused when
// the layout has no such key.
type signKey func(sign rune) (vk uint16, shift bool, err error)

func errNoSign(sign rune) error {
	return fmt.Errorf("%w: this computer's keyboard has no key for %q in a shortcut", session.ErrInputRefused, sign)
}

// modPresses presses mods in their order, or lets go of them in the opposite
// one.
func modPresses(mods session.KeyMods, up bool) []action {
	var out []action
	for _, m := range mods.All() {
		out = append(out, modKeys[m].press(up))
	}
	if up {
		slices.Reverse(out)
	}
	return out
}

// around puts the press and the lift of mods around what they go with. Those
// that a held button keeps down are down already, and stay.
func (h *held) around(mods session.KeyMods, inner ...action) []action {
	mods &^= h.mods()
	return slices.Concat(modPresses(mods, false), inner, modPresses(mods, true))
}

// planShortcut presses the modifiers, then the key, and lets all go again.
func planShortcut(ev session.InputEvent, sign signKey, h *held) ([]action, error) {
	if err := keptByWindows(ev); err != nil {
		return nil, err
	}
	mods := ev.Mods
	var k key
	if s := session.KeySign(ev.Key); s != 0 {
		if sign == nil {
			return nil, errNoSign(s)
		}
		vk, shift, err := sign(s)
		if err != nil {
			return nil, err
		}
		if k.code = vk; shift {
			mods |= session.ModShift
		}
	} else {
		var err error
		if k, err = namedKey(ev.Key); err != nil {
			return nil, err
		}
	}
	return h.around(mods, k.press(false), k.press(true)), nil
}

// undoLocked lets go of the keys, and of the button, of an event with
// modifiers that Windows took in part. What it refuses stays held, for the
// next releaseAll or close.
func (c *controller) undoLocked(as []action) {
	var out []action
	for i := len(as) - 1; i >= 0; i-- {
		a := as[i]
		if a.mouse {
			for n, b := range buttons {
				if a.flags&b.down != 0 && c.held.buttons[n] {
					out = append(out, action{mouse: true, flags: b.up})
				}
			}
		} else if k := a.key(); a.flags&keyUp == 0 && c.held.keys[k] {
			out = append(out, k.press(true))
		}
	}
	_ = c.sendLocked(out)
}
