//go:build linux

package main

import (
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jezek/xgb/xproto"

	"fintex.au/mnet/internal/session"
)

// Text injection modes. Viewers send key events carrying whole text
// strings; how the host turns them into keystrokes is a host-side
// choice, set with MNET_TEXT_MODE:
//
//	auto      (default) keysym typing on X11, ydotool type on Wayland
//	keysym    X11 only: map each rune to a keysym, remapping a spare
//	          keycode for characters outside the current layout
//	clipboard set the clipboard (xclip/xsel on X11, wl-copy on
//	          Wayland) and inject Ctrl+V; handles any text the
//	          clipboard tool accepts, at the cost of clobbering the
//	          user's clipboard
//
// resolveTextMode validates the request against backend and tools,
// falling back to the backend default when a clipboard tool is
// missing.
func resolveTextMode(requested, backend string, haveFn func(string) bool) string {
	def := "keysym"
	tool := "xclip"
	alt := "xsel"
	if backend == "wayland" {
		def = "ydotool"
		tool, alt = "wl-copy", ""
	}
	switch requested {
	case "", "auto":
		return def
	case "clipboard":
		if haveFn(tool) || (alt != "" && haveFn(alt)) {
			return "clipboard"
		}
		return def
	case "keysym", "ydotool":
		return requested
	}
	return def
}

// keysymForRune maps any rune to an X keysym. ASCII keysyms equal
// their rune values; everything else uses the Unicode keysym range
// 0x01000000 | codepoint.
func keysymForRune(r rune) xproto.Keysym {
	if r >= 0x20 && r < 0x7f {
		return xproto.Keysym(r)
	}
	return xproto.Keysym(0x01000000) | xproto.Keysym(r)
}

// Characters missing from the keyboard layout are typed from spare keycodes
// (all-NoSymbol slots) bound to them, the technique xdotool uses with one
// slot. Clients translate a key event with the keyboard map they fetch some
// time after the change that made theirs stale, so a slot rebound while a key
// typed from it is still unread turns that key into the newer character. A
// session therefore keeps a few slots, gives every distinct character an
// event needs its own, and rebinds a slot only remapSettle after the last key
// typed from it.
const (
	// Spare keycodes one session may hold. They return to the display on Close.
	maxTextKeys = 8
	// Rebinding rounds one text event may need. Each can wait remapSettle, so
	// this bounds the time an event holds the input lock: about five seconds,
	// and at least maxTextKeys*maxTextWaves distinct out-of-layout characters
	// on a display with enough spare keycodes.
	maxTextWaves = 32
)

// textKey is a spare keycode this session bound for out-of-layout text.
type textKey struct {
	code byte
	sym  xproto.Keysym
	used time.Time // when the last key typed from it reached the server
}

// textStroke is one key to press: a layout key, or (key >= 0) the session's
// spare key with that index.
type textStroke struct {
	code    byte
	shifted bool
	key     int
}

type textBind struct {
	key int
	sym xproto.Keysym
}

// textWave is a run of strokes typed under one set of spare-key bindings.
// Its binds are made before its first stroke and stay until its last.
type textWave struct {
	binds   []textBind
	strokes []textStroke
}

var (
	errTextTooVaried   = fmt.Errorf("text has more characters outside the keyboard layout than one event may bind (%d rounds); nothing typed", maxTextWaves)
	errTextInterrupted = errors.New("text interrupted: control is over")
)

