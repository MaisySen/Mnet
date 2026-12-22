// Package winscreen captures a Windows computer's primary monitor as JPEG
// pictures and applies a viewer's mouse and keyboard with SendInput, from a
// program running in the signed-in user's session.
//
// Input events are session.InputEvent:
//   - Pointer coordinates are pixels of the picture the viewer sees. A
//     press outside it is refused; a move or release is held at its edge.
//   - Buttons are the viewer's: "left" is the host's primary button even
//     when its user swapped them.
//   - A key event with an empty Action (or "click") types its Text: line
//     breaks are Enter, tab is Tab, backspace is Backspace, other control
//     characters are dropped, and the rest is typed as Unicode, at most
//     1000 characters an event. A Key instead of Text is one key by name,
//     alone or with modifiers: see session.CheckKey. Ctrl+Alt+Delete and
//     Win+L are refused, since Windows takes them from a keyboard alone. A
//     sign is the key that has it in the keyboard layout of the window in
//     front, with Shift where that layout needs it, and is refused where
//     the layout has none for it.
//   - The Mods of a click or a turn of the wheel are pressed around it. Those
//     of a button's "down" stay down with it, and go when it is let go.
//   - A key event with Action "down" holds its key, or the keys of its Text,
//     and "up" releases them. Another "down" of a Key is its repeat.
//
// This file is the part that needs no Windows: the picture's size, the
// mapping from a picture pixel to the numbers SendInput takes, and what the
// injector holds down. The Windows files turn its entries into INPUT
// structures and send them.
package winscreen

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"fintex.au/mnet/internal/session"
)

const (
	// maxLongSide is the longest a picture's long side may be, the same as
	// ffvideo.MaxLongSide, so that pictures and video have one size and one
	// injector serves both.
	maxLongSide = 1920
	// maxScreenSide is the largest monitor side accepted.
	maxScreenSide = 16384
	// maxTextRunes is the most characters one key event may type.
	maxTextRunes = 1000
	// maxHeldKeys is the most keys a viewer may hold down at once.
	maxHeldKeys = session.MaxHeldKeys
	// maxScrollSteps is the most wheel notches one scroll event may turn.
	maxScrollSteps = 10
	// wheelDelta is one wheel notch (WHEEL_DELTA).
	wheelDelta = 120
)

// SendInput's flags and key codes (winuser.h).
const (
	mouseMove        = 0x0001 // MOUSEEVENTF_MOVE
	mouseLeftDown    = 0x0002
	mouseLeftUp      = 0x0004
	mouseRightDown   = 0x0008
	mouseRightUp     = 0x0010
	mouseMiddleDown  = 0x0020
	mouseMiddleUp    = 0x0040
	mouseWheel       = 0x0800
	mouseHWheel      = 0x1000
	mouseVirtualDesk = 0x4000
	mouseAbsolute    = 0x8000

	keyExtended = 0x0001 // KEYEVENTF_EXTENDEDKEY
	keyUp       = 0x0002 // KEYEVENTF_KEYUP
	keyUnicode  = 0x0004 // KEYEVENTF_UNICODE

	vkBack   = 0x08
	vkTab    = 0x09
	vkReturn = 0x0d
)

var errClosed = errors.New("winscreen: input closed")

// frameSize is the size of the picture for a monitor of w by h pixels: the
// long side at most maxLongSide, the shape kept, and both sides even, the
// arithmetic ffvideo uses for video. It is 0, 0 below 2 by 2.
func frameSize(w, h int) (int, int) {
	if w < 2 || h < 2 {
		return 0, 0
	}
	if long := max(w, h); long > maxLongSide {
		w = int(int64(w) * maxLongSide / int64(long))
		h = int(int64(h) * maxLongSide / int64(long))
	}
	return max(w&^1, 2), max(h&^1, 2)
}

// screen is the primary monitor and the virtual desktop around it, in
// physical pixels. The primary monitor's top-left corner is the desktop's
// (0, 0); the virtual desktop's origin is at or left of and above it.
type screen struct {
	w, h           int  // the primary monitor
	vx, vy, vw, vh int  // the virtual desktop
	swap           bool // the user swapped the left and right buttons
}

func (s screen) check() error {
	if s.w < 1 || s.h < 1 || s.w > maxScreenSide || s.h > maxScreenSide ||
		s.vw < 1 || s.vh < 1 || s.vx > 0 || s.vy > 0 ||
		s.vx+s.vw < s.w || s.vy+s.vh < s.h {
		return fmt.Errorf("winscreen: unusable desktop: monitor %dx%d in %dx%d at (%d,%d)", s.w, s.h, s.vw, s.vh, s.vx, s.vy)
	}
	return nil
}

