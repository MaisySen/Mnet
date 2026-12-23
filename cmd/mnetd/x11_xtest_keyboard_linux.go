//go:build linux

package main

import (
	"errors"
	"fmt"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// What XTEST presses comes from a keyboard of its own, which can have another
// layout than the one a person types on: one plugged in later, or one that was
// given its own. The X server's core requests tell of the keyboard that was
// used last, and programs read each key by the layout of the keyboard it comes
// from. So the injector looks its keys up in the map of XTEST's keyboard, and
// whoever asks about a person's keys looks at every keyboard by itself.
//
// Only the XInput extension tells of one keyboard, and xgb has no package for
// it. These are the four requests of its version 1 that are needed here, by
// their numbers in XIproto.h.
const (
	xInputExtension          = "XInputExtension"
	xInputListDevices        = 2
	xInputGetKeyMapping      = 24
	xInputChangeKeyMapping   = 25
	xInputGetModifierMapping = 26

	xInputMasterKeyboard = 1 // the use of a device: IsXKeyboard in XI.h

	xtestKeyboardName = "Virtual core XTEST keyboard"
)

// extensionError is an error of an X extension that xgb has no package for.
type extensionError struct {
	number byte
	seq    uint16
	value  uint32
}

func (e extensionError) SequenceId() uint16 { return e.seq }
func (e extensionError) BadId() uint32      { return e.value }
func (e extensionError) Error() string {
	return fmt.Sprintf("X extension error %d for %d", e.number, e.value)
}

// xgb drops an error that it does not know, and whoever waits for the reply
// waits for ever: for the map of a keyboard that was unplugged just now, for
// one. The numbers of the extensions begin at 128. The packages that xgb has
// put their own in the place of these.
func init() {
	for number := 128; number < 256; number++ {
		if xgb.NewErrorFuncs[number] == nil {
			xgb.NewErrorFuncs[number] = func(buf []byte) xgb.Error {
				return extensionError{buf[1], xgb.Get16(buf[2:]), xgb.Get32(buf[4:])}
			}
		}
	}
}

func xInputSend(c *xgb.Conn, reply bool, major, minor byte, data ...byte) *xgb.Cookie {
	buf := append([]byte{major, minor, 0, 0}, data...)
	xgb.Put16(buf[2:], uint16(len(buf)/4))
	cookie := c.NewCookie(true, reply)
	c.NewRequest(buf, cookie)
	return cookie
}

func xInputRequest(c *xgb.Conn, major, minor byte, data ...byte) ([]byte, error) {
	return xInputSend(c, true, major, minor, data...).Reply()
}

// xInputDevice is a device that has keys.
type xInputDevice struct {
	id     byte
	name   string
	master bool // has no keys of its own, but the map of the one used last
}

// xInputKeyboards lists the devices that have keys. major is 0 without the
// extension.
func xInputKeyboards(c *xgb.Conn) (major byte, keyboards []xInputDevice, err error) {
	extension, err := xproto.QueryExtension(c, uint16(len(xInputExtension)), xInputExtension).Reply()
	if err != nil || !extension.Present {
		return 0, nil, err
	}
	reply, err := xInputRequest(c, extension.MajorOpcode, xInputListDevices)
	if err != nil {
		return 0, nil, err
	}
	// Eight bytes for each device, then a list of classes for each, then a
	// name for each. The lengths come from the server, and are not believed.
	malformed := errors.New("list of input devices malformed")
	devices := int(reply[8])
	at := 32 + 8*devices
	if len(reply) < at {
		return 0, nil, malformed
	}
	keys := make([]bool, devices)
	for n := range devices {
		for range reply[32+8*n+5] {
			if at+1 >= len(reply) || reply[at+1] == 0 {
				return 0, nil, malformed
			}
			keys[n] = keys[n] || reply[at] == 0 // KeyClass
			at += int(reply[at+1])
		}
	}
	for n := range devices {
		if at >= len(reply) || at+1+int(reply[at]) > len(reply) {
			return 0, nil, malformed
		}
		end := at + 1 + int(reply[at])
		if keys[n] {
			keyboards = append(keyboards, xInputDevice{reply[32+8*n+4], string(reply[at+1 : end]), reply[32+8*n+6] == xInputMasterKeyboard})
		}
		at = end
	}
	return extension.MajorOpcode, keyboards, nil
}

// xInputKeyboard finds a keyboard by its name. id is 0 without it.
func xInputKeyboard(c *xgb.Conn, name string) (major, id byte, err error) {
	major, keyboards, err := xInputKeyboards(c)
	for _, k := range keyboards {
		if k.name == name {
			return major, k.id, nil
		}
	}
	return major, 0, err
}

// keymapOf is what the keys of one keyboard type, or without its id those of
// the one that was used last.
func keymapOf(c *xgb.Conn, major, id byte) (*xproto.GetKeyboardMappingReply, error) {
	setup := xproto.Setup(c)
	first, count := setup.MinKeycode, byte(setup.MaxKeycode-setup.MinKeycode+1)
	if id == 0 {
		return xproto.GetKeyboardMapping(c, first, count).Reply()
	}
	reply, err := xInputRequest(c, major, xInputGetKeyMapping, id, byte(first), count, 0)
	if err != nil {
		return nil, err
	}
	out := &xproto.GetKeyboardMappingReply{KeysymsPerKeycode: reply[8]}
	for at := 32; at+4 <= len(reply); at += 4 {
		out.Keysyms = append(out.Keysyms, xproto.Keysym(xgb.Get32(reply[at:])))
	}
	if len(out.Keysyms) != int(reply[8])*int(count) {
		return nil, errors.New("keyboard mapping malformed")
	}
	return out, nil
}

// modmapOf are the modifiers of the same keyboard.
func modmapOf(c *xgb.Conn, major, id byte) (*xproto.GetModifierMappingReply, error) {
	if id == 0 {
		return xproto.GetModifierMapping(c).Reply()
	}
	reply, err := xInputRequest(c, major, xInputGetModifierMapping, id, 0, 0, 0)
	if err != nil {
		return nil, err
	}
	out := &xproto.GetModifierMappingReply{KeycodesPerModifier: reply[8]}
	for _, code := range reply[32:] {
		out.Keycodes = append(out.Keycodes, xproto.Keycode(code))
	}
	if len(out.Keycodes) != 8*int(reply[8]) {
		return nil, errors.New("modifier mapping malformed")
	}
	return out, nil
}

// emptyKey takes the symbols off a key of one keyboard. The core request does
// it to all of them.
func emptyKey(c *xgb.Conn, major, id, code byte) error {
	if id == 0 {
		return xproto.ChangeKeyboardMappingChecked(c, 1, xproto.Keycode(code), 1, []xproto.Keysym{0}).Check()
	}
	return xInputSend(c, false, major, xInputChangeKeyMapping, id, code, 1, 1, 0, 0, 0, 0).Check()
}

// xtestDevice is XTEST's keyboard, as xInputKeyboard gives it. A server that
// does not tell of one has no other keyboard either.
func (x *x11Host) xtestDevice() (major, id byte, err error) {
	if !x.xtestAsked {
		if x.xInput, x.xtest, err = xInputKeyboard(x.conn, xtestKeyboardName); err != nil {
			return 0, 0, err
		}
		x.xtestAsked = true
	}
	return x.xInput, x.xtest, nil
}

// keymap is what the keys type that XTEST presses.
func (x *x11Host) keymap() (*xproto.GetKeyboardMappingReply, error) {
	major, id, err := x.xtestDevice()
	if err != nil {
		return nil, err
	}
	return keymapOf(x.conn, major, id)
}

// modmap are the modifiers of the keys that XTEST presses.
func (x *x11Host) modmap() (*xproto.GetModifierMappingReply, error) {
	major, id, err := x.xtestDevice()
	if err != nil {
		return nil, err
	}
	return modmapOf(x.conn, major, id)
}