// planText turns the symbols of one text event into waves. layout holds the
// strokes the keyboard layout itself offers. held is the symbol each usable
// spare key is bound to now (zero for one not bound yet) and order lists
// those keys from the one to rebind first to the one to rebind last. Within
// a wave no spare key is bound twice, and none is rebound after a stroke of
// that wave used it. Nothing is planned for a text that needs more than
// maxTextWaves waves.
func planText(syms []xproto.Keysym, layout map[xproto.Keysym]textStroke, held []xproto.Keysym, order []int) ([]textWave, error) {
	held = append([]xproto.Keysym(nil), held...)
	order = append([]int(nil), order...)
	bound := make(map[xproto.Keysym]int, len(held))
	for key, sym := range held {
		if sym != 0 {
			bound[sym] = key
		}
	}
	var (
		waves  []textWave
		wave   textWave
		needed = make([]bool, len(held))
	)
	for _, sym := range syms {
		if stroke, ok := layout[sym]; ok {
			stroke.key = -1
			wave.strokes = append(wave.strokes, stroke)
			continue
		}
		key, ok := bound[sym]
		if !ok {
			if len(held) == 0 {
				return nil, fmt.Errorf("no spare keycode for keysym %#x", uint32(sym))
			}
			key = -1
			for _, candidate := range order {
				if !needed[candidate] {
					key = candidate
					break
				}
			}
			if key < 0 {
				// Every spare key carries a character this wave types.
				if len(waves)+1 >= maxTextWaves {
					return nil, errTextTooVaried
				}
				waves = append(waves, wave)
				wave = textWave{}
				clear(needed)
				key = order[0]
			}
			if held[key] != 0 {
				delete(bound, held[key])
			}
			held[key], bound[sym] = sym, key
			wave.binds = append(wave.binds, textBind{key, sym})
		}
		needed[key] = true
		for i, other := range order {
			if other == key {
				copy(order[i:], order[i+1:])
				order[len(order)-1] = key
				break
			}
		}
		wave.strokes = append(wave.strokes, textStroke{key: key})
	}
	if len(wave.strokes) > 0 {
		waves = append(waves, wave)
	}
	return waves, nil
}

// TypeText types a whole string on X11: clipboard paste in clipboard
// mode, per-rune keysym typing otherwise.
func (x *x11Host) TypeText(s string) error {
	if x.conn == nil {
		return fmt.Errorf("injector not connected")
	}
	if x.textMode == "clipboard" {
		// Without a clipboard, or without the keys to paste, it is typed.
		if err := x.pasteText(s); !errors.Is(err, errNotPasted) {
			return err
		}
	}
	return x.typeKeysyms(s)
}

// typeKeysyms presses the keys for a text. A symbol on a key's shifted level
// is typed with Shift held, since a bare keycode selects the unshifted
// symbol. Line break and tab are the Return and Tab keys. Symbols that exist
// only on deeper levels count as missing from the layout, like symbols it
// does not have at all, and are typed from the session's spare keys.
func (x *x11Host) typeKeysyms(s string) error {
	setup := xproto.Setup(x.conn)
	first, last := int(setup.MinKeycode), int(setup.MaxKeycode)
	// A binding changes the key on every keyboard, so it has to be free on all.
	every, err := x.keymapsForText()
	if err != nil {
		return fmt.Errorf("keyboard mapping: %w", err)
	}
	mapping, err := x.keymap()
	if err != nil {
		return fmt.Errorf("keyboard mapping: %w", err)
	}
	per := int(mapping.KeysymsPerKeycode)
	if per < 1 {
		return errors.New("keyboard mapping has no symbols")
	}
	own := make(map[byte]bool, len(x.textKeys))
	for _, key := range x.textKeys {
		own[key.code] = true
	}
	layout := make(map[xproto.Keysym]textStroke)
	var shift byte
	var spare []byte // keycodes this session could still take
	for level := 0; level < 2 && level < per; level++ {
		for code := first; code <= last; code++ {
			sym := mapping.Keysyms[(code-first)*per+level]
			if _, known := layout[sym]; sym == 0 || known || own[byte(code)] {
				continue
			}
			layout[sym] = textStroke{code: byte(code), shifted: level == 1}
		}
	}
	for code := first; code <= last; code++ {
		free := !own[byte(code)]
		for _, sym := range mapping.Keysyms[(code-first)*per : (code-first+1)*per] {
			free = free && sym == 0
			if sym == 0xffe1 && shift == 0 { // Shift_L
				shift = byte(code)
			}
		}
		for _, keyboard := range every {
			free = free && !slices.ContainsFunc(keyboard.of(byte(code)), func(sym xproto.Keysym) bool { return sym != 0 })
		}
		if free && len(x.textKeys)+len(spare) < maxTextKeys {
			spare = append(spare, byte(code))
		}
	}
	syms := make([]xproto.Keysym, 0, len(s))
	for _, r := range s {
		switch r {
		case '\n':
			syms = append(syms, 0xff0d) // Return
		case '\t':
			syms = append(syms, 0xff09) // Tab
		default:
			syms = append(syms, keysymForRune(r))
		}
	}
	// Keys not taken yet are bound first: that needs no wait. Then the
	// session's own, least recently typed first.
	held := make([]xproto.Keysym, len(x.textKeys)+len(spare))
	order := make([]int, 0, len(held))
	for i := range spare {
		order = append(order, len(x.textKeys)+i)
	}
	for i, key := range x.textKeys {
		held[i] = key.sym
		order = append(order, i)
	}
	sort.SliceStable(order[len(spare):], func(a, b int) bool {
		return x.textKeys[order[len(spare)+a]].used.Before(x.textKeys[order[len(spare)+b]].used)
	})
	waves, err := planText(syms, layout, held, order)
	if err != nil {
		return err
	}
	base := len(x.textKeys)
	for _, wave := range waves {
		if err := x.bindTextKeys(wave.binds, spare, base, per); err != nil {
			return err
		}
		typed, over := false, false
		for _, stroke := range wave.strokes {
			if over = x.interrupted(); over {
				break
			}
			code := stroke.code
			if stroke.key >= 0 {
				code, typed = x.textKeys[stroke.key].code, true
			}
			var shifted []modPress
			if stroke.shifted {
				if shift == 0 {
					return fmt.Errorf("no Shift keycode in layout")
				}
				shifted = []modPress{{session.ModShift, shift}}
			}
			if err := x.around(shifted, func() error {
				return errors.Join(x.pressKey(code), x.liftKey(x.conn, code))
			}); err != nil {
				return err
			}
		}
		if typed {
			// The server has the wave's keys now; clients read them later.
			now := time.Now()
			for _, stroke := range wave.strokes {
				if stroke.key >= 0 {
					x.textKeys[stroke.key].used = now
				}
			}
		}
		if over {
			return errTextInterrupted
		}
	}
	return nil
}