// normalize is the absolute coordinate, 0 to 65535 across the virtual
// desktop's side of size pixels from origin, at the middle of pixel p.
// Windows puts n on pixel origin + n*size/65536, which is p.
func normalize(p, origin, size int) int32 {
	n := (int64(p-origin)*65536 + 32768) / int64(size)
	return int32(min(max(n, 0), 65535))
}

// pointerTarget maps a pointer event's picture pixel, in a picture of
// frameW by frameH, to SendInput's absolute coordinates on the primary
// monitor. The viewer chooses the numbers: a press outside the picture is
// refused rather than landing somewhere the viewer did not point, while a
// move or release is held at the picture's edge so a held button is always
// let go.
func pointerTarget(ev session.InputEvent, frameW, frameH int, s screen) (int32, int32, error) {
	if err := s.check(); err != nil {
		return 0, 0, err
	}
	if frameW < 1 || frameH < 1 {
		return 0, 0, fmt.Errorf("winscreen: picture %dx%d", frameW, frameH)
	}
	x, y := ev.X, ev.Y
	if x < 0 || y < 0 || x >= frameW || y >= frameH {
		if ev.Action == "down" || ev.Action == "click" {
			return 0, 0, fmt.Errorf("winscreen: press outside the %dx%d picture", frameW, frameH)
		}
		x, y = min(max(x, 0), frameW-1), min(max(y, 0), frameH-1)
	}
	// The monitor pixel under the middle of the picture pixel.
	sx := int(int64(2*x+1) * int64(s.w) / int64(2*frameW))
	sy := int(int64(2*y+1) * int64(s.h) / int64(2*frameH))
	return normalize(sx, s.vx, s.vw), normalize(sy, s.vy, s.vh), nil
}

// action is one SendInput entry, kept apart from the Windows structure so
// that what is sent can be worked out and tested anywhere. A mouse entry
// has x and y (when it moves), data (the wheel) and MOUSEEVENTF flags; a key
// entry has a virtual key, or a UTF-16 unit in char with keyUnicode, and
// KEYEVENTF flags.
type action struct {
	mouse    bool
	x, y     int32
	data     int32
	flags    uint32
	vk, char uint16
	mods     session.KeyMods // of a button's press: they stay down with it
}

// key is a key the viewer can hold: a virtual key or a UTF-16 unit.
type key struct {
	unicode  bool
	extended bool // KEYEVENTF_EXTENDEDKEY
	code     uint16
}

func (k key) press(up bool) action {
	var f uint32
	if up {
		f = keyUp
	}
	if k.unicode {
		return action{char: k.code, flags: f | keyUnicode}
	}
	if k.extended {
		f |= keyExtended
	}
	return action{vk: k.code, flags: f}
}

// key is the key that a presses or lets go.
func (a action) key() key {
	if a.flags&keyUnicode != 0 {
		return key{unicode: true, code: a.char}
	}
	return key{code: a.vk, extended: a.flags&keyExtended != 0}
}

// The mouse buttons, physical ones as SendInput sends them, in the order
// they are released.
var buttons = [...]struct {
	name     string
	down, up uint32
}{
	{"left", mouseLeftDown, mouseLeftUp},
	{"right", mouseRightDown, mouseRightUp},
	{"middle", mouseMiddleDown, mouseMiddleUp},
}

// button is the physical button for the viewer's button name: "left" is the
// primary button, which is the physical right one when the user swapped
// them. An empty name is left.
func button(name string, swap bool) (int, error) {
	if name == "" {
		name = "left"
	}
	if swap {
		switch name {
		case "left":
			name = "right"
		case "right":
			name = "left"
		}
	}
	for i, b := range buttons {
		if b.name == name {
			return i, nil
		}
	}
	return 0, fmt.Errorf("winscreen: unknown button %q", name)
}

// held is what the injector holds down: what Windows took, not what was
// asked for, and physical buttons, so a release is right even after the
// user swaps the buttons.
type held struct {
	buttons [len(buttons)]bool
	with    [len(buttons)]session.KeyMods // the modifiers that go with each button
	keys    map[key]bool                  // those modifiers too
}

// modsBut are the modifiers that go with the buttons held, but for button b.
func (h *held) modsBut(b int) session.KeyMods {
	var mods session.KeyMods
	for i, with := range h.with {
		if i != b {
			mods |= with
		}
	}
	return mods
}

