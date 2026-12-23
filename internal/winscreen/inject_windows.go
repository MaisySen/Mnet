//go:build windows

package winscreen

import (
	"fmt"
	"unsafe"

	"fintex.au/mnet/internal/session"
	"golang.org/x/sys/windows"
)

// INPUT (winuser.h). The union's largest member is MOUSEINPUT, and its
// ULONG_PTR sets the union's alignment: 40 bytes with the union at 8 on
// 64-bit Windows, 28 with it at 4 on 32-bit. A keyboard entry is written
// over the mouse one.
type input struct {
	typ uint32
	mi  mouseInput
}

type mouseInput struct {
	dx, dy    int32
	mouseData uint32
	flags     uint32
	time      uint32
	extraInfo uintptr
}

type keybdInput struct {
	vk, scan  uint16
	flags     uint32
	time      uint32
	extraInfo uintptr
}

const (
	inputMouse    = 0
	inputKeyboard = 1

	mapVKToVSC = 0 // MAPVK_VK_TO_VSC
)

var (
	procSendInput        = user32.NewProc("SendInput")
	procMapVirtualKeyExW = user32.NewProc("MapVirtualKeyExW")
	procVkKeyScanExW     = user32.NewProc("VkKeyScanExW")
)

// sendInput is the only way input leaves this package. The tests replace it
// for their whole binary, so that no test types on the computer it runs on.
var sendInput = func(in []input) (int, error) {
	if len(in) == 0 {
		return 0, nil
	}
	if err := procSendInput.Find(); err != nil {
		return 0, err
	}
	r, _, err := procSendInput.Call(uintptr(len(in)), uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0]))
	n := int(uint32(r))
	switch {
	case n == len(in):
		return n, nil
	case !onInputDesktop():
		return n, ErrSecureDesktop
	case n == 0:
		// Windows says no more when a window of higher integrity is in
		// front: the error is often "success".
		return 0, fmt.Errorf("winscreen: Windows refused input (%v); an elevated window may be in front", err)
	}
	return n, nil // the controller reports the entries not taken
}

// currentScreen reports the desktop where input lands. The tests replace it
// so as not to depend on this computer's monitors.
var currentScreen = primaryScreen

// toInputs is the INPUT structures for entries.
func toInputs(as []action) []input {
	out := make([]input, len(as))
	layout := keyboardLayout()
	for i, a := range as {
		if a.mouse {
			out[i] = input{typ: inputMouse, mi: mouseInput{dx: a.x, dy: a.y, mouseData: uint32(a.data), flags: a.flags}}
			continue
		}
		out[i].typ = inputKeyboard
		ki := (*keybdInput)(unsafe.Pointer(&out[i].mi))
		ki.flags = a.flags
		if a.flags&keyUnicode != 0 {
			ki.scan = a.char
			continue
		}
		// Some programs read the scan code rather than the virtual key.
		ki.vk = a.vk
		ki.scan = scanCode(a.vk, layout)
	}
	return out
}

func scanCode(vk uint16, layout uintptr) uint16 {
	if vk == vkSnapshot {
		return 0x37 // Windows names the code of Alt+Print Screen, 0x54
	}
	if procMapVirtualKeyExW.Find() != nil {
		return 0
	}
	r, _, _ := procMapVirtualKeyExW.Call(uintptr(vk), mapVKToVSC, layout)
	return uint16(r)
}

// keyboardLayout is the layout in which the window in front reads its keys:
// every program has its own. The tests replace it, and vkKeyScan.
var keyboardLayout = func() uintptr {
	thread, _ := windows.GetWindowThreadProcessId(windows.GetForegroundWindow(), nil)
	if layout := windows.GetKeyboardLayout(thread); layout != 0 {
		return uintptr(layout)
	}
	return uintptr(windows.GetKeyboardLayout(0)) // this program's own
}

// vkKeyScan is VkKeyScanExW: the virtual key that types char, and in the high
// byte the modifiers it takes. All bits are set when no key does.
var vkKeyScan = func(char uint16, layout uintptr) uint16 {
	if procVkKeyScanExW.Find() != nil {
		return 0xffff
	}
	r, _, _ := procVkKeyScanExW.Call(uintptr(char), layout)
	return uint16(r)
}

// layoutSign is a signKey. A sign that takes more than Shift is no use in a
// shortcut: AltGr would add Ctrl and Alt to it.
func layoutSign(sign rune) (vk uint16, shift bool, err error) {
	const needsShift = 1
	k := vkKeyScan(uint16(sign), keyboardLayout())
	if k>>8&^needsShift != 0 {
		return 0, false, errNoSign(sign)
	}
	return k & 0xff, k>>8 != 0, nil
}

// Injector applies a viewer's mouse and keyboard to this session's desktop
// with SendInput. Pointer coordinates are pixels of the picture the viewer
// sees, mapped onto the primary monitor; "left" is the primary button even
// when the user swapped them. It remembers the buttons and keys it holds
// down; ReleaseAll and Close let go of them, and what Windows refuses to
// let go stays held for the next ReleaseAll or Close.
//
// Windows refuses input to the secure desktop (UAC prompts, the lock screen);
// Inject then returns an error and holds nothing it was refused. It also refuses
// input to windows of a higher integrity level than this program's, and as
// Microsoft documents SendInput does not say that this is why. Do not count on
// an error there.
type Injector struct {
	c *controller
}

var _ session.FineScroller = (*Injector)(nil)

// NewInjector makes an injector for pictures of frameW by frameH pixels,
// the capturer's Geometry. It makes the process DPI aware, and returns
// ErrDPIUnaware if it cannot be.
func NewInjector(frameW, frameH int) (*Injector, error) {
	if err := checkDPIAware(); err != nil {
		return nil, err
	}
	c, err := newController(frameW, frameH,
		func() (screen, error) { return currentScreen() },
		func(as []action) (int, error) { return sendInput(toInputs(as)) })
	if err != nil {
		return nil, err
	}
	c.sign = layoutSign
	return &Injector{c: c}, nil
}

// Inject applies one viewer input event.
func (i *Injector) Inject(ev session.InputEvent) error { return i.c.inject(ev) }

// ScrollsFine is session.FineScroller's: a wheel may turn by less than a
// notch, as a touchpad's does.
func (i *Injector) ScrollsFine() bool { return true }

// ReleaseAll lets go of every key and button the viewer holds, and goes on
// accepting input: for control taken away from a viewer who stays.
func (i *Injector) ReleaseAll() error { return i.c.releaseAll() }

// Close lets go of everything held and refuses input from then on. It is
// safe to call more than once, and while Inject runs.
func (i *Injector) Close() error { return i.c.close() }