// boardKeymap is what the keys of one keyboard type.
type boardKeymap struct {
	major, id byte // as for keymapOf
	first     byte
	*xproto.GetKeyboardMappingReply
}

func (m boardKeymap) of(code byte) []xproto.Keysym {
	per := int(m.KeysymsPerKeycode)
	return m.Keysyms[int(code-m.first)*per : (int(code-m.first)+1)*per]
}

// everyKeymap are the maps of all keyboards, and of the one used last. One can
// be unplugged after it was listed, so it asks a second time.
func (x *x11Host) everyKeymap() (every []boardKeymap, err error) {
	for range 2 {
		if every, err = x.listKeymaps(); err == nil {
			break
		}
	}
	return every, err
}

func (x *x11Host) listKeymaps() ([]boardKeymap, error) {
	major, keyboards, err := xInputKeyboards(x.conn)
	if err != nil {
		return nil, err
	}
	if len(keyboards) == 0 {
		keyboards = []xInputDevice{{}} // the only one there is
	}
	var out []boardKeymap
	for _, keyboard := range keyboards {
		mapping, err := keymapOf(x.conn, major, keyboard.id)
		if err != nil {
			return nil, err
		}
		out = append(out, boardKeymap{major, keyboard.id, byte(xproto.Setup(x.conn).MinKeycode), mapping})
	}
	return out, nil
}

// keymapsForText is everyKeymap, after a look at the keys that this session
// has borrowed. One is given up that types something else by now, or that has
// a symbol on some keyboard that is not ours to overwrite: someone set another
// layout or plugged a keyboard in. Where a keyboard has nothing on it all is
// well: no new map reaches one that is switched off.
func (x *x11Host) keymapsForText() ([]boardKeymap, error) {
	every, err := x.everyKeymap()
	if err != nil {
		return nil, err
	}
	mapping, err := x.keymap()
	if err != nil {
		return nil, err
	}
	pressed := boardKeymap{first: byte(xproto.Setup(x.conn).MinKeycode), GetKeyboardMappingReply: mapping}
	var kept, lost []textKey
	for _, key := range x.textKeys {
		ours := pressed.of(key.code)
		foreign := func(sym xproto.Keysym) bool { return sym != 0 && !slices.Contains(ours, sym) }
		if !key.boundOn(pressed) || slices.ContainsFunc(every, func(k boardKeymap) bool { return slices.ContainsFunc(k.of(key.code), foreign) }) {
			lost = append(lost, key)
		} else {
			kept = append(kept, key)
		}
	}
	if len(lost) == 0 {
		return every, nil
	}
	if waited, err := x.settle(lost); err != nil {
		return nil, err
	} else if waited {
		return x.keymapsForText() // the maps can be others by now
	}
	x.textKeys = kept
	if err := x.emptyTextKeys(lost, every); err != nil {
		return nil, err
	}
	return x.everyKeymap()
}

func (key textKey) boundOn(keyboard boardKeymap) bool {
	return key.sym != 0 && slices.Contains(keyboard.of(key.code), key.sym)
}

