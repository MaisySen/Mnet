//go:build linux

package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"fintex.au/mnet/internal/session"
)

// The symbols of the locks, which are on without being held, and of what a
// number pad types, where a sign or a digit is not looked for.
const (
	symNumLock  = 0xff7f
	symCapsLock = 0xffe5
	symKeypad   = 0xff80
	symKeypad9  = 0xffbd
	symF1       = 0xffbe
)

// namedSyms are the symbols of session.NamedKeys, but for F1 to F12, and for
// meta, which is a modifier too.
var namedSyms = map[string]xproto.Keysym{
	"enter": 0xff0d, "backspace": 0xff08, "tab": 0xff09, "escape": 0xff1b, "insert": 0xff63, "delete": 0xffff,
	"home": 0xff50, "end": 0xff57, "pageup": 0xff55, "pagedown": 0xff56, "up": 0xff52, "down": 0xff54, "left": 0xff51, "right": 0xff53,
	"printscreen": 0xff61,
}

// modSyms are the keys of each modifier: the left one, which is pressed, and
// the right one, which is where there is no left one.
var modSyms = map[session.KeyMods][2]xproto.Keysym{
	session.ModCtrl:  {0xffe3, 0xffe4},
	session.ModAlt:   {0xffe9, 0xffea},
	session.ModShift: {0xffe1, 0xffe2},
	session.ModMeta:  {0xffeb, 0xffec},
}

// keyRows are the letters and digits by their place on a US keyboard, each row
// with the keycode of its first key, as X servers on Linux number them.
var keyRows = []struct {
	first int
	keys  string
}{{10, "1234567890"}, {24, "qwertyuiop"}, {38, "asdfghjkl"}, {52, "zxcvbnm"}}

// functionKey is the number of F1 to F12, or 0 for any other key.
func functionKey(name string) int {
	for n := 1; n <= 12; n++ {
		if name == fmt.Sprintf("f%d", n) {
			return n
		}
	}
	return 0
}

// keyboard is the keyboard at one moment: what the keys type that XTEST
// presses, and which are down on any keyboard of the computer, whoever holds
// them.
type keyboard struct {
	first int             // the lowest keycode
	per   int             // symbols for each keycode
	syms  []xproto.Keysym // the plain and the Shift ones of the first two layouts, then all others
	group int             // the layout in use, from 0
	mask  uint16          // the modifiers that are on
	down  []byte          // a bit for each keycode
	mods  *xproto.GetModifierMappingReply
}

func (x *x11Host) keyboard() (*keyboard, error) {
	syms, err := x.keymap()
	if err != nil {
		return nil, fmt.Errorf("keyboard mapping: %w", err)
	}
	mods, err := x.modmap()
	if err != nil {
		return nil, fmt.Errorf("modifier mapping: %w", err)
	}
	pointer := xproto.QueryPointer(x.conn, x.root)
	down := xproto.QueryKeymap(x.conn)
	state, err := pointer.Reply()
	if err != nil {
		return nil, fmt.Errorf("keyboard state: %w", err)
	}
	keys, err := down.Reply()
	if err != nil {
		return nil, fmt.Errorf("keyboard state: %w", err)
	}
	k := &keyboard{first: int(xproto.Setup(x.conn).MinKeycode), per: int(syms.KeysymsPerKeycode), syms: syms.Keysyms, group: int(state.Mask>>13) & 3, mask: state.Mask, down: keys.Keys, mods: mods}
	// A character of a text may have borrowed a key. That is no key of this
	// keyboard, and gets another character later.
	for _, key := range x.textKeys {
		clear(k.keySyms(int(key.code)))
	}
	return k, nil
}

func (k *keyboard) codes() (first, end int) {
	if k.per == 0 {
		return k.first, k.first
	}
	return k.first, k.first + len(k.syms)/k.per
}

func (k *keyboard) keySyms(code int) []xproto.Keysym {
	return k.syms[(code-k.first)*k.per : (code-k.first+1)*k.per]
}

// find is the first key that has sym at the given place of its list, or 0.
func (k *keyboard) find(sym xproto.Keysym, at int) byte {
	if at >= k.per {
		return 0
	}
	for code, end := k.codes(); code < end; code++ {
		if syms := k.keySyms(code); syms[at] == sym && !keypad(syms) {
			return byte(code)
		}
	}
	return 0
}

func keypad(syms []xproto.Keysym) bool { return syms[0] >= symKeypad && syms[0] <= symKeypad9 }

func (k *keyboard) isDown(code byte) bool {
	return code != 0 && k.down[code/8]&(1<<(code%8)) != 0
}

