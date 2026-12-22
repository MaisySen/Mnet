//go:build linux

package main

import (
	"errors"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// What XTEST presses comes from a keyboard of its own, which can have another
// layout than the one a person types on: one plugged in later, or one that was
// given its own. The X server's core requests tell of the keyboard that was
// used last, and programs read each key by the layout of the keyboard it comes
// from. So the injector looks its keys up in the map of XTEST's keyboard.
//
// Only the XInput extension tells of one keyboard, and xgb has no package for
// it. These are the three requests of its version 1 that are needed here, by
// their numbers in XIproto.h.
const (
	xInputExtension          = "XInputExtension"
	xInputListDevices        = 2
	xInputGetKeyMapping      = 24
	xInputGetModifierMapping = 26

	xtestKeyboardName = "Virtual core XTEST keyboard"
)

// xInputRequest sends a request and waits for its reply. xgb does not know the
// errors of XInput and would wait for ever after one, so only a device that
// the server has listed may be asked about. XTEST's is never unplugged.
func xInputRequest(c *xgb.Conn, major, minor byte, data ...byte) ([]byte, error) {
	buf := append([]byte{major, minor, 0, 0}, data...)
	xgb.Put16(buf[2:], uint16(len(buf)/4))
	cookie := c.NewCookie(true, true)
	c.NewRequest(buf, cookie)
	return cookie.Reply()
}

// xInputDevice finds a device by its name. major is 0 without the extension,
// and id 0 without the device.
func xInputDevice(c *xgb.Conn, name string) (major, id byte, err error) {
	extension, err := xproto.QueryExtension(c, uint16(len(xInputExtension)), xInputExtension).Reply()
	if err != nil || !extension.Present {
		return 0, 0, err
	}
	reply, err := xInputRequest(c, extension.MajorOpcode, xInputListDevices)
	if err != nil {
		return 0, 0, err
	}
	// Eight bytes for each device, then a list of classes for each, then a
	// name for each. The lengths come from the server, and are not believed.
	malformed := errors.New("list of input devices malformed")
	devices, classes := int(reply[8]), 0
	at := 32 + 8*devices
	if len(reply) < at {
		return 0, 0, malformed
	}
	for n := range devices {
		classes += int(reply[32+8*n+5])
	}
	for range classes {
		if at+1 >= len(reply) || reply[at+1] == 0 {
			return 0, 0, malformed
		}
		at += int(reply[at+1])
	}
	for n := range devices {
		if at >= len(reply) || at+1+int(reply[at]) > len(reply) {
			return 0, 0, malformed
		}
		end := at + 1 + int(reply[at])
		if string(reply[at+1:end]) == name {
			return extension.MajorOpcode, reply[32+8*n+4], nil
		}
		at = end
	}
	return extension.MajorOpcode, 0, nil
}

// xtestDevice is XTEST's keyboard, as xInputDevice gives it. A server that
// does not tell of one has no other keyboard either.
func (x *x11Host) xtestDevice() (major, id byte, err error) {
	if !x.xtestAsked {
		if x.xInput, x.xtest, err = xInputDevice(x.conn, xtestKeyboardName); err != nil {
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
	setup := xproto.Setup(x.conn)
	first, count := setup.MinKeycode, byte(setup.MaxKeycode-setup.MinKeycode+1)
	if id == 0 {
		return xproto.GetKeyboardMapping(x.conn, first, count).Reply()
	}
	reply, err := xInputRequest(x.conn, major, xInputGetKeyMapping, id, byte(first), count, 0)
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

// modmap are the modifiers of the keys that XTEST presses.
func (x *x11Host) modmap() (*xproto.GetModifierMappingReply, error) {
	major, id, err := x.xtestDevice()
	if err != nil {
		return nil, err
	}
	if id == 0 {
		return xproto.GetModifierMapping(x.conn).Reply()
	}
	reply, err := xInputRequest(x.conn, major, xInputGetModifierMapping, id, 0, 0, 0)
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