// mods are all of them.
func (h *held) mods() session.KeyMods { return h.modsBut(-1) }

// record notes the entries Windows took.
func (h *held) record(as []action) {
	for _, a := range as {
		if a.mouse {
			for i, b := range buttons {
				if a.flags&b.down != 0 {
					h.buttons[i] = true
					h.with[i] |= a.mods
				}
				if a.flags&b.up != 0 {
					h.buttons[i], h.with[i] = false, 0
				}
			}
			continue
		}
		k := a.key()
		if a.flags&keyUp != 0 {
			delete(h.keys, k)
			continue
		}
		if h.keys == nil {
			h.keys = make(map[key]bool)
		}
		h.keys[k] = true
	}
}

// releases lets go of everything held: keys, then buttons, in a fixed order.
// The modifiers of a drag come last, for it to end as what it was.
func (h *held) releases() []action {
	last := modPresses(h.mods(), true)
	keys := make([]key, 0, len(h.keys))
	for k := range h.keys {
		if !slices.Contains(last, k.press(true)) {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].unicode != keys[j].unicode {
			return !keys[i].unicode
		}
		return keys[i].code < keys[j].code
	})
	var out []action
	for _, k := range keys {
		out = append(out, k.press(true))
	}
	for i, b := range buttons {
		if h.buttons[i] {
			out = append(out, action{mouse: true, flags: b.up})
		}
	}
	return append(out, last...)
}

// textKeys is the keys that type s. Line breaks (CR, LF or CR LF) are
// Enter, tab is Tab and backspace is Backspace, as the X11 host types them;
// other control characters are not typed; everything else is its UTF-16
// units, both halves of a surrogate pair. Text longer than maxTextRunes is
// refused whole.
func textKeys(s string) ([]key, error) {
	if n := utf8.RuneCountInString(s); n > maxTextRunes {
		return nil, fmt.Errorf("winscreen: %d characters in one key event, at most %d", n, maxTextRunes)
	}
	var out []key
	for i, r := range s {
		switch {
		case r == '\n' && i > 0 && s[i-1] == '\r':
			// The LF of CR LF: Enter was pressed for the CR.
		case r == '\r' || r == '\n':
			out = append(out, key{code: vkReturn})
		case r == '\t':
			out = append(out, key{code: vkTab})
		case r == '\b':
			out = append(out, key{code: vkBack})
		case r < 0x20 || r >= 0x7f && r < 0xa0:
			// Other C0 and C1 controls and DEL.
		default:
			if hi, lo := utf16.EncodeRune(r); hi != utf8.RuneError {
				out = append(out, key{unicode: true, code: uint16(hi)}, key{unicode: true, code: uint16(lo)})
			} else {
				out = append(out, key{unicode: true, code: uint16(r)})
			}
		}
	}
	return out, nil
}

// eventKeys is the keys of a key event, which has a Text or a Key.
func eventKeys(ev session.InputEvent) ([]key, error) {
	if ev.Key == "" {
		return textKeys(ev.Text)
	}
	k, err := namedKey(ev.Key)
	return []key{k}, err
}

// planLocked is the entries one viewer event becomes, given what is held.
func (c *controller) planLocked(ev session.InputEvent) ([]action, error) {
	switch ev.Kind {
	case "pointer":
		return planPointer(ev, c.frameW, c.frameH, c.desk, &c.held)
	case "key":
		if err := session.CheckKey(ev); err != nil {
			return nil, err
		}
		if ev.Mods != 0 {
			return planShortcut(ev, c.sign, &c.held)
		}
		return planKey(ev, &c.held)
	}
	return nil, fmt.Errorf("winscreen: unknown input kind %q", ev.Kind)
}

