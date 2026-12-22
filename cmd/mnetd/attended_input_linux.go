//go:build linux

package main

import (
	"errors"
	"slices"
	"unicode"
	"unicode/utf8"

	"fintex.au/mnet/internal/session"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

// Attended text never invokes legacy clipboard/global-remapping behavior.
// It supports only bounded characters already available at level 0/Shift in
// the current base X keyboard group, and the named keys. Unsupported text is
// refused before typing, and leaves the grant as it is.
// This is logical text, not a Shared Desk physical-key protocol.
type attendedX11Injector struct{ host *x11Host }
type attendedStroke struct {
	key    byte
	shift  bool
	letter bool // Shift and Caps Lock both turn it into its capital, together not
}

func newAttendedX11Injector() (session.Injector, error) {
	input, err := newX11Injector()
	if err != nil {
		return nil, err
	}
	host := input.(*x11Host)
	screen := xproto.Setup(host.conn).DefaultScreen(host.conn)
	host.root = screen.Root
	host.w, host.h = int(screen.WidthInPixels), int(screen.HeightInPixels)
	host.scale = capScale(host.w, host.h)
	return &attendedX11Injector{host: host}, nil
}

// CheckCaptureGeometry takes the size of the captured screen, not of its
// pictures.
func (i *attendedX11Injector) CheckCaptureGeometry(width, height int) error {
	if width != i.host.w || height != i.host.h {
		return errors.New("attended input/capture geometry differs")
	}
	return nil
}

func (i *attendedX11Injector) Close() error { return i.host.Close() }
func (i *attendedX11Injector) Inject(session.InputEvent) error {
	return errors.New("attended input requires current authorization")
}
func (i *attendedX11Injector) InjectAuthorized(ev session.InputEvent, live func() bool) error {
	if live == nil || !live() {
		return errors.New("retired attended input")
	}
	if ev.Kind == "pointer" {
		switch ev.Action {
		case "move", "down", "up", "click":
			// On a video, x11VideoTarget refuses a press outside it and holds a
			// move or release at its edge.
			w, h := i.host.Geometry()
			if vw, _ := i.host.shownVideo(); vw == 0 && (ev.X < 0 || ev.Y < 0 || ev.X >= w || ev.Y >= h) {
				return errors.New("attended pointer outside frame")
			}
			if ev.Action != "move" && ev.Button != "left" && ev.Button != "right" && ev.Button != "middle" {
				return errors.New("unsupported attended pointer button")
			}
		case "scroll":
			turns := wheelTurns(ev)
			if len(turns) == 0 {
				return errors.New("empty attended scroll")
			}
			x := i.host
			x.inputMu.Lock()
			defer x.inputMu.Unlock()
			if x.closed.Load() {
				return errors.New("attended injector retired")
			}
			for _, button := range turns {
				// X does not tell of buttons 6 and 7, the wheel sideways.
				state, err := xproto.QueryPointer(x.conn, x.root).Reply()
				if err != nil {
					return errors.New("attended pointer state unavailable")
				}
				if button <= 5 && state.Mask&(uint16(1)<<uint(button+7)) != 0 {
					return errPreheld
				}
				if !live() {
					return errors.New("retired attended scroll")
				}
				if err := errors.Join(x.press(button), x.lift(x.conn, button)); err != nil {
					return err
				}
			}
			return nil
		default:
			return errors.New("unsupported attended pointer action")
		}
		return i.host.Inject(ev)
	}
	if ev.Kind != "key" {
		return errors.New("unsupported attended input kind")
	}
	x := i.host
	x.inputMu.Lock()
	defer x.inputMu.Unlock()
	if x.conn == nil || x.closed.Load() {
		return errors.New("attended injector unavailable")
	}
	if ev.Key != "" && ev.Text != "" {
		return inputRefused("a key event with both text and a key")
	}
	if ev.Key != "" && ev.Action == "up" {
		return x.namedKey(ev.Key, "up")
	}
	if len(ev.Text) > 4096 || !utf8.ValidString(ev.Text) || utf8.RuneCountInString(ev.Text) > 1024 {
		return inputRefused("attended text exceeds supported bounds")
	}
	var wanted [][]xproto.Keysym // for each stroke, the symbols that will do
	for _, r := range ev.Text {
		switch {
		case r == '\n':
			wanted = append(wanted, []xproto.Keysym{0xff0d})
		case r == '\t':
			wanted = append(wanted, []xproto.Keysym{0xff09})
		case r >= 0xa0 && r <= 0xff:
			// Layouts name the letters of Latin-1 the old way.
			wanted = append(wanted, []xproto.Keysym{xproto.Keysym(r), keysymForRune(r)})
		default:
			wanted = append(wanted, []xproto.Keysym{keysymForRune(r)})
		}
	}
	if ev.Key != "" {
		sym, known := keyNamed(ev.Key)
		if !known || ev.Action != "" && ev.Action != "down" {
			return inputRefused("unknown key or key action")
		}
		wanted = append(wanted, []xproto.Keysym{sym})
	}
	setup := xproto.Setup(x.conn)
	mapping, err := xproto.GetKeyboardMapping(x.conn, setup.MinKeycode, byte(setup.MaxKeycode-setup.MinKeycode+1)).Reply()
	if err != nil {
		return errors.New("attended keyboard map unavailable")
	}
	per := int(mapping.KeysymsPerKeycode)
	shift := keycodeFor(x.conn, 0xffe1)
	if shift == 0 {
		return errors.New("attended Shift unavailable")
	}
	numLock, err := x.modifierOf(0xff7f)
	if err != nil {
		return errors.New("attended keyboard modifiers unavailable")
	}
	capsLock, err := x.modifierOf(0xffe5)
	if err != nil {
		return errors.New("attended keyboard modifiers unavailable")
	}
	strokes := make([]attendedStroke, 0, len(wanted))
	for _, syms := range wanted {
		found := false
		for level := 0; level < 2 && !found; level++ {
			if level >= per {
				continue
			}
			for code := int(setup.MinKeycode); code <= int(setup.MaxKeycode); code++ {
				at := (code - int(setup.MinKeycode)) * per
				if slices.Contains(syms, mapping.Keysyms[at+level]) {
					letter := per > 1 && letterPair(mapping.Keysyms[at], mapping.Keysyms[at+1])
					strokes = append(strokes, attendedStroke{byte(code), level == 1, letter})
					found = true
					break
				}
			}
		}
		if !found {
			return inputRefused("attended text unavailable in current keyboard layout; no remapping performed")
		}
	}
	root := setup.DefaultScreen(x.conn).Root
	for _, stroke := range strokes {
		if !live() {
			return errors.New("retired attended text")
		}
		// Do not turn text into Ctrl/Alt/Super shortcuts or mutate local modifier
		// state. Group state also changes keysym meaning, so refuse it here. Num
		// Lock changes no key that is typed here, and Caps Lock only letters.
		pointer, err := xproto.QueryPointer(x.conn, root).Reply()
		if err != nil {
			return errors.New("attended keyboard state unavailable")
		}
		if pointer.Mask&(255|0x6000)&^(numLock|capsLock) != 0 {
			return inputRefused("attended text requires unmodified local keyboard state")
		}
		if stroke.letter && pointer.Mask&capsLock != 0 {
			stroke.shift = !stroke.shift
		}
		if !live() {
			return errors.New("retired attended text")
		}
		keys, keyErr := xproto.QueryKeymap(x.conn).Reply()
		if keyErr != nil {
			return errors.New("attended keyboard state unavailable")
		}
		if keys.Keys[stroke.key/8]&(1<<uint(stroke.key%8)) != 0 {
			return inputRefused("preheld attended text key refused")
		}
		if !live() {
			return errors.New("retired attended text")
		}
		if ev.Action == "down" && ev.Key != "" {
			return x.pressKey(ev.Key, stroke.key)
		}
		heldShift := false
		if stroke.shift {
			if err = xtest.FakeInputChecked(x.conn, xproto.KeyPress, shift, 0, root, 0, 0, 0).Check(); err != nil {
				return err
			}
			heldShift = true
		}
		// Always attempt paired releases, even when owner cancellation or a request
		// error intervenes. Only this one stroke is in flight between liveness checks.
		attempted := live()
		if attempted {
			err = xtest.FakeInputChecked(x.conn, xproto.KeyPress, stroke.key, 0, root, 0, 0, 0).Check()
		}
		var releaseErr error
		if attempted {
			releaseErr = xtest.FakeInputChecked(x.conn, xproto.KeyRelease, stroke.key, 0, root, 0, 0, 0).Check()
		}
		if heldShift {
			releaseErr = errors.Join(releaseErr, xtest.FakeInputChecked(x.conn, xproto.KeyRelease, shift, 0, root, 0, 0, 0).Check())
		}
		if err != nil || releaseErr != nil {
			return errors.Join(err, releaseErr)
		}
	}
	return nil
}

// modifierOf is the modifier that a lock's key turns on, or 0. A Lock that is
// not Caps Lock, such as Shift Lock, is not taken for it.
func (x *x11Host) modifierOf(sym xproto.Keysym) (uint16, error) {
	code := keycodeFor(x.conn, sym)
	if code == 0 {
		return 0, nil
	}
	modifiers, err := xproto.GetModifierMapping(x.conn).Reply()
	if err != nil {
		return 0, err
	}
	at := slices.Index(modifiers.Keycodes, xproto.Keycode(code))
	if at < 0 {
		return 0, nil
	}
	return 1 << (at / int(modifiers.KeycodesPerModifier)), nil
}

// letterPair reports whether a key's two symbols are a letter and its capital.
func letterPair(plain, shifted xproto.Keysym) bool {
	letter := func(sym xproto.Keysym) rune {
		if sym >= 0x01000000 {
			sym -= 0x01000000
		} else if sym > 0xff {
			return 0
		}
		return rune(sym)
	}
	small, capital := letter(plain), letter(shifted)
	return small != 0 && small != capital && unicode.ToUpper(small) == capital
}