// emptyTextKeys hands borrowed keys back: on each keyboard that has the
// borrowed symbol there, and on no other.
func (x *x11Host) emptyTextKeys(keys []textKey, every []boardKeymap) (failed error) {
	for _, key := range keys {
		for _, keyboard := range every {
			if key.boundOn(keyboard) {
				failed = errors.Join(failed, emptyKey(x.conn, keyboard.major, keyboard.id, key.code))
			}
		}
	}
	return failed
}

// interrupted reports whether the text being typed should stop.
func (x *x11Host) interrupted() bool {
	return x.closing.Load() || x.live != nil && !x.live()
}

// settle leaves keys alone that were typed from recently, until clients have
// had remapSettle to read what was typed. waited is whether they had not yet.
func (x *x11Host) settle(keys []textKey) (waited bool, err error) {
	var last time.Time
	for _, key := range keys {
		if key.used.After(last) {
			last = key.used
		}
	}
	for {
		if x.interrupted() {
			return waited, errTextInterrupted
		}
		left := remapSettle - time.Since(last)
		if left <= 0 {
			return waited, nil
		}
		waited = true
		time.Sleep(min(left, 10*time.Millisecond))
	}
}

// bindTextKeys makes one wave's bindings, once settle allows it. A key the
// session does not hold yet (index base and up) is taken from spare.
func (x *x11Host) bindTextKeys(binds []textBind, spare []byte, base, per int) error {
	if len(binds) == 0 {
		return nil
	}
	var again []textKey
	for _, bind := range binds {
		if bind.key < len(x.textKeys) {
			again = append(again, x.textKeys[bind.key])
		}
	}
	if _, err := x.settle(again); err != nil {
		return err
	}
	for _, bind := range binds {
		if bind.key == len(x.textKeys) && bind.key-base < len(spare) {
			x.textKeys = append(x.textKeys, textKey{code: spare[bind.key-base]})
		}
		if bind.key >= len(x.textKeys) {
			return fmt.Errorf("spare keycode %d was planned out of order", bind.key)
		}
		key := &x.textKeys[bind.key]
		syms := make([]xproto.Keysym, per)
		syms[0] = bind.sym
		if err := xproto.ChangeKeyboardMappingChecked(x.conn, 1, xproto.Keycode(key.code), byte(per), syms).Check(); err != nil {
			return fmt.Errorf("remap keycode %d: %w", key.code, err)
		}
		key.sym = bind.sym
	}
	x.conn.Sync()
	return nil
}

// errNotPasted says that no key was pressed for a paste.
var errNotPasted = errors.New("text not pasted")

// pasteText sets the clipboard with xclip or xsel and injects Ctrl+V.
func (x *x11Host) pasteText(s string) error {
	tool, args := "xclip", []string{"-selection", "clipboard"}
	if !have("xclip") {
		if !have("xsel") {
			return fmt.Errorf("%w: no clipboard tool (xclip/xsel)", errNotPasted)
		}
		tool, args = "xsel", []string{"--clipboard", "--input"}
	}
	cmd := exec.Command(tool, args...)
	cmd.Stdin = strings.NewReader(s)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s: %w", errNotPasted, tool, err)
	}
	err := x.typeKey(session.InputEvent{Kind: "key", Key: "v", Mods: session.ModCtrl}, false)
	if errors.Is(err, session.ErrInputRefused) {
		return fmt.Errorf("%w: %w", errNotPasted, err)
	}
	return err
}

// TypeText types a whole string on Wayland: wl-copy plus Ctrl+V in
// clipboard mode, ydotool type otherwise. ydotool types with a delay per
// key, so the wait it is allowed grows with the text; Close still ends it.
func (i *waylandInjector) TypeText(s string) error {
	if i.textMode == "clipboard" && have("wl-copy") {
		if err := i.run(waylandToolTimeout, s, "wl-copy"); err == nil {
			// 29 = LEFTCTRL, 47 = V
			return i.ydotool("key", "29:1", "47:1", "47:0", "29:0")
		}
	}
	limit := waylandToolTimeout + time.Duration(utf8.RuneCountInString(s))*waylandTypeAllowance
	return i.run(limit, "", "ydotool", "type", "--", s)
}

// waylandTypeAllowance is the extra wait one typed character earns: ydotool's
// default key delay and hold together are well under it.
const waylandTypeAllowance = 100 * time.Millisecond
