//go:build linux

package main

import (
	"io"
	"os"
	"testing"
	"time"

	"fintex.au/mnet/internal/session"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// typeAndObserveX11Text types one viewer text event through the production
// headless injector and decodes what a focused client receives: keycode plus
// Shift state against the server's keyboard map after the text.
func typeAndObserveX11Text(t *testing.T, text string) []xproto.Keysym {
	t.Helper()
	if os.Getenv("MNET_X11_CLEANUP_TEST") != "1" {
		t.Skip("requires explicitly disposable X display")
	}
	t.Setenv("MNET_TEXT_MODE", "keysym")
	observer, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	setup := xproto.Setup(observer)
	screen := setup.DefaultScreen(observer)
	window, err := xproto.NewWindowId(observer)
	if err != nil {
		t.Fatal(err)
	}
	if err = xproto.CreateWindowChecked(observer, screen.RootDepth, window, screen.Root, 0, 0, 64, 64, 0, xproto.WindowClassInputOutput, screen.RootVisual, xproto.CwEventMask, []uint32{xproto.EventMaskKeyPress}).Check(); err != nil {
		t.Fatal(err)
	}
	defer xproto.DestroyWindow(observer, window)
	if err = xproto.MapWindowChecked(observer, window).Check(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		attributes, err := xproto.GetWindowAttributes(observer, window).Reply()
		if err != nil {
			t.Fatal(err)
		}
		if attributes.MapState == xproto.MapStateViewable {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("observer window never became viewable")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err = xproto.SetInputFocusChecked(observer, xproto.InputFocusPointerRoot, window, xproto.TimeCurrentTime).Check(); err != nil {
		t.Fatal(err)
	}
	inject, err := newInjector()
	if err != nil {
		t.Fatal(err)
	}
	defer inject.(io.Closer).Close()
	keyboard := func() *xproto.GetKeyboardMappingReply {
		mapping, err := xproto.GetKeyboardMapping(observer, setup.MinKeycode, byte(setup.MaxKeycode-setup.MinKeycode+1)).Reply()
		if err != nil {
			t.Fatal(err)
		}
		return mapping
	}
	symbol := func(mapping *xproto.GetKeyboardMappingReply, code xproto.Keycode, level int) xproto.Keysym {
		return mapping.Keysyms[int(code-setup.MinKeycode)*int(mapping.KeysymsPerKeycode)+level]
	}
	before := keyboard()
	if err = inject.Inject(session.InputEvent{Kind: "key", Text: text}); err != nil {
		t.Fatalf("typing %q: %v", text, err)
	}
	type press struct {
		code  xproto.Keycode
		shift bool
	}
	var presses []press
	want := len([]rune(text))
	deadline = time.Now().Add(3 * time.Second)
	for len(presses) < want && time.Now().Before(deadline) {
		event, eventErr := observer.PollForEvent()
		if eventErr != nil {
			t.Fatal(eventErr)
		}
		if event == nil {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		key, ok := event.(xproto.KeyPressEvent)
		if !ok {
			continue
		}
		if held := symbol(before, key.Detail, 0); held == 0xffe1 || held == 0xffe2 {
			continue // Shift itself
		}
		presses = append(presses, press{key.Detail, key.State&xproto.ModMaskShift != 0})
	}
	// Unmapped symbols may have been bound to a spare keycode while typing.
	after := keyboard()
	var got []xproto.Keysym
	for _, p := range presses {
		level := 0
		if p.shift {
			level = 1
		}
		got = append(got, symbol(after, p.code, level))
	}
	pointer, err := xproto.QueryPointer(observer, screen.Root).Reply()
	if err != nil {
		t.Fatal(err)
	}
	if pointer.Mask&xproto.ModMaskShift != 0 {
		t.Fatal("Shift left held after typing")
	}
	return got
}

func requireX11Symbols(t *testing.T, text string, got, want []xproto.Keysym) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%q arrived as %d symbols %#x, want %d %#x", text, len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("symbol %d of %q arrived as keysym %#x, want %#x (all: %#x)", i, text, got[i], want[i], got)
		}
	}
}

// A character outside the current layout is typed from a spare keycode bound
// to it. That binding must not fail the whole text.
func TestX11HeadlessTextTypesCharacterOutsideLayout(t *testing.T) {
	for _, r := range []rune{'é', '雪'} {
		got := typeAndObserveX11Text(t, "a"+string(r)+"b")
		requireX11Symbols(t, string(r), got, []xproto.Keysym{'a', keysymForRune(r), 'b'})
	}
}

// A keycode alone selects the unshifted symbol of its key, so a symbol on the
// shifted level needs Shift held around it.
func TestX11HeadlessTextKeepsShiftedCharacters(t *testing.T) {
	const text = "Hi, World! 2+2=4?"
	var want []xproto.Keysym
	for _, r := range text {
		want = append(want, keysymForRune(r))
	}
	requireX11Symbols(t, text, typeAndObserveX11Text(t, text), want)
}

// A line break or tab is the Return or Tab key, not a control-character
// keysym bound to a spare keycode.
func TestX11HeadlessTextUsesReturnAndTabKeys(t *testing.T) {
	const text = "a\n\tb"
	requireX11Symbols(t, text, typeAndObserveX11Text(t, text), []xproto.Keysym{'a', 0xff0d, 0xff09, 'b'})
}

// The spare keycode an injector binds belongs to its session. Leaving it
// bound after Close costs the host one spare keycode per session until none
// is left and out-of-layout text can no longer be typed at all.
func TestX11HeadlessTextReturnsSpareKeycodeOnClose(t *testing.T) {
	if os.Getenv("MNET_X11_CLEANUP_TEST") != "1" {
		t.Skip("requires explicitly disposable X display")
	}
	t.Setenv("MNET_TEXT_MODE", "keysym")
	observer, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	setup := xproto.Setup(observer)
	spare := func() int {
		mapping, err := xproto.GetKeyboardMapping(observer, setup.MinKeycode, byte(setup.MaxKeycode-setup.MinKeycode+1)).Reply()
		if err != nil {
			t.Fatal(err)
		}
		per, free := int(mapping.KeysymsPerKeycode), 0
		for code := 0; code < len(mapping.Keysyms)/per; code++ {
			empty := true
			for _, sym := range mapping.Keysyms[code*per : (code+1)*per] {
				empty = empty && sym == 0
			}
			if empty {
				free++
			}
		}
		return free
	}
	before := spare()
	if before == 0 {
		t.Skip("display has no spare keycode")
	}
	// More sessions than spare keycodes, each typing a symbol no layout has.
	for session_ := 0; session_ <= before; session_++ {
		inject, err := newInjector()
		if err != nil {
			t.Fatal(err)
		}
		err = inject.Inject(session.InputEvent{Kind: "key", Text: string(rune(0x4e00 + session_))})
		if closeErr := inject.(io.Closer).Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil {
			t.Fatalf("session %d of %d could not type out-of-layout text: %v", session_+1, before+1, err)
		}
	}
	if after := spare(); after != before {
		t.Fatalf("spare keycodes: %d before, %d after closed sessions", before, after)
	}
}