func planPointer(ev session.InputEvent, frameW, frameH int, desk func() (screen, error), h *held) ([]action, error) {
	if err := session.CheckMods(ev); err != nil {
		return nil, err
	}
	switch ev.Action {
	case "scroll":
		// The wheel turns where the pointer is. A viewer's DY < 0 is up,
		// which is the wheel turned forward, a positive delta; DX > 0 is
		// right, a positive tilt.
		step := wheelDelta
		if ev.Fine {
			step = 1
		}
		most := maxScrollSteps * wheelDelta / step
		var out []action
		if dy := min(max(ev.DY, -most), most); dy != 0 {
			out = append(out, action{mouse: true, flags: mouseWheel, data: int32(-dy * step)})
		}
		if dx := min(max(ev.DX, -most), most); dx != 0 {
			out = append(out, action{mouse: true, flags: mouseHWheel, data: int32(dx * step)})
		}
		if len(out) == 0 {
			return nil, nil
		}
		return h.around(ev.Mods, out...), nil
	case "move", "down", "up", "click":
	default:
		return nil, fmt.Errorf("winscreen: unknown pointer action %q", ev.Action)
	}
	s, err := desk()
	if err != nil {
		return nil, err
	}
	b := 0
	if ev.Action != "move" {
		if b, err = button(ev.Button, s.swap); err != nil {
			return nil, err
		}
	}
	x, y, err := pointerTarget(ev, frameW, frameH, s)
	if err != nil {
		return nil, err
	}
	move := action{mouse: true, x: x, y: y, flags: mouseMove | mouseAbsolute | mouseVirtualDesk}
	if ev.Action == "move" {
		return []action{move}, nil
	}
	// A press adds the modifiers that are not down for another button, and a
	// lift lets go of those that no other button needs.
	out := modPresses(ev.Mods&^h.mods(), false)
	lifts := modPresses((ev.Mods|h.with[b])&^h.modsBut(b), true)
	switch ev.Action {
	case "down":
		move.flags |= buttons[b].down
		move.mods = ev.Mods
		return append(out, move), nil
	case "up":
		move.flags |= buttons[b].up
		return append([]action{move}, lifts...), nil
	}
	move.flags |= buttons[b].down
	return append(append(out, move, action{mouse: true, flags: buttons[b].up}), lifts...), nil
}

func planKey(ev session.InputEvent, h *held) ([]action, error) {
	keys, err := eventKeys(ev)
	if err != nil {
		return nil, err
	}
	var out []action
	switch ev.Action {
	case "", "click":
		for _, k := range keys {
			out = append(out, k.press(false), k.press(true))
		}
	case "down":
		pressed := make(map[key]bool)
		for _, k := range keys {
			if ev.Key == "" && h.keys[k] || pressed[k] {
				continue
			}
			if !h.keys[k] {
				pressed[k] = true
			}
			out = append(out, k.press(false))
		}
		if len(h.keys)-len(h.mods().All())+len(pressed) > maxHeldKeys {
			return nil, fmt.Errorf("winscreen: more than %d keys held", maxHeldKeys)
		}
	case "up":
		released := make(map[key]bool)
		for _, k := range keys {
			if h.keys[k] && !released[k] {
				released[k] = true
				out = append(out, k.press(true))
			}
		}
	}
	return out, nil
}

// controller applies viewer input through send, one SendInput call per
// event, and lets go of what it holds on release and close. desk reports
// the desktop as it is now; send returns how many entries Windows took.
type controller struct {
	mu             sync.Mutex
	frameW, frameH int
	desk           func() (screen, error)
	sign           signKey // nil when nobody can tell where a sign is
	send           func([]action) (int, error)
	held           held
	closed         bool
}

func newController(frameW, frameH int, desk func() (screen, error), send func([]action) (int, error)) (*controller, error) {
	if frameW < 1 || frameH < 1 || frameW > maxScreenSide || frameH > maxScreenSide {
		return nil, fmt.Errorf("winscreen: picture %dx%d", frameW, frameH)
	}
	return &controller{frameW: frameW, frameH: frameH, desk: desk, send: send}, nil
}

func (c *controller) inject(ev session.InputEvent) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errClosed
	}
	as, err := c.planLocked(ev)
	if err != nil {
		return err
	}
	err = c.sendLocked(as)
	if err != nil && ev.Mods != 0 {
		c.undoLocked(as)
	}
	return err
}

// sendLocked sends as and records what Windows took. Taking fewer than all
// is an error: SendInput says no more than that when the secure desktop or
// a window of higher integrity is in front.
func (c *controller) sendLocked(as []action) error {
	if len(as) == 0 {
		return nil
	}
	n, err := c.send(as)
	n = min(max(n, 0), len(as))
	c.held.record(as[:n])
	if err != nil {
		return err
	}
	if n < len(as) {
		return fmt.Errorf("winscreen: Windows took %d of %d input entries", n, len(as))
	}
	return nil
}

// releaseAll lets go of every key and button held, and keeps accepting
// input: for a viewer whose control was taken away.
func (c *controller) releaseAll() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sendLocked(c.held.releases())
}

// close refuses input from then on and lets go of everything held. What
// Windows does not take (the secure desktop in front) stays held, for a
// later releaseAll or close to send again; with nothing held they send
// nothing.
func (c *controller) close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return c.sendLocked(c.held.releases())
}
