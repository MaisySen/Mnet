//go:build linux

package main

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

const attendedStopKeysym = xproto.Keysym(0xffc9) // F12
const attendedStopModifiers = uint16(xproto.ModMaskControl | xproto.ModMask1 | xproto.ModMaskShift)
const attendedInputOwnerAtom = "_MNET_NATIVE_INPUT_OWNER_V1"

type x11AttendedSafety struct {
	conn        *xgb.Conn
	window      xproto.Window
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
			if extra&attendedStopModifiers == 0 {
				check(xproto.UngrabKeyChecked(s.conn, s.key, root, attendedStopModifiers|extra).Check())
			}
		}
	}
	// Destroying our own window cannot clear a different process's new owner.
	check(xproto.DestroyWindowChecked(s.conn, s.window).Check())
	return first
}

func newAttendedSafety() (attendedSafety, error) { return newNativeInputSafety(nil) }

func newNativeInputSafety(mappingStillExact func(*xgb.Conn) bool) (attendedSafety, error) {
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
	key := attendedStopKey(conn)
	if key == 0 {
		return nil, errors.New("local stop key unavailable: Ctrl+Alt+Shift+F12 cannot be pressed with this keyboard layout, or two of its keys change the layout")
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
	s := &x11AttendedSafety{conn: conn, window: window, key: xproto.Keycode(key), stopped: make(chan struct{}), done: make(chan struct{})}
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
		if extra&attendedStopModifiers != 0 {
			continue
		}
		for _, screen := range setup.Roots {
			if err = xproto.GrabKeyChecked(conn, false, screen.Root, attendedStopModifiers|extra, xproto.Keycode(key), xproto.GrabModeAsync, xproto.GrabModeAsync).Check(); err != nil {
				return nil, errors.New("Ctrl+Alt+Shift+F12 is unavailable; attended hosting refused")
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
				if e.Detail == xproto.Keycode(key) && e.State&attendedStopModifiers == attendedStopModifiers {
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
				if stopStillThere(conn, key) && (mappingStillExact == nil || mappingStillExact(conn)) {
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

// attendedStopKey is the key of the stop shortcut, or 0 where a person could
// not press it. It looks at each keyboard by itself, and at both of its maps:
// the core requests tell of the keyboard that was used last, which can become
// another one between two of them. The shortcut has to be there on all of
// them, since any can be the one that a person reaches for.
//
// Refuse ambiguous/custom modifier layouts rather than advertising a shortcut
// whose printed keys cannot produce our checked mask. A later map in which it
// is another key, or none, terminates the session and requires a fresh
// registration.
func attendedStopKey(c *xgb.Conn) byte {
	major, keyboards, err := xInputKeyboards(c)
	if err != nil {
		return 0
	}
	keyboards = slices.DeleteFunc(keyboards, func(k xInputDevice) bool { return k.master })
	if len(keyboards) == 0 {
		keyboards = []xInputDevice{{}} // the only one there is
	}
	var key byte
	for n, keyboard := range keyboards {
		mapping, err := keymapOf(c, major, keyboard.id)
		if err != nil {
			return 0
		}
		modifiers, err := modmapOf(c, major, keyboard.id)
		if err != nil {
			return 0
		}
		one := attendedStopKeyIn(mapping, modifiers, xproto.Setup(c).MinKeycode)
		if one == 0 || n > 0 && one != key {
			return 0
		}
		key = one
	}
	return key
}

func attendedStopKeyIn(mapping *xproto.GetKeyboardMappingReply, modifiers *xproto.GetModifierMappingReply, first xproto.Keycode) byte {
	symsOf := func(code xproto.Keycode) []xproto.Keysym {
		at, per := int(code)-int(first), int(mapping.KeysymsPerKeycode)
		if at < 0 || per == 0 || (at+1)*per > len(mapping.Keysyms) {
			return nil
		}
		return mapping.Keysyms[at*per : (at+1)*per]
	}
	key := keycodeIn(mapping, first, attendedStopKeysym)
	if key == 0 || symsOf(xproto.Keycode(key))[0] != attendedStopKeysym || slices.Contains(modifiers.Keycodes, xproto.Keycode(key)) {
		return 0
	}
	switching, per := 0, int(modifiers.KeycodesPerModifier)
	for slot, syms := range map[int][]xproto.Keysym{0: {0xffe1, 0xffe2}, 2: {0xffe3, 0xffe4}, 3: {0xffe9, 0xffea}} {
		found, onlyThis := false, false
		for _, code := range modifiers.Keycodes[slot*per : (slot+1)*per] {
			// Only what the key is by itself counts. The maps of XKB have an Alt
			// with Shift on a keycode that no key has, and it stays in its place
			// when both real ones have become something else.
			if all := symsOf(code); len(all) > 0 && slices.Contains(syms, all[0]) {
				found = true
				onlyThis = onlyThis || !slices.ContainsFunc(all, switchesLayout)
			}
		}
		if !found {
			return 0
		}
		if !onlyThis {
			switching++
		}
	}
	// Where Alt+Shift, Ctrl+Shift or Ctrl+Alt change the layout, X does that
	// with the second key, and does not count it as held. No order of the keys
	// gives the shortcut then, and with F12 what is left can be the one that
	// changes to a text console.
	if switching > 1 {
		return 0
	}
	return key
}

// switchesLayout reports whether a symbol is one of ISO_Group_Latch to
// ISO_Last_Group_Lock, which take another layout into use.
func switchesLayout(sym xproto.Keysym) bool { return sym >= 0xfe06 && sym <= 0xfe0f }

// stopStillThere reports whether the shortcut is still on the reserved key. A
// map can change while it looks, or a keyboard be unplugged. So what is wrong
// has to be wrong at a second look.
func stopStillThere(c *xgb.Conn, key byte) bool {
	return attendedStopKey(c) == key || attendedStopKey(c) == key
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