// bits are the modifiers that a key turns on.
func (k *keyboard) bits(code byte) (bits uint16) {
	for i, c := range k.mods.Keycodes {
		if code != 0 && byte(c) == code {
			bits |= 1 << (i / int(k.mods.KeycodesPerModifier))
		}
	}
	return bits
}

// modKey is the key that is pressed for one modifier, or 0.
func (k *keyboard) modKey(mod session.KeyMods) byte {
	for _, sym := range modSyms[mod] {
		if code := k.find(sym, 0); code != 0 {
			return code
		}
	}
	return 0
}

// held are the modifiers that are on now, whoever holds them.
func (k *keyboard) held() (mods session.KeyMods) {
	for mod := range modSyms {
		if k.mask&k.bits(k.modKey(mod)) != 0 {
			mods |= mod
		}
	}
	return mods
}

// beside reports whether a modifier is on that is none of mods, and no lock.
func (k *keyboard) beside(mods session.KeyMods) bool {
	known := k.bits(k.find(symNumLock, 0)) | k.bits(k.find(symCapsLock, 0))
	for _, mod := range mods.All() {
		known |= k.bits(k.modKey(mod))
	}
	return k.mask&0xff&^known != 0
}

// key is the key that name presses, and whether that takes Shift. The error is
// session.ErrInputRefused when this keyboard has none.
func (k *keyboard) key(name string) (code byte, shift bool, err error) {
	if sign := session.KeySign(name); sign != 0 {
		return k.sign(sign)
	}
	if name == "meta" {
		if code = k.modKey(session.ModMeta); code == 0 {
			return 0, false, inputRefused("this keyboard has no Super key")
		}
		return code, false, nil
	}
	sym := namedSyms[name]
	if n := functionKey(name); n != 0 {
		sym = xproto.Keysym(symF1 + n - 1)
	}
	switch {
	case sym != 0:
		code = k.find(sym, 0)
	case name == "space":
		code = k.find(' ', 0)
	default:
		code = k.letter(xproto.Keysym(name[0]))
	}
	if code == 0 {
		return 0, false, inputRefused(fmt.Sprintf("this keyboard has no key %q", name))
	}
	return code, false, nil
}

// sign finds the key that types a sign in the layout in use, alone or with
// Shift. One that takes AltGr is refused: in a shortcut that is another
// modifier. So is any sign of a third or fourth layout, since the server's
// list of symbols does not say where those begin.
func (k *keyboard) sign(sign rune) (code byte, shift bool, err error) {
	for level := 0; level < 2 && k.group < 2; level++ {
		if code := k.find(xproto.Keysym(sign), 2*k.group+level); code != 0 {
			return code, level == 1, nil
		}
	}
	return 0, false, inputRefused(fmt.Sprintf("this keyboard has no key for %q in a shortcut", sign))
}

// oneLayout reports whether no second layout is loaded: the server's list has
// the first one again then, in the place of the second. What else a key has
// takes AltGr, which makes another shortcut of it.
func (k *keyboard) oneLayout() bool {
	for code, end := k.codes(); code < end && k.per >= 4; code++ {
		if syms := k.keySyms(code); syms[0] != syms[2] || syms[1] != syms[3] {
			return false
		}
	}
	return true
}

// letter finds the key of a letter or a digit in a shortcut: in the layout in
// use, or else in another one, as programs do, or else by its place on a US
// keyboard. It is pressed without Shift wherever the character is on it.
func (k *keyboard) letter(sym xproto.Keysym) byte {
	if k.group < 2 {
		for _, at := range []int{2 * k.group, 2*k.group + 1, 2 - 2*k.group, 3 - 2*k.group} {
			if code := k.find(sym, at); code != 0 {
				return code
			}
		}
	}
	var found []byte
	first, end := k.codes()
	another := !k.oneLayout()
	for code := first; code < end && another; code++ {
		if syms := k.keySyms(code); slices.Contains(syms, sym) && !keypad(syms) {
			found = append(found, byte(code))
		}
	}
	switch {
	case len(found) > 1 && k.group > 1:
		return 0 // which of them is the one of this layout cannot be told
	case len(found) > 0:
		return found[0]
	}
	for _, row := range keyRows {
		code := row.first + strings.IndexByte(row.keys, byte(sym))
		if code >= row.first && code >= first && code < end && k.keySyms(code)[0] != 0 {
			return byte(code)
		}
	}
	return 0
}

// modPress is a modifier to press, and its key.
type modPress struct {
	mod  session.KeyMods
	code byte
}

// missing are the keys that turn on those of mods that are not on already.
// Nothing is pressed for one that a held button keeps down, or the person at
// the computer.
func (k *keyboard) missing(mods session.KeyMods) ([]modPress, error) {
	var out []modPress
	for _, mod := range (mods &^ k.held()).All() {
		code := k.modKey(mod)
		if code == 0 {
			return nil, inputRefused(fmt.Sprintf("this keyboard has no %v key", mod))
		}
		out = append(out, modPress{mod, code})
	}
	return out, nil
}

