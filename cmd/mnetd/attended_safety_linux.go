//go:build linux

package main

import (
	"errors"
	"fmt"
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// stopShortcut is a chord that ends a session at the computer that is shared.
type stopShortcut struct {
	name      string
	sym       xproto.Keysym
	modifiers uint16
	// everyKey passes it only where no key of its modifiers, on the left or on
	// the right, changes the layout, not even one that has become a layout key
	// and is no modifier any more.
	everyKey bool
}

// attendedStops are the shortcuts in the order in which they are tried. The
// later ones are for people who change the layout with two of Ctrl, Alt and
// Shift, which rules out the first. Each has only one of the three, so that a
// viewer who holds another one down, in a drag, cannot make a change of layout
// of it. None of the later ones has a function key: with the viewer's Alt
// beside a Ctrl that would be a change to a text console. And they have a
// second modifier beside Win, since a desktop that opens its overview with Win
// alone keeps the key after it from every other program.
var attendedStops = []stopShortcut{
	{name: "Ctrl+Alt+Shift+F12", sym: 0xffc9, modifiers: xproto.ModMaskControl | xproto.ModMask1 | xproto.ModMaskShift},
	{name: "Ctrl+Win+Delete", sym: 0xffff, modifiers: xproto.ModMaskControl | xproto.ModMask4},
	{name: "Alt+Win+Delete", sym: 0xffff, modifiers: xproto.ModMask1 | xproto.ModMask4},
	{name: "Shift+Win+Delete", sym: 0xffff, modifiers: xproto.ModMaskShift | xproto.ModMask4},
}

const attendedInputOwnerAtom = "_MNET_NATIVE_INPUT_OWNER_V1"

type x11AttendedSafety struct {
	conn        *xgb.Conn
	window      xproto.Window
	shortcut    stopShortcut
	key         xproto.Keycode
	roots       []xproto.Window
	closeErr    error
	stopped     chan struct{}
	done        chan struct{}
	once        sync.Once
	closing     atomic.Bool
	interrupted atomic.Bool
}

func (s *x11AttendedSafety) Stopped() <-chan struct{} { return s.stopped }
func (s *x11AttendedSafety) Shortcut() string         { return s.shortcut.name }
func (s *x11AttendedSafety) Close() error {
	s.once.Do(func() { s.closing.Store(true); s.closeErr = s.release(); s.conn.Close() })
	<-s.done
	return s.closeErr
}

// XGB Close queues shutdown, so waiting for our event loop alone is not proof
// that the server processed disconnect. Explicit checked release joins the
// server-side resources before a new attended slot may be admitted.
func (s *x11AttendedSafety) release() error {
	var first error
	check := func(err error) {
		if first == nil {
			first = err
		}
	}
	check(xproto.UngrabKeyboardChecked(s.conn, xproto.TimeCurrentTime).Check())
	for _, root := range s.roots {
		for extra := uint16(0); extra < 256; extra++ {
			if extra&s.shortcut.modifiers == 0 {
				check(xproto.UngrabKeyChecked(s.conn, s.key, root, s.shortcut.modifiers|extra).Check())
			}
		}
	}
	// Destroying our own window cannot clear a different process's new owner.
	check(xproto.DestroyWindowChecked(s.conn, s.window).Check())
	return first
}

func newAttendedSafety() (attendedSafety, error) { return newNativeInputSafety(attendedStops, nil) }

// newNativeInputSafety reserves the first of the shortcuts that works with every
// key of its modifiers, or else one that works with some of them, and says
// so in its name. It holds that one for as long as it is what it was taken
// as: when a new map changes that the session ends, and no other shortcut takes
// its place unseen.
func newNativeInputSafety(shortcuts []stopShortcut, mappingStillExact func(*xgb.Conn) bool) (attendedSafety, error) {
	if onWayland() {
		return nil, errors.New("attended safety requires X11")
	}
	conn, err := xgb.NewConn()
	if err != nil {
		return nil, errors.New("local stop connection unavailable")
	}
	success := false
	defer func() {
		if !success {
			conn.Close()
		}
	}()
	setup := xproto.Setup(conn)
	root := setup.DefaultScreen(conn).Root
	var shortcut stopShortcut
	var key byte
	var names, where []string
	for _, shortcut = range shortcuts {
		shortcut.everyKey = true
		if key, _ = shortcut.keyOn(conn); key != 0 {
			break
		}
	}
	if key == 0 {
		// The first comes last here: it takes three modifiers, and with a key
		// among them that changes the layout few orders of its keys are left.
		for _, shortcut = range slices.Concat(shortcuts[1:], shortcuts[:1]) {
			var without []string
			if key, without = shortcut.keyOn(conn); key != 0 {
				shortcut.name += " (if that fails, with the keys of the other side)"
				break
			}
			names = append(names, shortcut.name)
			for _, keyboard := range without {
				if keyboard = strconv.Quote(keyboard); !slices.Contains(where, keyboard) {
					where = append(where, keyboard)
				}
			}
		}
	}
	if key == 0 {
		on := "this computer"
		if len(where) > 0 {
			on = "the keyboard " + strings.Join(where, " and ")
		}
		return nil, fmt.Errorf("no stop shortcut works with the layouts of %s (%s). Two of Ctrl, Alt and Shift change the layout together, or one of the keys is missing. Let other keys change the layout, such as Win+Space, then connect again", on, strings.Join(names, ", "))
	}
	atomReply, err := xproto.InternAtom(conn, false, uint16(len(attendedInputOwnerAtom)), attendedInputOwnerAtom).Reply()
	if err != nil {
		return nil, errors.New("input owner unavailable")
	}
	window, err := xproto.NewWindowId(conn)
	if err != nil {
		return nil, errors.New("input owner window unavailable")
	}
	if err = xproto.CreateWindowChecked(conn, 0, window, root, 0, 0, 1, 1, 0, xproto.WindowClassInputOnly, 0, 0, nil).Check(); err != nil {
		return nil, errors.New("input owner window unavailable")
	}
	// A short X-server critical section makes selection acquisition atomic across
	// cooperating processes. No dialog, network or backend operation occurs here.
	s := &x11AttendedSafety{conn: conn, window: window, shortcut: shortcut, key: xproto.Keycode(key), stopped: make(chan struct{}), done: make(chan struct{})}
	for _, screen := range setup.Roots {
		s.roots = append(s.roots, screen.Root)
	}
	defer func() {
		if !success {
			_ = s.release()
		}
	}()
	if err = xproto.GrabServerChecked(conn).Check(); err != nil {
		return nil, errors.New("input ownership unavailable")
	}
	owner, ownerErr := xproto.GetSelectionOwner(conn, atomReply.Atom).Reply()
	if ownerErr != nil || owner.Owner != 0 {
		xproto.UngrabServer(conn)
		conn.Sync()
		return nil, errors.New("another Mnet input tool owns this desktop")
	}
	err = xproto.SetSelectionOwnerChecked(conn, window, atomReply.Atom, xproto.TimeCurrentTime).Check()
	xproto.UngrabServer(conn)
	conn.Sync()
	if err != nil {
		return nil, errors.New("input ownership unavailable")
	}
	// Reserve every unrelated modifier combination so Caps/Num/other lock state
	// cannot bypass the shortcut. Any conflict refuses the whole mode; checked
	// release rolls back partial grabs and ownership before closing conn.
	for extra := uint16(0); extra < 256; extra++ {
		if extra&shortcut.modifiers != 0 {
			continue
		}
		for _, screen := range setup.Roots {
			if err = xproto.GrabKeyChecked(conn, false, screen.Root, shortcut.modifiers|extra, xproto.Keycode(key), xproto.GrabModeAsync, xproto.GrabModeAsync).Check(); err != nil {
				return nil, fmt.Errorf("another program has the stop shortcut %s. Take it away there, or end that program, then connect again", shortcut.name)
			}
		}
	}
	go func() {
		defer close(s.done)
		defer close(s.stopped)
		for {
			event, err := conn.WaitForEvent()
			if err != nil || event == nil {
				if !s.closing.Load() {
					s.interrupted.Store(true)
				}
				return
			}
			switch e := event.(type) {
			case xproto.KeyPressEvent:
				if e.Detail == xproto.Keycode(key) && e.State&shortcut.modifiers == shortcut.modifiers {
					s.interrupted.Store(true)
					return
				}
			case xproto.SelectionClearEvent:
				s.interrupted.Store(true)
				return // Losing the shared owner is terminal, never silently reclaimed.
			case xproto.MappingNotifyEvent:
				// The server says this too each time that input changes from one
				// keyboard to another, as when a viewer types after the person at
				// the computer: XTEST has a keyboard of its own. What matters is
				// that the reserved shortcut is still where it is grabbed.
				if shortcut.stillOn(conn, key) && (mappingStillExact == nil || mappingStillExact(conn)) {
					continue
				}
				s.interrupted.Store(true)
				return
			}
		}
	}()
	success = true
	return s, nil
}

// keyOn is the key of the stop shortcut, or 0 where a person could not press
// it. It looks at each keyboard by itself, and at both of its maps:
// the core requests tell of the keyboard that was used last, which can become
// another one between two of them. The shortcut has to be there on all of
// them, since any can be the one that a person reaches for. One that is
// switched off, or that types elsewhere, is not looked at: it can stop nothing
// and would keep an old map for ever. When it comes back and is used, the
// server tells of a new map.
//
// without names the keyboards that it is not on, unless that is all of them.
//
// Refuse ambiguous/custom modifier layouts rather than advertising a shortcut
// whose printed keys cannot produce our checked mask. A later map in which it
// is another key, or none, terminates the session and requires a fresh
// registration.
func (s stopShortcut) keyOn(c *xgb.Conn) (key byte, without []string) {
	major, keyboards, err := xInputKeyboards(c)
	if err != nil {
		return 0, nil
	}
	keyboards = slices.DeleteFunc(keyboards, func(k xInputDevice) bool { return k.master || !k.inUse })
	if len(keyboards) == 0 {
		keyboards = []xInputDevice{{}} // the only one there is
	}
	for _, keyboard := range keyboards {
		one := byte(0)
		mapping, err := keymapOf(c, major, keyboard.id)
		if err == nil {
			var modifiers *xproto.GetModifierMappingReply
			if modifiers, err = modmapOf(c, major, keyboard.id); err == nil {
				one = s.keyIn(mapping, modifiers, xproto.Setup(c).MinKeycode)
			}
		}
		if one == 0 || key != 0 && one != key {
			without = append(without, keyboard.name)
			continue
		}
		key = one
	}
	switch len(without) {
	case 0:
		return key, nil
	case len(keyboards):
		return 0, nil
	}
	return 0, without
}

func (s stopShortcut) keyIn(mapping *xproto.GetKeyboardMappingReply, modifiers *xproto.GetModifierMappingReply, first xproto.Keycode) byte {
	symsOf := func(code xproto.Keycode) []xproto.Keysym {
		at, per := int(code)-int(first), int(mapping.KeysymsPerKeycode)
		if at < 0 || per == 0 || (at+1)*per > len(mapping.Keysyms) {
			return nil
		}
		return mapping.Keysyms[at*per : (at+1)*per]
	}
	// The key that is s.sym by itself. A layout can have the symbol on a deep
	// level of a letter too, which does not count. Where two keys are it, only
	// one of them could be reserved, and the person may press the other.
	key := xproto.Keycode(0)
	for code := int(first); code <= 255; code++ {
		if all := symsOf(xproto.Keycode(code)); len(all) > 0 && all[0] == s.sym {
			if key != 0 {
				return 0
			}
			key = xproto.Keycode(code)
		}
	}
	if key == 0 || slices.Contains(modifiers.Keycodes, key) {
		return 0
	}
	switching, per := uint16(0), int(modifiers.KeycodesPerModifier)
	for slot, syms := range map[int][]xproto.Keysym{0: {0xffe1, 0xffe2}, 2: {0xffe3, 0xffe4}, 3: {0xffe9, 0xffea}, 6: {0xffeb, 0xffec}} {
		found, onlyThis := false, false
		if s.everyKey && s.modifiers>>slot&1 != 0 && slices.ContainsFunc(modifierPlaces[slot], func(code xproto.Keycode) bool {
			all := symsOf(code)
			return len(all) > 0 && switchesLayout(all[0])
		}) {
			return 0
		}
		for _, code := range modifiers.Keycodes[slot*per : (slot+1)*per] {
			if s.everyKey && s.modifiers>>slot&1 != 0 && slices.ContainsFunc(symsOf(code), switchesLayout) {
				return 0
			}
			// Only what the key is by itself counts. The maps of XKB have an Alt
			// with Shift on a keycode that no key has, and it stays in its place
			// when both real ones have become something else.
			if all := symsOf(code); len(all) > 0 && slices.Contains(syms, all[0]) {
				found = true
				onlyThis = onlyThis || !slices.ContainsFunc(all, switchesLayout)
			}
		}
		if !found && s.modifiers>>slot&1 != 0 {
			return 0
		}
		if found && !onlyThis {
			switching |= 1 << slot
		}
	}
	// Where Alt+Shift, Ctrl+Shift or Ctrl+Alt change the layout, X does that
	// with the second key, and does not count it as held. No order of the keys
	// gives a shortcut with both then, and one with either of them is gone for
	// as long as the viewer holds the other.
	//
	// This passes where only the left Alt does it, with the left Shift, say.
	// The right Alt works then, if there is one: on many layouts it is AltGr.
	// And no Alt does while the viewer holds Shift, if that comes first. So this
	// alone is not enough while there is a shortcut that passes everyKey. It
	// also passes a modifier that changes the layout with its own other key, as
	// both Alt keys together can: whichever is pressed first is on.
	if bits.OnesCount16(switching) > 1 && switching&s.modifiers != 0 {
		return 0
	}
	return byte(key)
}

// modifierPlaces are the left and the right key of Shift, Ctrl, Alt and Win, by
// the slot of the modifier: the numbers of the kernel, and 8. A key there that
// is a layout key by itself still says Alt, say, and is pressed as one. Whether
// it is left in the modifier map depends on the version of the keyboard data.
// One that is AltGr is not meant: it says so.
var modifierPlaces = map[int][]xproto.Keycode{0: {50, 62}, 2: {37, 105}, 3: {64, 108}, 6: {133, 134}}

// switchesLayout reports whether a symbol is one of ISO_Group_Latch to
// ISO_Last_Group_Lock, which take another layout into use.
func switchesLayout(sym xproto.Keysym) bool { return sym >= 0xfe06 && sym <= 0xfe0f }

// stillOn reports whether the shortcut is still on the reserved key. A
// map can change while it looks, or a keyboard be unplugged. So what is wrong
// has to be wrong at a second look.
func (s stopShortcut) stillOn(c *xgb.Conn, key byte) bool {
	for range 2 {
		if now, _ := s.keyOn(c); now == key {
			return true
		}
	}
	return false
}

// closeForDeskHandoff joins actual stop-event processing before approving a new
// owner. Deliberate Close cannot erase a shortcut, mapping or ownership loss
// that raced the transfer. Legacy attended callers keep their Close semantics.
func (s *x11AttendedSafety) closeForDeskHandoff() error {
	err := s.Close()
	if s.interrupted.Load() {
		return errors.Join(err, errors.New("desk safety interrupted during handoff"))
	}
	return err
}
func closeDeskSafetyForHandoff(s attendedSafety) error {
	if h, ok := s.(interface{ closeForDeskHandoff() error }); ok {
		return h.closeForDeskHandoff()
	}
	return errors.New("desk safety handoff unavailable")
}