// typeKey presses the key of an event once, with its modifiers around it. A
// key held by the viewer does the same each time the viewer says it again: the
// X server repeats a key that is down by itself, also when the viewer's line
// stands still, so none is left down. alone is for a computer with a person at
// it: a modifier that the person holds and the viewer did not ask for would
// make something else of the key.
func (x *x11Host) typeKey(ev session.InputEvent, alone bool) error {
	k, err := x.keyboard()
	if err != nil {
		return err
	}
	code, shift, err := k.key(ev.Key)
	if err != nil {
		return err
	}
	mods := ev.Mods
	if shift {
		mods |= session.ModShift
	}
	presses, err := k.missing(mods)
	if err != nil {
		return err
	}
	const console = session.ModCtrl | session.ModAlt
	switch {
	case functionKey(ev.Key) != 0 && (mods|k.held())&console == console:
		return inputRefused("Ctrl+Alt with a function key can take the screen away from X")
	case k.isDown(code):
		return inputRefused("a key that someone else holds")
	case alone && k.beside(mods|x.heldMods()):
		return inputRefused("a modifier that someone else holds")
	case x.live != nil && !x.live():
		return errAttendedInputRetired
	}
	return x.around(presses, func() error {
		return errors.Join(x.pressKey(code), x.liftKey(x.conn, code))
	})
}

// around presses modifiers, does what they are for, and lets go of them in the
// opposite order, whatever failed.
func (x *x11Host) around(mods []modPress, do func() error) error {
	err := x.pressMods(mods)
	if err == nil {
		err = do()
	}
	if failed := x.liftMods(mods); failed != nil {
		// Not err's own kind: it may say that nothing is held.
		return fmt.Errorf("a modifier may be down (%v): %w", err, failed)
	}
	return err
}

func (x *x11Host) liftMods(mods []modPress) error {
	var failed error
	for _, m := range slices.Backward(mods) {
		if slices.Contains(x.keys, m.code) {
			failed = errors.Join(failed, x.liftKey(x.conn, m.code))
		}
	}
	return failed
}

func (x *x11Host) pressMods(mods []modPress) error {
	for _, m := range mods {
		if err := x.pressKey(m.code); err != nil {
			return err
		}
	}
	return nil
}

// pressKey and liftKey work one key, and keep x.keys as press and lift do for
// the buttons.
func (x *x11Host) pressKey(code byte) error {
	if !slices.Contains(x.keys, code) {
		x.keys = append(x.keys, code)
	}
	if err := x.tellHeld(); err != nil {
		return err
	}
	return xtest.FakeInputChecked(x.conn, xproto.KeyPress, code, 0, x.root, 0, 0, 0).Check()
}

func (x *x11Host) liftKey(c *xgb.Conn, code byte) error {
	err := xtest.FakeInputChecked(c, xproto.KeyRelease, code, 0, x.root, 0, 0, 0).Check()
	if err == nil {
		x.keys = slices.DeleteFunc(x.keys, func(held byte) bool { return held == code })
	}
	return err
}

// heldMods are the modifiers that the held buttons keep down.
func (x *x11Host) heldMods() (mods session.KeyMods) {
	for _, with := range x.with {
		for _, m := range with {
			mods |= m.mod
		}
	}
	return mods
}

// holdButton presses a button with its modifiers, which stay down with it.
// presses are those of mods that are not on yet. If a part fails, it lets go
// of what it pressed.
func (x *x11Host) holdButton(btn byte, mods session.KeyMods, presses []modPress) error {
	// What another button keeps down stays until this one is up too.
	with := x.with[btn]
	for _, others := range x.with {
		for _, m := range others {
			if mods&m.mod != 0 && !slices.Contains(with, m) {
				with = append(with, m)
			}
		}
	}
	if x.with == nil {
		x.with = map[byte][]modPress{}
	}
	x.with[btn] = append(with, presses...)
	err := x.pressMods(presses)
	if err == nil {
		err = x.press(btn)
	}
	if err != nil {
		return errors.Join(err, x.liftButton(btn))
	}
	return nil
}

// liftButton lets go of a button that this injector holds, and after it of
// those of its modifiers that no other button needs: a drag ends as what it
// was.
func (x *x11Host) liftButton(btn byte) error {
	if x.pressed[btn] {
		if err := x.lift(x.conn, btn); err != nil {
			return err
		}
	}
	with := x.with[btn]
	delete(x.with, btn)
	still := x.heldMods()
	return x.liftMods(slices.DeleteFunc(with, func(m modPress) bool { return still&m.mod != 0 }))
}
